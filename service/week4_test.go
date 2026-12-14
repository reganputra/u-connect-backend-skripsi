package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
	"gorm.io/gorm"
)

// ── M-2: Singleflight Thundering Herd & Immediate Invalidation ───────────────

type slowMentorRepo struct {
	repository.MentorRepository
	mu    sync.RWMutex
	docs  []repository.MentorDoc
	calls atomic.Int32
	delay time.Duration
}

func (r *slowMentorRepo) FindAllMentorDocs() ([]repository.MentorDoc, error) {
	r.calls.Add(1)
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]repository.MentorDoc, len(r.docs))
	copy(out, r.docs)
	return out, nil
}

func TestRecommendMentorsSingleflightAndInvalidation(t *testing.T) {
	repo := &slowMentorRepo{
		delay: 30 * time.Millisecond,
		docs: []repository.MentorDoc{
			{UserID: 1, Name: "Mentor Alpha", Skills: "golang, postgres, backend", MentorQuota: 3},
		},
	}
	svc := NewRecommendationService(repo)
	defer svc.Close()

	// 50 concurrent callers on cold/expired cache must trigger exactly 1 DB query.
	const callers = 50
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := svc.RecommendMentors("golang backend", 5)
			if err != nil {
				errs <- err
				return
			}
			if len(res) != 1 || res[0].UserID != 1 {
				errs <- ErrNotFound
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent RecommendMentors error: %v", err)
	}
	if got := repo.calls.Load(); got != 1 {
		t.Fatalf("FindAllMentorDocs calls=%d want 1 (singleflight)", got)
	}

	// Update mentor corpus + invalidate → immediately reflected on next call.
	repo.mu.Lock()
	repo.docs = append(repo.docs, repository.MentorDoc{
		UserID: 2, Name: "Mentor Rust", Skills: "rust, wasm, systems", MentorQuota: 2,
	})
	repo.mu.Unlock()
	svc.InvalidateCorpus()

	res, err := svc.RecommendMentors("rust wasm systems", 5)
	if err != nil {
		t.Fatalf("RecommendMentors after invalidate: %v", err)
	}
	if len(res) != 1 || res[0].UserID != 2 {
		t.Fatalf("expected newly added mentor #2 immediately after InvalidateCorpus, got %+v", res)
	}
	if got := repo.calls.Load(); got != 2 {
		t.Fatalf("FindAllMentorDocs calls=%d want 2 after invalidation", got)
	}
}

// ── M-3: Bounded Detail Preloads & Comment Pagination ────────────────────────

type paginatedPostRepo struct {
	repository.PostRepository
	lastPage  int
	lastLimit int
	total     int64
}

func (r *paginatedPostRepo) FindPostByID(id uint) (*models.Post, error) {
	return &models.Post{
		Model:   gorm.Model{ID: id},
		UserID:  1,
		Title:   "Popular Post",
		Content: "Body",
	}, nil
}

func (r *paginatedPostRepo) FindCommentsByPostIDPaginated(postID uint, page, limit int) ([]models.Comment, int64, error) {
	r.lastPage = page
	r.lastLimit = limit
	comments := make([]models.Comment, limit)
	for i := 0; i < limit; i++ {
		comments[i] = models.Comment{
			Model:   gorm.Model{ID: uint((page-1)*limit + i + 1)},
			PostID:  postID,
			UserID:  2,
			Content: "comment",
		}
	}
	return comments, r.total, nil
}

func (r *paginatedPostRepo) CountPostEngagement(postID uint) (int64, int64, int64, error) {
	return 320, 150, r.total, nil
}

func TestGetPostByIDPaginatedBoundsCommentsAndClampsLimit(t *testing.T) {
	pRepo := &paginatedPostRepo{total: 5000}
	svc := NewFeedService(pRepo, nil, nil, nil, nil, nil)

	// Requesting limit=999 must clamp to maxCommentLimit (50).
	detail, err := svc.GetPostByIDPaginated(10, 1, 999)
	if err != nil {
		t.Fatalf("GetPostByIDPaginated: %v", err)
	}
	if pRepo.lastLimit != 50 || len(detail.Comments) != 50 {
		t.Fatalf("expected limit clamped to 50, repo got %d, comments=%d", pRepo.lastLimit, len(detail.Comments))
	}
	if detail.CommentCount != 5000 || detail.ReactionCount != 320 || detail.VoteScore != 150 {
		t.Fatalf("unexpected engagement counts: comments=%d reactions=%d vote=%d",
			detail.CommentCount, detail.ReactionCount, detail.VoteScore)
	}
	if detail.CommentPagination.Total != 5000 || detail.CommentPagination.TotalPages != 100 || !detail.CommentPagination.HasNext || detail.CommentPagination.HasPrev {
		t.Fatalf("unexpected comment_pagination: %+v", detail.CommentPagination)
	}

	// Default GetPostByID uses page 1, limit 20.
	detailDefault, err := svc.GetPostByID(10)
	if err != nil {
		t.Fatalf("GetPostByID: %v", err)
	}
	if pRepo.lastPage != 1 || pRepo.lastLimit != 20 || len(detailDefault.Comments) != 20 {
		t.Fatalf("expected default page=1 limit=20, got page=%d limit=%d comments=%d",
			pRepo.lastPage, pRepo.lastLimit, len(detailDefault.Comments))
	}
}

// ── M-4: Atomic NotifyThrottled Under Concurrency ────────────────────────────

func TestNotifyThrottledConcurrentCallsInsertExactlyOnce(t *testing.T) {
	nRepo := &memNotificationRepo{}
	svc := NewNotificationServiceWithBounds(nRepo, nil, 4, 64)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = svc.Shutdown(ctx)
	}()

	const workers = 50
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = svc.NotifyThrottled(7, "post_commented", "New comment", "body", "post", 99, 30*time.Minute)
		}()
	}
	close(start)
	wg.Wait()

	if got := nRepo.created.Load(); got != 1 {
		t.Fatalf("concurrent NotifyThrottled created %d notifications, want exactly 1", got)
	}
}
