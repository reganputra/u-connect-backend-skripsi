package repository

import (
	"strings"
	"time"

	"github.com/reganputra/skripsi-backend/models"
	"gorm.io/gorm"
)

type AdminRepository interface {
	// Dashboard
	GetStats() (map[string]int64, error)

	// User management
	FindUsers(page, limit int, role, search string) ([]AdminUserWithProfile, int64, error)
	FindUserByID(id uint) (*models.User, error)
	UpdateUser(u *models.User) error
	UpdateUserStatus(userID uint, active bool) error
	UpdateUserRole(userID uint, role string) error
	BumpTokenVersion(userID uint) error

	// Direct content deletion & report target resolution (M-1)
	DeletePost(id uint) error
	DeleteGroup(id uint) error
	DeleteEvent(id uint) error
	DeleteJob(id uint) error
	DeleteComment(id uint) error
	DeleteGroupArticle(id uint) error
	FindReportTarget(targetType string, targetID uint) (*ReportTargetMeta, error)
}

// ReportTargetMeta carries the lightweight projection used to render reported
// items and notify content owners without leaking *gorm.DB into AdminService.
type ReportTargetMeta struct {
	ID       uint
	Title    string
	Content  string
	ParentID uint // post_id for comment, group_id for group_article
	OwnerID  uint
}

