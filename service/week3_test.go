package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
	"gorm.io/gorm"
)

// ── M-1: IsOwnerOrAdminClaims checks JWT claim before DB ─────────────────────

type countingUserRepo struct {
	repository.UserRepository
	calls atomic.Int32
	role  string
}

func (r *countingUserRepo) FindUserByID(id uint) (*models.User, error) {
	r.calls.Add(1)
	return &models.User{Model: gorm.Model{ID: id}, Role: r.role}, nil
}

func TestIsOwnerOrAdminClaimsSkipsDBWhenClaimPresent(t *testing.T) {
	repo := &countingUserRepo{role: "admin"}

	if !IsOwnerOrAdminClaims(jwt.MapClaims{"role": "admin"}, repo, 10, 99) {
		t.Fatal("expected admin claim to authorize")
	}
	if repo.calls.Load() != 0 {
		t.Fatalf("expected 0 DB calls when role claim present, got %d", repo.calls.Load())
	}

	if IsOwnerOrAdminClaims(jwt.MapClaims{"role": "student"}, repo, 10, 99) {
		t.Fatal("expected non-owner student claim to be denied")
	}
	if repo.calls.Load() != 0 {
		t.Fatalf("expected 0 DB calls when student claim present, got %d", repo.calls.Load())
	}

	// Fallback to DB only when role claim is absent.
	if !IsOwnerOrAdminClaims(jwt.MapClaims{}, repo, 10, 99) {
		t.Fatal("expected DB fallback to authorize admin")
	}
	if repo.calls.Load() != 1 {
		t.Fatalf("expected 1 DB fallback call, got %d", repo.calls.Load())
	}
}

// ── C-5: Bounded Notification Pool & 10k Announcement Broadcast ──────────────

type memNotificationRepo struct {
	repository.NotificationRepository
	created   atomic.Int64
	delivered atomic.Int64
}

func (r *memNotificationRepo) Create(n *models.Notification) error {
	id := uint(r.created.Add(1))
	n.ID = id
	return nil
}

func (r *memNotificationRepo) CreateBatch(notifications []*models.Notification) error {
	for _, n := range notifications {
		n.ID = uint(r.created.Add(1))
	}
	return nil
}

func (r *memNotificationRepo) ResolveRedirectURL(userID uint, refType string, refID uint) string {
	return "/announcements"
}

func (r *memNotificationRepo) UpdateRedirectURL(id uint, url string) error {
	return nil
}

func (r *memNotificationRepo) MarkDelivered(id uint, deliveredAt time.Time) error {
	r.delivered.Add(1)
	return nil
}

type concurrencyTrackingDeliverer struct {
	inFlight atomic.Int32
	maxSeen  atomic.Int32
	sent     atomic.Int64
	delay    time.Duration
}

func (d *concurrencyTrackingDeliverer) SendToUser(userID uint, payload []byte) bool {
	cur := d.inFlight.Add(1)
	for {
		prev := d.maxSeen.Load()
		if cur <= prev || d.maxSeen.CompareAndSwap(prev, cur) {
			break
		}
	}
	if d.delay > 0 {
		time.Sleep(d.delay)
	}
	d.sent.Add(1)
	d.inFlight.Add(-1)
	return true
}

type stubAnnouncementRepo struct {
	repository.AnnouncementRepository
}

func (s *stubAnnouncementRepo) Create(a *models.Announcement) error {
	a.ID = 1
	return nil
}

type tenKUserRepo struct {
	repository.UserRepository
	count int
}

func (r *tenKUserRepo) FindActiveUserIDs(role string) ([]uint, error) {
	ids := make([]uint, r.count)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	return ids, nil
}

type broadcastDoneAdminSvc struct {
	AdminService
	done chan struct{}
	once sync.Once
}

func (a *broadcastDoneAdminSvc) RecordActivityLog(adminID uint, action, targetType string, targetID uint, details *string, ip, userAgent *string) error {
	a.once.Do(func() { close(a.done) })
	return nil
}

func TestAnnouncement10kUsersUsesBoundedWorkers(t *testing.T) {
	nRepo := &memNotificationRepo{}
	deliverer := &concurrencyTrackingDeliverer{delay: 50 * time.Microsecond}
	notifSvc := NewNotificationServiceWithBounds(nRepo, deliverer, NotificationWorkerCount, NotificationQueueSize)

	adminDone := &broadcastDoneAdminSvc{done: make(chan struct{})}
	annSvc := NewAnnouncementService(&stubAnnouncementRepo{}, &tenKUserRepo{count: 10000}, notifSvc, adminDone)

	_, err := annSvc.CreateBroadcast(1, CreateAnnouncementRequest{
		Title:      "Campus Update",
		Message:    "Important notice",
		TargetRole: "all",
	}, "127.0.0.1", "test-agent")
	if err != nil {
		t.Fatalf("CreateBroadcast: %v", err)
	}

	select {
	case <-adminDone.done:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for 10k broadcast fan-out")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := annSvc.Shutdown(ctx); err != nil {
		t.Fatalf("AnnouncementService Shutdown: %v", err)
	}
	if err := notifSvc.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	if got := nRepo.created.Load(); got != 10000 {
		t.Fatalf("persisted notifications=%d want 10000", got)
	}
	if peak := deliverer.maxSeen.Load(); peak > NotificationWorkerCount {
		t.Fatalf("peak concurrent delivery workers=%d exceeds cap %d", peak, NotificationWorkerCount)
	}
}

func TestNotificationServiceConcurrentEnqueueAndShutdownNoPanic(t *testing.T) {
	nRepo := &memNotificationRepo{}
	deliverer := &concurrencyTrackingDeliverer{delay: 20 * time.Microsecond}
	notifSvc := NewNotificationServiceWithBounds(nRepo, deliverer, 4, 8)

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				n := &models.Notification{UserID: uint(id + 1)}
				n.ID = uint(id*1000 + i + 1)
				notifSvc.PublishPersisted(n)
			}
		}(g)
	}

	time.Sleep(2 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := notifSvc.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	wg.Wait()
}

// ── M-5: Sentinel Errors ─────────────────────────────────────────────────────

func TestTypedSentinelErrorsUnwrapCleanly(t *testing.T) {
	fErr := ForbiddenError("akses ditolak: hanya pemilik grup")
	if !errors.Is(fErr, ErrForbidden) || fErr.Error() != "akses ditolak: hanya pemilik grup" {
		t.Fatalf("ForbiddenError mismatch: %v", fErr)
	}
	nErr := NotFoundError("postingan tidak ditemukan")
	if !errors.Is(nErr, ErrNotFound) || nErr.Error() != "postingan tidak ditemukan" {
		t.Fatalf("NotFoundError mismatch: %v", nErr)
	}
	cErr := ConflictError("anda sudah memiliki permintaan aktif")
	if !errors.Is(cErr, ErrConflict) {
		t.Fatalf("ConflictError mismatch: %v", cErr)
	}
	if !errors.Is(ErrNoFieldsToUpdate, ErrBadRequest) {
		t.Fatalf("ErrNoFieldsToUpdate should unwrap to ErrBadRequest")
	}
}
