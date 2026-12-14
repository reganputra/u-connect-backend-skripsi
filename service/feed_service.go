package service

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/reganputra/skripsi-backend/config"
	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/dto"
	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
	"github.com/reganputra/skripsi-backend/utils"
)

// ─── Response types ───────────────────────────────────────────────────────────

// CommentNode is a recursive structure for infinitely nested replies.
type CommentNode struct {
	ID              uint              `json:"id"`
	PostID          uint              `json:"post_id"`
	UserID          uint              `json:"user_id"`
	User            models.User       `json:"user"`
	Content         string            `json:"content"`
	ParentCommentID *uint             `json:"parent_comment_id"`
	Reactions       []models.Reaction `json:"reactions"`
	Votes           []models.Vote     `json:"votes"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
	Replies         []*CommentNode    `json:"replies"`
}

type PostDetailResponse struct {
	ID                uint               `json:"id"`
	UserID            uint               `json:"user_id"`
	User              models.User        `json:"user"`
	Category          *string            `json:"category"`
	Title             string             `json:"title"`
	Content           string             `json:"content"`
	ImageURL          *string            `json:"image_url"` // deprecated, kept for backward compatibility
	ImageURLs         []string           `json:"image_urls"`
	Reactions         []models.Reaction  `json:"reactions"`
	Votes             []models.Vote      `json:"votes"`
	ReactionCount     int64              `json:"reaction_count"`
	VoteScore         int64              `json:"vote_score"`
	CommentCount      int64              `json:"comment_count"`
	Comments          []*CommentNode     `json:"comments"`
	CommentPagination dto.PaginationMeta `json:"comment_pagination"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
}

// PostListItem is a lightweight summary for the feed list — shows counts only.
type PostListItem struct {
	ID            uint        `json:"id"`
	UserID        uint        `json:"user_id"`
	User          models.User `json:"user"`
	Category      *string     `json:"category"`
	Title         string      `json:"title"`
	Content       string      `json:"content"`
	ImageURL      *string     `json:"image_url"` // deprecated, kept for backward compatibility
	ImageURLs     []string    `json:"image_urls"`
	CommentCount  int         `json:"comment_count"`
	ReactionCount int         `json:"reaction_count"`
	VoteCount     int         `json:"vote_count"`
	CreatedAt     time.Time   `json:"created_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
}

// buildCommentTree converts a flat comment list into an infinitely nested tree.
func buildCommentTree(comments []models.Comment) []*CommentNode {
	nodeMap := make(map[uint]*CommentNode, len(comments))

	// Pass 1: create all nodes
	for i := range comments {
		c := &comments[i]
		nodeMap[c.ID] = &CommentNode{
			ID:              c.ID,
			PostID:          c.PostID,
			UserID:          c.UserID,
			User:            c.User,
			Content:         c.Content,
			ParentCommentID: c.ParentCommentID,
			Reactions:       c.Reactions,
			Votes:           c.Votes,
			CreatedAt:       c.CreatedAt,
			UpdatedAt:       c.UpdatedAt,
			Replies:         []*CommentNode{},
		}
	}

	// Pass 2: attach children to parents
	var roots []*CommentNode
	for i := range comments {
		c := &comments[i]
		node := nodeMap[c.ID]
		if c.ParentCommentID == nil {
			roots = append(roots, node)
		} else {
			if parent, ok := nodeMap[*c.ParentCommentID]; ok {
				parent.Replies = append(parent.Replies, node)
			} else {
				// Orphaned (parent deleted) — show as root
				roots = append(roots, node)
			}
		}
	}

	if roots == nil {
		roots = []*CommentNode{}
	}
	return roots
}

// ─── DTOs ────────────────────────────────────────────────────────────────────

type PostRequest struct {
	Category  *string  `json:"category"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	ImageURL  *string  `json:"image_url"`  // deprecated, kept for backward compatibility
	ImageURLs []string `json:"image_urls"` // set by controller after uploads
}

type CommentRequest struct {
	Content         string `json:"content"`
	ParentCommentID *uint  `json:"parent_comment_id"`
}

