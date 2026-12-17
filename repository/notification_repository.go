package repository

import (
	"fmt"
	"time"

	"github.com/reganputra/skripsi-backend/models"
	"gorm.io/gorm"
)

type NotificationRepository interface {
	Create(n *models.Notification) error
	CreateBatch(notifications []*models.Notification) error
	UpdateRedirectURL(id uint, url string) error
	MarkDelivered(id uint, deliveredAt time.Time) error
	ResolveRedirectURL(userID uint, refType string, refID uint) string
	GetByUserID(userID uint, page, limit int) ([]models.Notification, int64, error)
	MarkAsRead(notificationID, userID uint) error
	MarkAllAsRead(userID uint) error
	CountUnread(userID uint) (int64, error)
	ExistsRecent(userID uint, notifType, refType string, refID uint, within time.Duration) (bool, error)
}

type notificationRepository struct {
	db *gorm.DB
}

func NewNotificationRepository(db *gorm.DB) NotificationRepository {
	return &notificationRepository{db: db}
}

func (r *notificationRepository) Create(n *models.Notification) error {
	return r.db.Create(n).Error
}

func (r *notificationRepository) CreateBatch(notifications []*models.Notification) error {
	if len(notifications) == 0 {
		return nil
	}
	return r.db.CreateInBatches(notifications, 500).Error
}

func (r *notificationRepository) UpdateRedirectURL(id uint, url string) error {
	return r.db.Model(&models.Notification{}).Where("id = ?", id).Update("redirect_url", url).Error
}

func (r *notificationRepository) MarkDelivered(id uint, deliveredAt time.Time) error {
	if id == 0 {
		return nil
	}
	return r.db.Model(&models.Notification{}).Where("id = ?", id).Update("delivered_at", deliveredAt).Error
}

// ResolveRedirectURL computes the frontend route for a notification reference (M-1).
func (r *notificationRepository) ResolveRedirectURL(userID uint, refType string, refID uint) string {
	switch refType {
	case "post":
		return fmt.Sprintf("/feed/%d", refID)
	case "comment":
		if r.db != nil {
			var comment models.Comment
			if err := r.db.Select("id", "post_id").First(&comment, refID).Error; err == nil {
				return fmt.Sprintf("/feed/%d", comment.PostID)
			}
		}
		return fmt.Sprintf("/comments/%d", refID)
	case "group":
		return fmt.Sprintf("/groups/%d", refID)
	case "group_article":
		if r.db != nil {
			var article models.GroupArticle
			if err := r.db.Select("id", "group_id").First(&article, refID).Error; err == nil {
				return fmt.Sprintf("/groups/%d/article/%d", article.GroupID, article.ID)
			}
		}
		return fmt.Sprintf("/groups/articles/%d", refID)
	case "group_comment":
		if r.db != nil {
			var row struct {
				ArticleID uint
				GroupID   uint
			}
			r.db.Raw(`
				SELECT gc.article_id, ga.group_id
				FROM group_comments gc
				JOIN group_articles ga ON ga.id = gc.article_id
				WHERE gc.id = ? AND gc.deleted_at IS NULL AND ga.deleted_at IS NULL
			`, refID).Scan(&row)
			if row.ArticleID != 0 {
				return fmt.Sprintf("/groups/%d/article/%d", row.GroupID, row.ArticleID)
			}
		}
		return fmt.Sprintf("/groups/comments/%d", refID)
	case "event":
		return fmt.Sprintf("/events/%d", refID)
	case "job":
		return fmt.Sprintf("/jobs/%d", refID)
	case "job_application":
		return "/jobs/applications/mine"
	case "follow":
		return fmt.Sprintf("/directory/%d", refID)
	case "mentor_request":
		return "/student/requests"
	case "report":
		return "/reports/mine"
	case "message":
		if r.db != nil {
			var msg models.Message
			if err := r.db.Select("id", "sender_id", "receiver_id").First(&msg, refID).Error; err == nil {
				if msg.ReceiverID == userID {
					return fmt.Sprintf("/messages/%d", msg.SenderID)
				}
				if msg.SenderID == userID {
					return fmt.Sprintf("/messages/%d", msg.ReceiverID)
				}
			}
		}
		return "/messages"
	case "announcement":
		if r.db != nil {
			var a models.Announcement
			if err := r.db.Select("id", "action_url").First(&a, refID).Error; err == nil && a.ActionURL != nil {
				return *a.ActionURL
			}
		}
		return ""
	default:
		return ""
	}
}

func (r *notificationRepository) GetByUserID(userID uint, page, limit int) ([]models.Notification, int64, error) {
	var notifications []models.Notification
	var total int64

	base := r.db.Model(&models.Notification{}).Where("user_id = ?", userID)
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	err := base.Order("created_at DESC").Offset(offset).Limit(limit).Find(&notifications).Error
	return notifications, total, err
}

func (r *notificationRepository) MarkAsRead(notificationID, userID uint) error {
	result := r.db.Model(&models.Notification{}).
		Where("id = ? AND user_id = ?", notificationID, userID).
		Update("is_read", true)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *notificationRepository) MarkAllAsRead(userID uint) error {
	return r.db.Model(&models.Notification{}).
		Where("user_id = ? AND is_read = false", userID).
		Update("is_read", true).Error
}

func (r *notificationRepository) CountUnread(userID uint) (int64, error) {
	var count int64
	err := r.db.Model(&models.Notification{}).
		Where("user_id = ? AND is_read = false", userID).
		Count(&count).Error
	return count, err
}

func (r *notificationRepository) ExistsRecent(userID uint, notifType, refType string, refID uint, within time.Duration) (bool, error) {
	var count int64
	since := time.Now().Add(-within)
	err := r.db.Model(&models.Notification{}).
		Where("user_id = ? AND notification_type = ? AND reference_type = ? AND reference_id = ? AND created_at >= ?",
			userID, notifType, refType, refID, since).
		Count(&count).Error
	return count > 0, err
}
