package service

import (
	"errors"
	"fmt"
	"time"

	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
	"github.com/reganputra/skripsi-backend/utils"
)

const generalCategoryName = "General"

// ─── DTOs ─────────────────────────────────────────────────────────────────────

type UpdateUserStatusRequest struct {
	IsActive bool `json:"is_active"`
}

type UpdateUserRoleRequest struct {
	Role string `json:"role"`
}

type ResolveReportRequest struct {
	AdminNote     *string `json:"admin_note"`
	DeleteContent bool    `json:"delete_content"` // if true, delete the reported content
}

type RejectReportRequest struct {
	AdminNote string `json:"admin_note"`
}

type CategoryRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

type AdminReportView struct {
	models.Report
	TargetLabel       string `json:"TargetLabel"`
	TargetRedirectURL string `json:"TargetRedirectURL"`
	TargetExists      bool   `json:"TargetExists"`
}

// ─── Interface ────────────────────────────────────────────────────────────────

type AdminService interface {
	GetDashboardStats() (map[string]int64, error)

	// User management
	GetUsers(page, limit int, role, search string) ([]repository.AdminUserWithProfile, int64, error)
	GetUserByID(id uint) (*models.User, error)
	SetUserStatus(adminID uint, id uint, req UpdateUserStatusRequest, ip, userAgent string) (*models.User, error)
	SetUserRole(adminID uint, id uint, req UpdateUserRoleRequest, ip, userAgent string) (*models.User, error)

	// Report moderation
	GetReports(page, limit int, status string) ([]AdminReportView, int64, error)
	GetReportByID(id uint) (*AdminReportView, error)
	ResolveReport(adminID uint, reportID uint, req ResolveReportRequest, ip, userAgent string) (*models.Report, error)
	RejectReport(adminID uint, reportID uint, req RejectReportRequest, ip, userAgent string) (*models.Report, error)

	// Direct content deletion
	DeletePost(adminID uint, id uint, ip, userAgent string) error
	DeleteGroup(adminID uint, id uint, ip, userAgent string) error
	DeleteEvent(adminID uint, id uint, ip, userAgent string) error
	DeleteJob(adminID uint, id uint, ip, userAgent string) error

	// Category management
	GetCategories() ([]models.Category, error)
	CreateCategory(req CategoryRequest) (*models.Category, error)
	UpdateCategory(id uint, req CategoryRequest) (*models.Category, error)
	DeleteCategory(id uint) error

	// Admin activity logs
	GetAdminActivityLogs(page, limit int, action, targetType string) ([]models.AdminActivityLog, int64, error)
	RecordActivityLog(adminID uint, action, targetType string, targetID uint, details *string, ip, userAgent *string) error
}

// ─── Implementation ───────────────────────────────────────────────────────────

type adminService struct {
	adminRepo    repository.AdminRepository
	reportRepo   repository.ReportRepository
	categoryRepo repository.CategoryRepository
	logRepo      repository.AdminActivityLogRepository
	notifSvc     NotificationService
}

func NewAdminService(
	adminRepo repository.AdminRepository,
	reportRepo repository.ReportRepository,
	categoryRepo repository.CategoryRepository,
	logRepo repository.AdminActivityLogRepository,
	notifSvc NotificationService,
) AdminService {
	return &adminService{
		adminRepo:    adminRepo,
		reportRepo:   reportRepo,
		categoryRepo: categoryRepo,
		logRepo:      logRepo,
		notifSvc:     notifSvc,
	}
}

// ─── Dashboard ────────────────────────────────────────────────────────────────

func (s *adminService) GetDashboardStats() (map[string]int64, error) {
	stats, err := s.adminRepo.GetStats()
	if err != nil {
		return nil, errors.New("gagal mengambil statistik dashboard")
	}
	return stats, nil
}

// ─── User Management ──────────────────────────────────────────────────────────

func (s *adminService) GetUsers(page, limit int, role, search string) ([]repository.AdminUserWithProfile, int64, error) {
	page, limit = utils.NormalizePagination(page, limit)
	return s.adminRepo.FindUsers(page, limit, role, search)
}

func (s *adminService) GetUserByID(id uint) (*models.User, error) {
	u, err := s.adminRepo.FindUserByID(id)
	if err != nil {
		return nil, NotFoundError("pengguna tidak ditemukan")
	}
	return u, nil
}