type ReactionRequest struct {
	Type string `json:"type"` // like|love|haha|wow|sad|angry
}

type VoteRequest struct {
	Value int `json:"value"` // 1 or -1
}

// ─── Interface ────────────────────────────────────────────────────────────────

type FeedService interface {
	CreatePost(userID uint, req PostRequest) (*models.Post, error)
	GetPosts(page, limit int) ([]*PostListItem, int64, error)
	GetPostByID(id uint) (*PostDetailResponse, error)
	GetPostByIDPaginated(id uint, commentPage, commentLimit int) (*PostDetailResponse, error)
	UpdatePost(userID uint, postID uint, req PostRequest) (*models.Post, error)
	DeletePost(userID uint, postID uint) error

	AddComment(userID uint, postID uint, req CommentRequest) (*models.Comment, error)
	UpdateComment(userID uint, commentID uint, req CommentRequest) (*models.Comment, error)
	DeleteComment(userID uint, commentID uint) error

	ReactToPost(userID uint, postID uint, req ReactionRequest) (string, error)
	ReactToComment(userID uint, commentID uint, req ReactionRequest) (string, error)

	VotePost(userID uint, postID uint, req VoteRequest) (string, error)
	VoteComment(userID uint, commentID uint, req VoteRequest) (string, error)
}

// ─── Struct ───────────────────────────────────────────────────────────────────

type feedService struct {
	postRepo     repository.PostRepository
	commentRepo  repository.CommentRepository
	reactionRepo repository.ReactionRepository
	voteRepo     repository.VoteRepository
	userRepo     repository.UserRepository
	notifSvc     NotificationService
}

func NewFeedService(
	postRepo repository.PostRepository,
	commentRepo repository.CommentRepository,
	reactionRepo repository.ReactionRepository,
	voteRepo repository.VoteRepository,
	userRepo repository.UserRepository,
	notifSvc NotificationService,
) FeedService {
	return &feedService{
		postRepo:     postRepo,
		commentRepo:  commentRepo,
		reactionRepo: reactionRepo,
		voteRepo:     voteRepo,
		userRepo:     userRepo,
		notifSvc:     notifSvc,
	}
}

// ─── Post ─────────────────────────────────────────────────────────────────────

func (s *feedService) CreatePost(userID uint, req PostRequest) (*models.Post, error) {
	if req.Title == "" || req.Content == "" {
		return nil, errors.New("judul dan konten wajib diisi")
	}

	imageURL := req.ImageURL
	if imageURL == nil && len(req.ImageURLs) > 0 {
		imageURL = &req.ImageURLs[0]
	}

	post := &models.Post{
		UserID:   userID,
		Category: req.Category,
		Title:    req.Title,
		Content:  req.Content,
		ImageURL: imageURL,
	}

	if err := s.postRepo.CreatePostWithImages(post, req.ImageURLs); err != nil {
		return nil, errors.New("gagal membuat postingan")
	}

	return post, nil
}

func (s *feedService) GetPosts(page, limit int) ([]*PostListItem, int64, error) {
	page, limit = utils.NormalizePagination(page, limit)
	// 1.3: SQL COUNT subqueries — no more Preload + len() N+1.
	rows, total, err := s.postRepo.FindPostsSummary(page, limit)
	if err != nil {
		return nil, 0, err
	}
	result := make([]*PostListItem, 0, len(rows))
	for _, p := range rows {
		ApplyUserPicture(&p.User)
		imageURLs := []string{}
		for _, img := range p.Images {
			imageURLs = append(imageURLs, img.ImageURL)
		}
		result = append(result, &PostListItem{
			ID:            p.ID,
			UserID:        p.UserID,
			User:          p.User,
			Category:      p.Category,
			Title:         p.Title,
			Content:       p.Content,
			ImageURL:      p.ImageURL,
			ImageURLs:     imageURLs,
			CommentCount:  p.CommentCount,
			ReactionCount: p.ReactionCount,
			VoteCount:     p.VoteScore,
			CreatedAt:     p.CreatedAt,
			UpdatedAt:     p.UpdatedAt,
		})
	}
	return result, total, nil
}

