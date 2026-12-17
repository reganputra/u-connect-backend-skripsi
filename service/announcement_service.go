package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
)

type CreateAnnouncementRequest struct {
	Title      string     `json:"title"`
	Message    string     `json:"message"`
	ActionURL  *string    `json:"action_url"`
	ActionText *string    `json:"action_text"`
	TargetRole string     `json:"target_role"` // all | student | alumni | partner
	Priority   string     `json:"priority"`    // info | warning | urgent
	IsBanner   bool       `json:"is_banner"`
	ExpiresAt  *time.Time `json:"expires_at"`
}

type UpdateAnnouncementRequest struct {
	Title          *string    `json:"title"`
	Message        *string    `json:"message"`
	ActionURL      *string    `json:"action_url"`
	ActionText     *string    `json:"action_text"`
	TargetRole     *string    `json:"target_role"`
	Priority       *string    `json:"priority"`
	IsBanner       *bool      `json:"is_banner"`
	ExpiresAt      *time.Time `json:"expires_at"`
	ClearExpiresAt bool       `json:"clear_expires_at"`
}

type AnnouncementService interface {
	CreateBroadcast(adminID uint, req CreateAnnouncementRequest, ip, userAgent string) (*models.Announcement, error)
	UpdateAnnouncement(adminID, id uint, req UpdateAnnouncementRequest, ip, userAgent string) (*models.Announcement, error)
	GetActiveBanners(userRole string) ([]models.Announcement, error)
	GetAnnouncements(page, limit int) ([]models.Announcement, int64, error)
	DeleteAnnouncement(adminID uint, id uint, ip, userAgent string) error
	Shutdown(ctx context.Context) error
}

type announcementService struct {
	repo     repository.AnnouncementRepository
	userRepo repository.UserRepository
	notifSvc NotificationService
	adminSvc AdminService
	wg       sync.WaitGroup
}

func NewAnnouncementService(
	repo repository.AnnouncementRepository,
	userRepo repository.UserRepository,
	notifSvc NotificationService,
	adminSvc AdminService,
) AnnouncementService {
	return &announcementService{
		repo:     repo,
		userRepo: userRepo,
		notifSvc: notifSvc,
		adminSvc: adminSvc,
	}
}

func validateTargetRole(role string) error {
	switch role {
	case "all", "student", "alumni", "partner":
		return nil
	default:
		return BadRequestError("target_role harus salah satu dari: all, student, alumni, partner")
	}
}

func validatePriority(priority string) error {
	switch priority {
	case "info", "warning", "urgent":
		return nil
	default:
		return BadRequestError("priority harus salah satu dari: info, warning, urgent")
	}
}

func validateActionURL(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > 255 {
		return nil, BadRequestError("action_url maksimal 255 karakter")
	}
	if !strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		return nil, BadRequestError("action_url harus diawali '/', 'http://', atau 'https://'")
	}
	return &trimmed, nil
}

func validateActionText(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > 50 {
		return nil, BadRequestError("action_text maksimal 50 karakter")
	}
	return &trimmed, nil
}

func (s *announcementService) CreateBroadcast(adminID uint, req CreateAnnouncementRequest, ip, userAgent string) (*models.Announcement, error) {
	title := strings.TrimSpace(req.Title)
	message := strings.TrimSpace(req.Message)
	if title == "" || message == "" {
		return nil, BadRequestError("judul dan pesan pengumuman wajib diisi")
	}
	if utf8.RuneCountInString(title) > 150 {
		return nil, BadRequestError("judul pengumuman maksimal 150 karakter")
	}

	targetRole := strings.ToLower(strings.TrimSpace(req.TargetRole))
	if targetRole == "" {
		targetRole = "all"
	}
	if err := validateTargetRole(targetRole); err != nil {
		return nil, err
	}

	priority := strings.ToLower(strings.TrimSpace(req.Priority))
	if priority == "" {
		priority = "info"
	}
	if err := validatePriority(priority); err != nil {
		return nil, err
	}

	actionURL, err := validateActionURL(req.ActionURL)
	if err != nil {
		return nil, err
	}
	actionText, err := validateActionText(req.ActionText)
	if err != nil {
		return nil, err
	}

	a := &models.Announcement{
		AdminID:    adminID,
		Title:      title,
		Message:    message,
		ActionURL:  actionURL,
		ActionText: actionText,
		TargetRole: targetRole,
		Priority:   priority,
		IsBanner:   req.IsBanner,
		ExpiresAt:  req.ExpiresAt,
	}

	if err := s.repo.Create(a); err != nil {
		return nil, errors.New("gagal membuat pengumuman")
	}

	// Tracked async fan-out so graceful shutdown waits before closing NotificationService.
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.broadcastNotifications(adminID, a, targetRole, ip, userAgent)
	}()

	return a, nil
}