func (s *adminService) SetUserStatus(adminID uint, id uint, req UpdateUserStatusRequest, ip, userAgent string) (*models.User, error) {
	u, err := s.adminRepo.FindUserByID(id)
	if err != nil {
		return nil, errors.New("pengguna tidak ditemukan")
	}
	u.IsActive = req.IsActive
	if err := s.adminRepo.UpdateUserStatus(id, req.IsActive); err != nil {
		return nil, errors.New("gagal memperbarui status pengguna")
	}
	u, err = s.adminRepo.FindUserByID(id)
	if err != nil {
		return nil, errors.New("gagal memuat pengguna")
	}

	statusStr := "Aktif"
	if !u.IsActive {
		statusStr = "Non-Aktif (Banned)"
	}
	detail := fmt.Sprintf("Mengubah status akun user ID %d (Nama: %s) menjadi %s", id, u.Name, statusStr)
	_ = s.RecordActivityLog(adminID, "UPDATE_USER_STATUS", "user", id, &detail, &ip, &userAgent)

	return u, nil
}

func (s *adminService) SetUserRole(adminID uint, id uint, req UpdateUserRoleRequest, ip, userAgent string) (*models.User, error) {
	validRoles := map[string]bool{constant.RoleAlumni: true, constant.RoleStudent: true, constant.RolePartner: true, constant.RoleAdmin: true}
	if !validRoles[req.Role] {
		return nil, errors.New("role tidak valid: harus alumni, student, partner, atau admin")
	}
	u, err := s.adminRepo.FindUserByID(id)
	if err != nil {
		return nil, errors.New("pengguna tidak ditemukan")
	}
	oldRole := u.Role
	u.Role = req.Role
	if err := s.adminRepo.UpdateUserRole(id, req.Role); err != nil {
		return nil, errors.New("gagal memperbarui role pengguna")
	}

	u, err = s.adminRepo.FindUserByID(id)
	if err != nil {
		return nil, errors.New("gagal memuat pengguna")
	}
	detail := fmt.Sprintf("Mengubah role user ID %d (Nama: %s) dari '%s' menjadi '%s'", id, u.Name, oldRole, u.Role)
	_ = s.RecordActivityLog(adminID, "UPDATE_USER_ROLE", "user", id, &detail, &ip, &userAgent)

	return u, nil
}

// ─── Report Moderation ────────────────────────────────────────────────────────

func (s *adminService) GetReports(page, limit int, status string) ([]AdminReportView, int64, error) {
	page, limit = utils.NormalizePagination(page, limit)
	reports, total, err := s.reportRepo.FindReports(page, limit, status)
	if err != nil {
		return nil, 0, err
	}

	views := make([]AdminReportView, 0, len(reports))
	for i := range reports {
		views = append(views, s.buildAdminReportView(&reports[i]))
	}

	return views, total, nil
}

func (s *adminService) GetReportByID(id uint) (*AdminReportView, error) {
	r, err := s.reportRepo.FindReportByID(id)
	if err != nil {
		return nil, NotFoundError("laporan tidak ditemukan")
	}
	view := s.buildAdminReportView(r)
	return &view, nil
}

func (s *adminService) ResolveReport(adminID uint, reportID uint, req ResolveReportRequest, ip, userAgent string) (*models.Report, error) {
	report, err := s.reportRepo.FindReportByID(reportID)
	if err != nil {
		return nil, NotFoundError("laporan tidak ditemukan")
	}
	if report.Status != constant.StatusPending {
		return nil, errors.New("laporan sudah diproses sebelumnya")
	}

	targetLabel := fmt.Sprintf("konten (%s)", report.TargetType)
	if label, err := s.describeTargetForNotification(report.TargetType, report.TargetID); err == nil {
		targetLabel = label
	}

	contentDeleted := false
	// Optionally delete the reported content
	if req.DeleteContent {
		if err := s.deleteTargetAndNotify(adminID, report.TargetType, report.TargetID, req.AdminNote, ip, userAgent); err == nil {
			contentDeleted = true
		}
	}

	now := time.Now()
	report.Status = constant.StatusResolved
	report.AdminNote = req.AdminNote
	report.ResolvedByID = &adminID
	report.ResolvedAt = &now

	if err := s.reportRepo.UpdateReport(report); err != nil {
		return nil, errors.New("gagal memperbarui laporan")
	}

	if contentDeleted {
		reason := "Melanggar kebijakan komunitas"
		if req.AdminNote != nil && *req.AdminNote != "" {
			reason = *req.AdminNote
		}
		_ = s.notifSvc.Notify(
			report.ReporterID,
			"report_resolved_deleted",
			"Laporanmu ditindaklanjuti",
			fmt.Sprintf("Laporanmu terbukti valid. %s telah dihapus admin. Alasan: %s", targetLabel, reason),
			report.TargetType,
			report.TargetID,
		)
	}

	detail := fmt.Sprintf("Menyelesaikan laporan ID %d (Target: %s #%d)", reportID, report.TargetType, report.TargetID)
	if req.AdminNote != nil && *req.AdminNote != "" {
		detail += fmt.Sprintf(" - Catatan: %s", *req.AdminNote)
	}
	_ = s.RecordActivityLog(adminID, "RESOLVE_REPORT", "report", reportID, &detail, &ip, &userAgent)

	return report, nil
}