const (
	defaultCommentPage  = 1
	defaultCommentLimit = 20
	maxCommentLimit     = 50
)

func (s *feedService) GetPostByID(id uint) (*PostDetailResponse, error) {
	return s.GetPostByIDPaginated(id, defaultCommentPage, defaultCommentLimit)
}

func (s *feedService) GetPostByIDPaginated(id uint, commentPage, commentLimit int) (*PostDetailResponse, error) {
	if commentPage < 1 {
		commentPage = defaultCommentPage
	}
	if commentLimit < 1 {
		commentLimit = defaultCommentLimit
	}
	if commentLimit > maxCommentLimit {
		commentLimit = maxCommentLimit
	}

	var post *models.Post
	var comments []models.Comment
	var commentTotal int64
	var reactionCount, voteScore, totalComments int64
	var postErr, commErr, countErr error

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		post, postErr = s.postRepo.FindPostByID(id)
	}()
	go func() {
		defer wg.Done()
		comments, commentTotal, commErr = s.postRepo.FindCommentsByPostIDPaginated(id, commentPage, commentLimit)
	}()
	go func() {
		defer wg.Done()
		reactionCount, voteScore, totalComments, countErr = s.postRepo.CountPostEngagement(id)
	}()
	wg.Wait()

	if postErr != nil {
		return nil, NotFoundError("postingan tidak ditemukan")
	}
	if commErr != nil {
		return nil, errors.New("gagal memuat komentar")
	}
	if countErr != nil {
		reactionCount = int64(len(post.Reactions))
		totalComments = commentTotal
		for _, v := range post.Votes {
			voteScore += int64(v.Value)
		}
	}

	imageURLs := []string{}
	for _, img := range post.Images {
		imageURLs = append(imageURLs, img.ImageURL)
	}
	if imageURLs == nil {
		imageURLs = []string{}
	}

	ApplyUserPicture(&post.User)
	for i := range comments {
		ApplyUserPicture(&comments[i].User)
	}

	totalPages := 0
	if commentTotal > 0 {
		totalPages = int((commentTotal + int64(commentLimit) - 1) / int64(commentLimit))
	}

	return &PostDetailResponse{
		ID:            post.ID,
		UserID:        post.UserID,
		User:          post.User,
		Category:      post.Category,
		Title:         post.Title,
		Content:       post.Content,
		ImageURL:      post.ImageURL,
		ImageURLs:     imageURLs,
		Reactions:     post.Reactions,
		Votes:         post.Votes,
		ReactionCount: reactionCount,
		VoteScore:     voteScore,
		CommentCount:  totalComments,
		Comments:      buildCommentTree(comments),
		CommentPagination: dto.PaginationMeta{
			Total:      commentTotal,
			Page:       commentPage,
			Limit:      commentLimit,
			TotalPages: totalPages,
			HasNext:    commentPage < totalPages,
			HasPrev:    commentPage > 1,
		},
		CreatedAt: post.CreatedAt,
		UpdatedAt: post.UpdatedAt,
	}, nil
}

