package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
)

type memAnnouncementRepo struct {
	repository.AnnouncementRepository
	items  map[uint]*models.Announcement
	nextID uint
}

func newMemAnnouncementRepo() *memAnnouncementRepo {
	return &memAnnouncementRepo{items: make(map[uint]*models.Announcement)}
}

func (r *memAnnouncementRepo) Create(a *models.Announcement) error {
	r.nextID++
	a.ID = r.nextID
	cp := *a
	r.items[a.ID] = &cp
	return nil
}

func (r *memAnnouncementRepo) Update(a *models.Announcement) error {
	cp := *a
	r.items[a.ID] = &cp
	return nil
}

func (r *memAnnouncementRepo) FindByID(id uint) (*models.Announcement, error) {
	a, ok := r.items[id]
	if !ok {
		return nil, errors.New("not found")
	}
	cp := *a
	return &cp, nil
}

func (r *memAnnouncementRepo) Delete(id uint) error {
	delete(r.items, id)
	return nil
}

type captureBatchNotifRepo struct {
	repository.NotificationRepository
	saved []*models.Notification
}

func (r *captureBatchNotifRepo) CreateBatch(notifications []*models.Notification) error {
	for i, n := range notifications {
		n.ID = uint(len(r.saved) + i + 1)
		cp := *n
		r.saved = append(r.saved, &cp)
	}
	return nil
}

func strPtr(s string) *string { return &s }

func TestAnnouncementCreateValidation(t *testing.T) {
	svc := NewAnnouncementService(newMemAnnouncementRepo(), nil, nil, nil)

	cases := []struct {
		name string
		req  CreateAnnouncementRequest
	}{
		{"blank title", CreateAnnouncementRequest{Title: "   ", Message: "Hello"}},
		{"title over 150", CreateAnnouncementRequest{Title: strings.Repeat("a", 151), Message: "Hello"}},
		{"bad target_role", CreateAnnouncementRequest{Title: "Hi", Message: "Hello", TargetRole: "students"}},
		{"bad priority", CreateAnnouncementRequest{Title: "Hi", Message: "Hello", Priority: "high"}},
		{"xss action_url", CreateAnnouncementRequest{Title: "Hi", Message: "Hello", ActionURL: strPtr("javascript:alert(1)")}},
		{"action_text over 50", CreateAnnouncementRequest{Title: "Hi", Message: "Hello", ActionText: strPtr(strings.Repeat("x", 51))}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateBroadcast(1, tc.req, "127.0.0.1", "test")
			if !errors.Is(err, ErrBadRequest) {
				t.Fatalf("got err=%v, want ErrBadRequest", err)
			}
		})
	}
}

func TestAnnouncementBroadcastSetsRedirectURL(t *testing.T) {
	nRepo := &captureBatchNotifRepo{}
	notifSvc := NewNotificationServiceWithBounds(nRepo, nil, 2, 32)
	annSvc := NewAnnouncementService(newMemAnnouncementRepo(), &tenKUserRepo{count: 3}, notifSvc, nil)

	a, err := annSvc.CreateBroadcast(1, CreateAnnouncementRequest{
		Title:      "  Campus Fair  ",
		Message:    "  Join us  ",
		ActionURL:  strPtr("/events/42"),
		TargetRole: "alumni",
		Priority:   "urgent",
		IsBanner:   true,
	}, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("CreateBroadcast: %v", err)
	}
	if a.Title != "Campus Fair" || a.Message != "Join us" {
		t.Fatalf("expected trimmed fields, got %q / %q", a.Title, a.Message)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := annSvc.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	_ = notifSvc.Shutdown(ctx)

	if len(nRepo.saved) != 3 {
		t.Fatalf("saved notifications=%d, want 3", len(nRepo.saved))
	}
	for _, n := range nRepo.saved {
		if n.RedirectURL != "/events/42" {
			t.Fatalf("RedirectURL=%q, want /events/42", n.RedirectURL)
		}
	}
}

func TestAnnouncementUpdateAndDelete(t *testing.T) {
	repo := newMemAnnouncementRepo()
	svc := NewAnnouncementService(repo, nil, nil, nil)

	exp := time.Now().Add(24 * time.Hour)
	created, err := svc.CreateBroadcast(1, CreateAnnouncementRequest{
		Title:     "Old Title",
		Message:   "Body",
		IsBanner:  true,
		ExpiresAt: &exp,
	}, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("CreateBroadcast: %v", err)
	}

	isBannerFalse := false
	updated, err := svc.UpdateAnnouncement(1, created.ID, UpdateAnnouncementRequest{
		Title:          strPtr("New Title"),
		IsBanner:       &isBannerFalse,
		ClearExpiresAt: true,
	}, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("UpdateAnnouncement: %v", err)
	}
	if updated.Title != "New Title" || updated.IsBanner || updated.ExpiresAt != nil {
		t.Fatalf("unexpected updated announcement: %+v", updated)
	}

	if _, err := svc.UpdateAnnouncement(1, 999, UpdateAnnouncementRequest{Title: strPtr("X")}, "127.0.0.1", "test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing id: got %v, want ErrNotFound", err)
	}

	if err := svc.DeleteAnnouncement(1, 999, "127.0.0.1", "test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing id: got %v, want ErrNotFound", err)
	}

	if err := svc.DeleteAnnouncement(1, created.ID, "127.0.0.1", "test"); err != nil {
		t.Fatalf("DeleteAnnouncement: %v", err)
	}
}