func (s *adminService) RejectReport(adminID uint, reportID uint, req RejectReportRequest, ip, userAgent string) (*models.Report, error) {
	if req.AdminNote == "" {
		return nil, errors.New("alasan penolakan wajib diisi")
	}
	report, err := s.reportRepo.FindReportByID(reportID)
	if err != nil {
		return nil, NotFoundError("laporan tidak ditemukan")
	}
	if report.Status != constant.StatusPending {
		return nil, errors.New("laporan sudah diproses sebelumnya")
	}

	now := time.Now()
	note := req.AdminNote
	report.Status = constant.StatusRejected
	report.AdminNote = &note
	report.ResolvedByID = &adminID
	report.ResolvedAt = &now

	if err := s.reportRepo.UpdateReport(report); err != nil {
		return nil, errors.New("gagal memperbarui laporan")
	}
	targetLabel, err := s.describeTargetForNotification(report.TargetType, report.TargetID)
	if err != nil {
		targetLabel = fmt.Sprintf("konten (%s)", report.TargetType)
	}
	// Notify the reporter
	_ = s.notifSvc.Notify(
		report.ReporterID,
		"report_rejected",
		"Laporanmu ditolak",
		fmt.Sprintf("Laporanmu terkait %s ditolak. Alasan: %s", targetLabel, req.AdminNote),
		report.TargetType,
		report.TargetID,
	)

	detail := fmt.Sprintf("Menolak laporan ID %d (Target: %s #%d) - Alasan: %s", reportID, report.TargetType, report.TargetID, req.AdminNote)
	_ = s.RecordActivityLog(adminID, "REJECT_REPORT", "report", reportID, &detail, &ip, &userAgent)

	return report, nil
}

// ─── Direct Content Deletion ──────────────────────────────────────────────────

func (s *adminService) DeletePost(adminID uint, id uint, ip, userAgent string) error {
	return s.deleteTargetAndNotify(adminID, "post", id, nil, ip, userAgent)
}
func (s *adminService) DeleteGroup(adminID uint, id uint, ip, userAgent string) error {
	return s.deleteTargetAndNotify(adminID, "group", id, nil, ip, userAgent)
}
func (s *adminService) DeleteEvent(adminID uint, id uint, ip, userAgent string) error {
	return s.deleteTargetAndNotify(adminID, "event", id, nil, ip, userAgent)
}
func (s *adminService) DeleteJob(adminID uint, id uint, ip, userAgent string) error {
	return s.deleteTargetAndNotify(adminID, "job", id, nil, ip, userAgent)
}

func (s *adminService) deleteTargetAndNotify(adminID uint, targetType string, targetID uint, adminNote *string, ip, userAgent string) error {
	ownerID, err := s.findContentOwner(targetType, targetID)
	if err != nil {
		return err
	}

	targetLabel, err := s.describeTargetForNotification(targetType, targetID)
	if err != nil {
		targetLabel = fmt.Sprintf("konten (%s)", targetType)
	}

	if err := s.deleteContentTarget(targetType, targetID); err != nil {
		return err
	}

	reason := "Melanggar kebijakan komunitas"
	if adminNote != nil && *adminNote != "" {
		reason = *adminNote
	}
	body := fmt.Sprintf("%s dihapus oleh admin. Alasan: %s", targetLabel, reason)

	_ = s.notifSvc.Notify(
		ownerID,
		"content_deleted_by_admin",
		"Konten dihapus admin",
		body,
		targetType,
		targetID,
	)

	detail := fmt.Sprintf("Menghapus konten %s ID %d", targetType, targetID)
	_ = s.RecordActivityLog(adminID, "DELETE_CONTENT", targetType, targetID, &detail, &ip, &userAgent)

	return nil
}

// ─── Activity Logs ────────────────────────────────────────────────────────────

func (s *adminService) RecordActivityLog(adminID uint, action, targetType string, targetID uint, details *string, ip, userAgent *string) error {
	if adminID == 0 {
		return nil
	}
	log := &models.AdminActivityLog{
		AdminID:    adminID,
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		Details:    details,
		IPAddress:  ip,
		UserAgent:  userAgent,
	}
	return s.logRepo.CreateLog(log)
}

func (s *adminService) GetAdminActivityLogs(page, limit int, actionFilter, targetTypeFilter string) ([]models.AdminActivityLog, int64, error) {
	return s.logRepo.FindLogs(page, limit, actionFilter, targetTypeFilter)
}

func (s *adminService) buildAdminReportView(report *models.Report) AdminReportView {
	label, redirectURL, exists := s.resolveReportTargetMeta(report.TargetType, report.TargetID)
	return AdminReportView{
		Report:            *report,
		TargetLabel:       label,
		TargetRedirectURL: redirectURL,
		TargetExists:      exists,
	}
}