func (s *feedService) UpdatePost(userID uint, postID uint, req PostRequest) (*models.Post, error) {
	post, err := s.postRepo.FindPostByID(postID)
	if err != nil {
		return nil, NotFoundError("postingan tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, post.UserID) {
		return nil, ErrForbidden
	}
	if req.Title != "" {
		post.Title = req.Title
	}
	if req.Content != "" {
		post.Content = req.Content
	}
	if req.Category != nil {
		post.Category = req.Category
	}
	if req.ImageURL != nil {
		post.ImageURL = req.ImageURL
	}
	if len(req.ImageURLs) > 0 {
		oldURLs := make([]string, 0, len(post.Images))
		for _, img := range post.Images {
			oldURLs = append(oldURLs, img.ImageURL)
		}
		first := req.ImageURLs[0]
		post.ImageURL = &first
		if err := s.postRepo.UpdatePostWithImages(post, req.ImageURLs); err != nil {
			return nil, errors.New("gagal memperbarui postingan")
		}
		utils.DeleteAssetsByURLs(config.Cloudinary, replacedAssetURLs(oldURLs, req.ImageURLs))
		return post, nil
	}
	if err := s.postRepo.UpdatePost(post); err != nil {
		return nil, errors.New("gagal memperbarui postingan")
	}
	return post, nil
}

func (s *feedService) DeletePost(userID uint, postID uint) error {
	post, err := s.postRepo.FindPostByID(postID)
	if err != nil {
		return NotFoundError("postingan tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, post.UserID) {
		return ErrForbidden
	}
	return s.postRepo.DeletePost(postID)
}

// ─── Comment ──────────────────────────────────────────────────────────────────

func (s *feedService) AddComment(userID uint, postID uint, req CommentRequest) (*models.Comment, error) {
	if req.Content == "" {
		return nil, errors.New("konten wajib diisi")
	}
	post, err := s.postRepo.FindPostByID(postID)
	if err != nil {
		return nil, errors.New("postingan tidak ditemukan")
	}

	var parentComment *models.Comment
	if req.ParentCommentID != nil {
		parentComment, err = s.commentRepo.FindCommentByID(*req.ParentCommentID)
		if err != nil {
			return nil, errors.New("komentar induk tidak ditemukan")
		}
		if parentComment.PostID != postID {
			return nil, errors.New("komentar induk tidak valid")
		}
	}

	comment := &models.Comment{
		PostID:          postID,
		UserID:          userID,
		Content:         req.Content,
		ParentCommentID: req.ParentCommentID,
	}
	if err := s.commentRepo.CreateComment(comment); err != nil {
		return nil, errors.New("gagal menambahkan komentar")
	}

	commenterName := "Seseorang"
	if commenter, err := s.userRepo.FindUserByID(userID); err == nil && commenter.Name != "" {
		commenterName = commenter.Name
	}

	// Notify parent comment owner for replies.
	if parentComment != nil && parentComment.UserID != userID {
		_ = s.notifSvc.Notify(
			parentComment.UserID,
			"post_replied",
			"Balasan komentar",
			fmt.Sprintf("%s membalas komentarmu di postingan", commenterName),
			"comment",
			parentComment.ID,
		)
	}

	// Notify post owner for new top-level comments.
	if req.ParentCommentID == nil && post.UserID != userID {
		_ = s.notifSvc.NotifyThrottled(
			post.UserID,
			"post_commented",
			"Komentar baru",
			fmt.Sprintf("%s mengomentari postinganmu", commenterName),
			"post",
			postID,
			30*time.Minute,
		)
	}
	return comment, nil
}

func (s *feedService) UpdateComment(userID uint, commentID uint, req CommentRequest) (*models.Comment, error) {
	if req.Content == "" {
		return nil, errors.New("konten wajib diisi")
	}
	comment, err := s.commentRepo.FindCommentByID(commentID)
	if err != nil {
		return nil, NotFoundError("komentar tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, comment.UserID) {
		return nil, ErrForbidden
	}
	comment.Content = req.Content
	if err := s.commentRepo.UpdateComment(comment); err != nil {
		return nil, errors.New("gagal memperbarui komentar")
	}
	return comment, nil
}

func (s *feedService) DeleteComment(userID uint, commentID uint) error {
	comment, err := s.commentRepo.FindCommentByID(commentID)
	if err != nil {
		return NotFoundError("komentar tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, comment.UserID) {
		return ErrForbidden
	}
	return s.commentRepo.DeleteComment(commentID)
}

// ─── Reaction ─────────────────────────────────────────────────────────────────

func (s *feedService) ReactToPost(userID uint, postID uint, req ReactionRequest) (string, error) {
	if !constant.ValidReactionTypes[req.Type] {
		return "", errors.New("jenis reaksi tidak valid: harus like, love, haha, wow, sad, atau angry")
	}

	existing, err := s.reactionRepo.FindReaction(userID, &postID, nil)
	if err == nil {
		if existing.Type == req.Type {
			if err := s.reactionRepo.DeleteReaction(existing.ID); err != nil {
				return "", errors.New("gagal menghapus reaksi")
			}
			return "removed", nil
		}
		existing.Type = req.Type
		if err := s.reactionRepo.UpdateReaction(existing); err != nil {
			return "", errors.New("gagal memperbarui reaksi")
		}
		return "updated", nil
	}
	reaction := &models.Reaction{UserID: userID, PostID: &postID, Type: req.Type}
	if err := s.reactionRepo.CreateReaction(reaction); err != nil {
		return "", errors.New("gagal menambahkan reaksi")
	}
	// Throttled notification to post owner (skip if reactor == owner)
	if post, err := s.postRepo.FindPostByID(postID); err == nil && post.UserID != userID {
		if reactor, err := s.userRepo.FindUserByID(userID); err == nil {
			_ = s.notifSvc.NotifyThrottled(
				post.UserID,
				"post_reacted",
				"Ada yang mereaksi",
				fmt.Sprintf("%s mereaksi postinganmu", reactor.Name),
				"post",
				postID,
				60*time.Minute,
			)
		}
	}
	return "added", nil
}

func (s *feedService) ReactToComment(userID uint, commentID uint, req ReactionRequest) (string, error) {
	if !constant.ValidReactionTypes[req.Type] {
		return "", errors.New("jenis reaksi tidak valid: harus like, love, haha, wow, sad, atau angry")
	}

	existing, err := s.reactionRepo.FindReaction(userID, nil, &commentID)
	if err == nil {
		if existing.Type == req.Type {
			if err := s.reactionRepo.DeleteReaction(existing.ID); err != nil {
				return "", errors.New("gagal menghapus reaksi")
			}
			return "removed", nil
		}
		existing.Type = req.Type
		if err := s.reactionRepo.UpdateReaction(existing); err != nil {
			return "", errors.New("gagal memperbarui reaksi")
		}
		return "updated", nil
	}
	reaction := &models.Reaction{UserID: userID, CommentID: &commentID, Type: req.Type}
	if err := s.reactionRepo.CreateReaction(reaction); err != nil {
		return "", errors.New("gagal menambahkan reaksi")
	}
	return "added", nil
}

// ─── Vote ─────────────────────────────────────────────────────────────────────

func (s *feedService) VotePost(userID uint, postID uint, req VoteRequest) (string, error) {
	if req.Value != 1 && req.Value != -1 {
		return "", errors.New("nilai harus 1 (upvote) atau -1 (downvote)")
	}

	existing, err := s.voteRepo.FindVote(userID, &postID, nil)
	if err == nil {
		if existing.Value == req.Value {
			if err := s.voteRepo.DeleteVote(existing.ID); err != nil {
				return "", errors.New("gagal menghapus vote")
			}
			return "removed", nil
		}
		existing.Value = req.Value
		if err := s.voteRepo.UpdateVote(existing); err != nil {
			return "", errors.New("gagal memperbarui vote")
		}
		return "flipped", nil
	}
	vote := &models.Vote{UserID: userID, PostID: &postID, Value: req.Value}
	if err := s.voteRepo.CreateVote(vote); err != nil {
		return "", errors.New("gagal menambahkan vote")
	}
	return "added", nil
}

func (s *feedService) VoteComment(userID uint, commentID uint, req VoteRequest) (string, error) {
	if req.Value != 1 && req.Value != -1 {
		return "", errors.New("nilai harus 1 (upvote) atau -1 (downvote)")
	}

	existing, err := s.voteRepo.FindVote(userID, nil, &commentID)
	if err == nil {
		if existing.Value == req.Value {
			if err := s.voteRepo.DeleteVote(existing.ID); err != nil {
				return "", errors.New("gagal menghapus vote")
			}
			return "removed", nil
		}
		existing.Value = req.Value
		if err := s.voteRepo.UpdateVote(existing); err != nil {
			return "", errors.New("gagal memperbarui vote")
		}
		return "flipped", nil
	}
	vote := &models.Vote{UserID: userID, CommentID: &commentID, Value: req.Value}
	if err := s.voteRepo.CreateVote(vote); err != nil {
		return "", errors.New("gagal menambahkan vote")
	}
	return "added", nil
}