// AdminUserWithProfile is the flat DTO returned by the admin user list.
// It joins User + UserProfile so the frontend can display AND edit profile
// fields inline without a separate profile request.
type AdminUserWithProfile struct {
	// User fields
	ID        uint      `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	IsActive  bool      `json:"is_active"`
	CreatedAt time.Time `json:"created_at"`
	// Profile fields (nullable — user may not have a profile yet)
	Name              *string `json:"name"`
	ProfilePicture    *string `json:"profile_picture"`
	Bio               *string `json:"bio"`
	Skills            *string `json:"skills"`
	Interests         *string `json:"interests"`
	Position          *string `json:"position"`
	IndustryName      *string `json:"industry_name"`
	MentorQuota       *int    `json:"mentor_quota"`
	MentorDescription *string `json:"mentor_description"`
}

type adminRepository struct{ db *gorm.DB }

func NewAdminRepository(db *gorm.DB) AdminRepository {
	return &adminRepository{db: db}
}

// ─── Dashboard ────────────────────────────────────────────────────────────────

func (r *adminRepository) GetStats() (map[string]int64, error) {
	stats := make(map[string]int64)
	counts := []struct {
		key   string
		model interface{}
		where string
	}{
		{"users", &models.User{}, ""},
		{"posts", &models.Post{}, ""},
		{"groups", &models.Group{}, ""},
		{"events", &models.Event{}, ""},
		{"jobs", &models.Job{}, ""},
		{"reports_pending", &models.Report{}, "status = 'pending'"},
	}
	for _, c := range counts {
		var n int64
		q := r.db.Model(c.model)
		if c.where != "" {
			q = q.Where(c.where)
		}
		if err := q.Count(&n).Error; err != nil {
			return nil, err
		}
		stats[c.key] = n
	}
	return stats, nil
}

// ─── User Management ──────────────────────────────────────────────────────────

func (r *adminRepository) FindUsers(page, limit int, role, search string) ([]AdminUserWithProfile, int64, error) {
	var results []AdminUserWithProfile
	var total int64
	offset := (page - 1) * limit

	q := r.db.Table("users u").
		Select(`u.id, u.email, u.role, u.is_active, u.created_at, u.name,
			   up.profile_picture, up.bio,
			   up.skills, up.interests, up.position,
			   up.industry_name, up.mentor_quota, up.mentor_description`).
		Joins("LEFT JOIN user_profiles up ON up.user_id = u.id")

	if role != "" {
		q = q.Where("u.role = ?", role)
	}
	if s := strings.TrimSpace(search); s != "" {
		like := "%" + strings.ToLower(s) + "%"
		q = q.Where("LOWER(u.email) LIKE ? OR LOWER(u.name) LIKE ?", like, like)
	}

	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := q.Order("u.created_at DESC").Offset(offset).Limit(limit).Scan(&results).Error
	return results, total, err
}

func (r *adminRepository) FindUserByID(id uint) (*models.User, error) {
	var u models.User
	if err := r.db.First(&u, id).Error; err != nil {
		return nil, err
	}
	return &u, nil
}

// UpdateUser uses optimistic version matching, never Save's insert fallback.
func (r *adminRepository) UpdateUser(u *models.User) error {
	result := r.db.Model(&models.User{}).Where("id = ? AND token_version = ?", u.ID, u.TokenVersion).
		Updates(map[string]interface{}{"role": u.Role, "is_active": u.IsActive, "token_version": gorm.Expr("token_version + 1")})
	if err := requireUserUpdate(result); err != nil {
		return err
	}
	u.TokenVersion++
	return nil
}

// Security state and revocation are committed by the same SQL statement.
// Separate field-specific methods prevent stale reads overwriting other security fields.
func (r *adminRepository) UpdateUserStatus(id uint, active bool) error {
	return requireUserUpdate(r.db.Model(&models.User{}).Where("id = ?", id).
		Updates(map[string]interface{}{"is_active": active, "token_version": gorm.Expr("token_version + 1")}))
}

func (r *adminRepository) UpdateUserRole(id uint, role string) error {
	return requireUserUpdate(r.db.Model(&models.User{}).Where("id = ?", id).
		Updates(map[string]interface{}{"role": role, "token_version": gorm.Expr("token_version + 1")}))
}

func (r *adminRepository) BumpTokenVersion(userID uint) error {
	return r.db.Model(&models.User{}).Where("id = ?", userID).UpdateColumn("token_version", gorm.Expr("token_version + 1")).Error
}

// ─── Direct Content Deletion ──────────────────────────────────────────────────

func (r *adminRepository) DeletePost(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("post_id = ?", id).Delete(&models.Reaction{}).Error; err != nil {
			return err
		}
		if err := tx.Where("comment_id IN (SELECT id FROM comments WHERE post_id = ?)", id).Delete(&models.Reaction{}).Error; err != nil {
			return err
		}
		if err := tx.Where("post_id = ?", id).Delete(&models.Vote{}).Error; err != nil {
			return err
		}
		if err := tx.Where("comment_id IN (SELECT id FROM comments WHERE post_id = ?)", id).Delete(&models.Vote{}).Error; err != nil {
			return err
		}
		if err := tx.Where("post_id = ?", id).Delete(&models.Comment{}).Error; err != nil {
			return err
		}
		if err := tx.Where("post_id = ?", id).Delete(&models.PostImage{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Post{}, id).Error
	})
}

func (r *adminRepository) DeleteGroup(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("article_id IN (SELECT id FROM group_articles WHERE group_id = ?)", id).Delete(&models.GroupReaction{}).Error; err != nil {
			return err
		}
		if err := tx.Where("comment_id IN (SELECT id FROM group_comments WHERE article_id IN (SELECT id FROM group_articles WHERE group_id = ?))", id).Delete(&models.GroupReaction{}).Error; err != nil {
			return err
		}
		if err := tx.Where("article_id IN (SELECT id FROM group_articles WHERE group_id = ?)", id).Delete(&models.GroupComment{}).Error; err != nil {
			return err
		}
		if err := tx.Where("article_id IN (SELECT id FROM group_articles WHERE group_id = ?)", id).Delete(&models.GroupArticleImage{}).Error; err != nil {
			return err
		}
		if err := tx.Where("group_id = ?", id).Delete(&models.GroupArticle{}).Error; err != nil {
			return err
		}
		if err := tx.Where("group_id = ?", id).Delete(&models.GroupMember{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Group{}, id).Error
	})
}

func (r *adminRepository) DeleteComment(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("comment_id = ?", id).Delete(&models.Reaction{}).Error; err != nil {
			return err
		}
		if err := tx.Where("comment_id = ?", id).Delete(&models.Vote{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Comment{}, id).Error
	})
}

func (r *adminRepository) DeleteGroupArticle(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("article_id = ?", id).Delete(&models.GroupReaction{}).Error; err != nil {
			return err
		}
		if err := tx.Where("comment_id IN (SELECT id FROM group_comments WHERE article_id = ?)", id).Delete(&models.GroupReaction{}).Error; err != nil {
			return err
		}
		if err := tx.Where("article_id = ?", id).Delete(&models.GroupComment{}).Error; err != nil {
			return err
		}
		if err := tx.Where("article_id = ?", id).Delete(&models.GroupArticleImage{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.GroupArticle{}, id).Error
	})
}

func (r *adminRepository) FindReportTarget(targetType string, targetID uint) (*ReportTargetMeta, error) {
	switch targetType {
	case "post":
		var post models.Post
		if err := r.db.Select("id", "title", "user_id").First(&post, targetID).Error; err != nil {
			return nil, err
		}
		return &ReportTargetMeta{ID: post.ID, Title: post.Title, OwnerID: post.UserID}, nil
	case "comment":
		var comment models.Comment
		if err := r.db.Select("id", "content", "post_id", "user_id").First(&comment, targetID).Error; err != nil {
			return nil, err
		}
		return &ReportTargetMeta{ID: comment.ID, Content: comment.Content, ParentID: comment.PostID, OwnerID: comment.UserID}, nil
	case "group":
		var group models.Group
		if err := r.db.Select("id", "title", "owner_id").First(&group, targetID).Error; err != nil {
			return nil, err
		}
		return &ReportTargetMeta{ID: group.ID, Title: group.Title, OwnerID: group.OwnerID}, nil
	case "group_article":
		var article models.GroupArticle
		if err := r.db.Select("id", "title", "group_id", "user_id").First(&article, targetID).Error; err != nil {
			return nil, err
		}
		return &ReportTargetMeta{ID: article.ID, Title: article.Title, ParentID: article.GroupID, OwnerID: article.UserID}, nil
	case "event":
		var event models.Event
		if err := r.db.Select("id", "title", "user_id").First(&event, targetID).Error; err != nil {
			return nil, err
		}
		return &ReportTargetMeta{ID: event.ID, Title: event.Title, OwnerID: event.UserID}, nil
	case "job":
		var job models.Job
		if err := r.db.Select("id", "title", "user_id").First(&job, targetID).Error; err != nil {
			return nil, err
		}
		return &ReportTargetMeta{ID: job.ID, Title: job.Title, OwnerID: job.UserID}, nil
	default:
		return nil, gorm.ErrRecordNotFound
	}
}

func (r *adminRepository) DeleteEvent(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("event_id = ?", id).Delete(&models.EventRegistration{}).Error; err != nil {
			return err
		}
		if err := tx.Where("event_id = ?", id).Delete(&models.EventAgenda{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Event{}, id).Error
	})
}

func (r *adminRepository) DeleteJob(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("job_id = ?", id).Delete(&models.JobApplication{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Job{}, id).Error
	})
}