func (s *announcementService) broadcastNotifications(adminID uint, a *models.Announcement, targetRole, ip, userAgent string) {
	if s.userRepo != nil && s.notifSvc != nil {
		userIDs, err := s.userRepo.FindActiveUserIDs(targetRole)
		if err != nil {
			log.Printf("[ANNOUNCEMENT] FindActiveUserIDs failed id=%d role=%s: %v", a.ID, targetRole, err)
		} else if len(userIDs) > 0 {
			redirectURL := ""
			if a.ActionURL != nil {
				redirectURL = *a.ActionURL
			}
			if err := s.notifSvc.NotifyBulk(userIDs, "broadcast", a.Title, a.Message, "announcement", a.ID, redirectURL); err != nil {
				log.Printf("[ANNOUNCEMENT] NotifyBulk failed id=%d recipients=%d: %v", a.ID, len(userIDs), err)
			}
		}
	}

	if s.adminSvc != nil {
		detail := fmt.Sprintf("Membuat pengumuman broadcast ID %d (Judul: '%s', Target: %s, Prioritas: %s, Banner: %v)", a.ID, a.Title, a.TargetRole, a.Priority, a.IsBanner)
		if err := s.adminSvc.RecordActivityLog(adminID, "CREATE_BROADCAST", "announcement", a.ID, &detail, &ip, &userAgent); err != nil {
			log.Printf("[ANNOUNCEMENT] RecordActivityLog failed id=%d: %v", a.ID, err)
		}
	}
}

func (s *announcementService) UpdateAnnouncement(adminID, id uint, req UpdateAnnouncementRequest, ip, userAgent string) (*models.Announcement, error) {
	a, err := s.repo.FindByID(id)
	if err != nil {
		return nil, ErrNotFound
	}

	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			return nil, BadRequestError("judul pengumuman tidak boleh kosong")
		}
		if utf8.RuneCountInString(title) > 150 {
			return nil, BadRequestError("judul pengumuman maksimal 150 karakter")
		}
		a.Title = title
	}
	if req.Message != nil {
		msg := strings.TrimSpace(*req.Message)
		if msg == "" {
			return nil, BadRequestError("pesan pengumuman tidak boleh kosong")
		}
		a.Message = msg
	}
	if req.TargetRole != nil {
		role := strings.ToLower(strings.TrimSpace(*req.TargetRole))
		if err := validateTargetRole(role); err != nil {
			return nil, err
		}
		a.TargetRole = role
	}
	if req.Priority != nil {
		priority := strings.ToLower(strings.TrimSpace(*req.Priority))
		if err := validatePriority(priority); err != nil {
			return nil, err
		}
		a.Priority = priority
	}
	if req.ActionURL != nil {
		url, err := validateActionURL(req.ActionURL)
		if err != nil {
			return nil, err
		}
		a.ActionURL = url
	}
	if req.ActionText != nil {
		text, err := validateActionText(req.ActionText)
		if err != nil {
			return nil, err
		}
		a.ActionText = text
	}
	if req.IsBanner != nil {
		a.IsBanner = *req.IsBanner
	}
	if req.ClearExpiresAt {
		a.ExpiresAt = nil
	} else if req.ExpiresAt != nil {
		a.ExpiresAt = req.ExpiresAt
	}

	if err := s.repo.Update(a); err != nil {
		return nil, errors.New("gagal memperbarui pengumuman")
	}

	if s.adminSvc != nil {
		detail := fmt.Sprintf("Memperbarui pengumuman ID %d (Judul: '%s', Banner: %v)", a.ID, a.Title, a.IsBanner)
		_ = s.adminSvc.RecordActivityLog(adminID, "UPDATE_BROADCAST", "announcement", a.ID, &detail, &ip, &userAgent)
	}

	return a, nil
}

func (s *announcementService) GetActiveBanners(userRole string) ([]models.Announcement, error) {
	return s.repo.FindActiveBanners(userRole)
}

func (s *announcementService) GetAnnouncements(page, limit int) ([]models.Announcement, int64, error) {
	return s.repo.FindAll(page, limit)
}

func (s *announcementService) DeleteAnnouncement(adminID uint, id uint, ip, userAgent string) error {
	a, err := s.repo.FindByID(id)
	if err != nil {
		return ErrNotFound
	}

	if err := s.repo.Delete(id); err != nil {
		return errors.New("gagal menghapus pengumuman")
	}

	if s.adminSvc != nil {
		detail := fmt.Sprintf("Menghapus pengumuman broadcast ID %d (Judul: '%s')", id, a.Title)
		_ = s.adminSvc.RecordActivityLog(adminID, "DELETE_BROADCAST", "announcement", id, &detail, &ip, &userAgent)
	}

	return nil
}

// Shutdown waits for in-flight async broadcasts to finish or ctx to expire.
func (s *announcementService) Shutdown(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