func (s *adminService) resolveReportTargetMeta(targetType string, targetID uint) (string, string, bool) {
	meta, err := s.adminRepo.FindReportTarget(targetType, targetID)
	if err != nil || meta == nil {
		return s.missingTargetMeta(targetType, targetID, err)
	}
	switch targetType {
	case "post":
		return fmt.Sprintf("Post \"%s\"", TruncateText(meta.Title, 80)), fmt.Sprintf("/feed/%d", meta.ID), true
	case "comment":
		return fmt.Sprintf("Komentar \"%s\"", TruncateText(meta.Content, 80)), fmt.Sprintf("/feed/%d", meta.ParentID), true
	case "group":
		return fmt.Sprintf("Grup \"%s\"", TruncateText(meta.Title, 80)), fmt.Sprintf("/groups/%d", meta.ID), true
	case "group_article":
		return fmt.Sprintf("Artikel grup \"%s\"", TruncateText(meta.Title, 80)), fmt.Sprintf("/groups/%d/article/%d", meta.ParentID, meta.ID), true
	case "event":
		return fmt.Sprintf("Event \"%s\"", TruncateText(meta.Title, 80)), fmt.Sprintf("/events/%d", meta.ID), true
	case "job":
		return fmt.Sprintf("Lowongan \"%s\"", TruncateText(meta.Title, 80)), fmt.Sprintf("/jobs/%d", meta.ID), true
	default:
		return fmt.Sprintf("Konten (%s) ID %d", targetType, targetID), "", false
	}
}

func (s *adminService) missingTargetMeta(targetType string, targetID uint, err error) (string, string, bool) {
	if repository.IsNotFound(err) {
		return fmt.Sprintf("Konten (%s) ID %d [sudah dihapus]", targetType, targetID), "", false
	}
	return fmt.Sprintf("Konten (%s) ID %d", targetType, targetID), "", false
}

func (s *adminService) describeTargetForNotification(targetType string, targetID uint) (string, error) {
	label, _, exists := s.resolveReportTargetMeta(targetType, targetID)
	if !exists {
		return "", ErrNotFound
	}
	return label, nil
}

func (s *adminService) findContentOwner(targetType string, targetID uint) (uint, error) {
	switch targetType {
	case "post", "group", "event", "job", "comment", "group_article":
		meta, err := s.adminRepo.FindReportTarget(targetType, targetID)
		if err != nil {
			if repository.IsNotFound(err) {
				return 0, NotFoundError("konten tidak ditemukan")
			}
			return 0, err
		}
		return meta.OwnerID, nil
	default:
		return 0, BadRequestError("tipe target laporan tidak didukung")
	}
}

func (s *adminService) deleteContentTarget(targetType string, targetID uint) error {
	switch targetType {
	case "post":
		return s.adminRepo.DeletePost(targetID)
	case "group":
		return s.adminRepo.DeleteGroup(targetID)
	case "event":
		return s.adminRepo.DeleteEvent(targetID)
	case "job":
		return s.adminRepo.DeleteJob(targetID)
	case "comment":
		return s.adminRepo.DeleteComment(targetID)
	case "group_article":
		return s.adminRepo.DeleteGroupArticle(targetID)
	default:
		return BadRequestError("tipe target laporan tidak didukung")
	}
}

// ─── Categories ───────────────────────────────────────────────────────────────

func (s *adminService) GetCategories() ([]models.Category, error) {
	cats, err := s.categoryRepo.FindAll()
	if err != nil {
		return nil, errors.New("gagal mengambil daftar kategori")
	}
	return cats, nil
}

func (s *adminService) CreateCategory(req CategoryRequest) (*models.Category, error) {
	if req.Name == "" {
		return nil, errors.New("nama kategori wajib diisi")
	}
	if req.Name == generalCategoryName {
		return nil, errors.New("kategori General sudah tersedia sebagai kategori cadangan")
	}
	cat := &models.Category{Name: req.Name, Description: req.Description}
	if err := s.categoryRepo.Create(cat); err != nil {
		return nil, errors.New("gagal membuat kategori (nama mungkin sudah ada)")
	}
	return cat, nil
}

func (s *adminService) UpdateCategory(id uint, req CategoryRequest) (*models.Category, error) {
	updated, err := s.categoryRepo.UpdateAndRenameContent(id, req.Name, req.Description)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, NotFoundError("kategori tidak ditemukan")
		}
		return nil, err
	}
	return updated, nil
}

func (s *adminService) DeleteCategory(id uint) error {
	err := s.categoryRepo.DeleteAndReassignToFallback(id, generalCategoryName)
	if err != nil {
		if repository.IsNotFound(err) {
			return NotFoundError("kategori tidak ditemukan")
		}
		return err
	}
	return nil
}
