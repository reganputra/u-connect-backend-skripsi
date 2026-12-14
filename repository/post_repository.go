package repository

import (
	"github.com/reganputra/skripsi-backend/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PostListRow is a lightweight projection for the feed list — counts only, no nested slices.
type PostListRow struct {
	models.Post
	CommentCount  int `gorm:"column:comment_count"`
	ReactionCount int `gorm:"column:reaction_count"`
	VoteScore     int `gorm:"column:vote_score"`
}

const (
	detailEngagementPreloadLimit = 100
	commentEngagementPreloadLimit = 50
)

type PostRepository interface {
	CreatePost(post *models.Post) error
	FindPostsSummary(page, limit int) ([]PostListRow, int64, error)
	FindPostByID(id uint) (*models.Post, error)
	CountPostEngagement(postID uint) (reactionCount, voteScore, commentCount int64, err error)
	FindAllCommentsByPostID(postID uint) ([]models.Comment, error)
	FindCommentsByPostIDPaginated(postID uint, page, limit int) ([]models.Comment, int64, error)
	UpdatePost(post *models.Post) error
	DeletePost(id uint) error
	CreatePostImage(image *models.PostImage) error
	DeletePostImagesByPostID(postID uint) error
	// C-3: Atomic helpers
	CreatePostWithImages(post *models.Post, imageURLs []string) error
	UpdatePostWithImages(post *models.Post, imageURLs []string) error
	DB() *gorm.DB
}

type postRepository struct {
	db *gorm.DB
}

func NewPostRepository(db *gorm.DB) PostRepository {
	return &postRepository{db: db}
}

func (r *postRepository) CreatePost(post *models.Post) error {
	return r.db.Create(post).Error
}

// FindPostsSummary returns paginated posts with aggregated counts via SQL subqueries.
// Avoids N+1 caused by Preloading Comments/Reactions/Votes just to call len().
func (r *postRepository) FindPostsSummary(page, limit int) ([]PostListRow, int64, error) {
	var total int64
	if err := r.db.Model(&models.Post{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []PostListRow
	offset := (page - 1) * limit
	err := r.db.Raw(`
		SELECT
			p.*,
			u.id         AS "User__id",
			u.name       AS "User__name",
			u.email      AS "User__email",
			u.role       AS "User__role",
			u.is_active  AS "User__is_active",
			up.profile_picture AS "User__picture_url",
			(SELECT COUNT(*) FROM comments  c WHERE c.post_id = p.id AND c.deleted_at IS NULL)           AS comment_count,
			(SELECT COUNT(*) FROM reactions r WHERE r.post_id = p.id AND r.deleted_at IS NULL)           AS reaction_count,
			(SELECT COALESCE(SUM(v.value),0) FROM votes v WHERE v.post_id = p.id AND v.deleted_at IS NULL) AS vote_score
		FROM posts p
		JOIN users u ON u.id = p.user_id AND u.deleted_at IS NULL
		LEFT JOIN user_profiles up ON up.user_id = u.id AND up.deleted_at IS NULL
		WHERE p.deleted_at IS NULL
		ORDER BY p.created_at DESC
		LIMIT ? OFFSET ?
	`, limit, offset).Scan(&rows).Error
	return rows, total, err
}

func (r *postRepository) FindPostByID(id uint) (*models.Post, error) {
	var post models.Post
	err := r.db.
		Preload("User").
		Preload("User.Profile").
		Preload("Images").
		Preload("Reactions", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at DESC").Limit(detailEngagementPreloadLimit)
		}).
		Preload("Votes", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at DESC").Limit(detailEngagementPreloadLimit)
		}).
		First(&post, id).Error
	if err != nil {
		return nil, err
	}
	return &post, nil
}

func (r *postRepository) CountPostEngagement(postID uint) (reactionCount, voteScore, commentCount int64, err error) {
	var row struct {
		ReactionCount int64 `gorm:"column:reaction_count"`
		VoteScore     int64 `gorm:"column:vote_score"`
		CommentCount  int64 `gorm:"column:comment_count"`
	}
	err = r.db.Raw(`
		SELECT
			(SELECT COUNT(*) FROM reactions WHERE post_id = ? AND deleted_at IS NULL) AS reaction_count,
			(SELECT COALESCE(SUM(value), 0) FROM votes WHERE post_id = ? AND deleted_at IS NULL) AS vote_score,
			(SELECT COUNT(*) FROM comments WHERE post_id = ? AND deleted_at IS NULL) AS comment_count
	`, postID, postID, postID).Scan(&row).Error
	return row.ReactionCount, row.VoteScore, row.CommentCount, err
}

func (r *postRepository) FindAllCommentsByPostID(postID uint) ([]models.Comment, error) {
	comments, _, err := r.FindCommentsByPostIDPaginated(postID, 1, 50)
	return comments, err
}

// FindCommentsByPostIDPaginated returns a bounded page of comments ordered by
// created_at ASC with bounded reaction/vote preloads to prevent OOM on viral posts (M-3).
func (r *postRepository) FindCommentsByPostIDPaginated(postID uint, page, limit int) ([]models.Comment, int64, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	var total int64
	if err := r.db.Model(&models.Comment{}).Where("post_id = ?", postID).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var comments []models.Comment
	offset := (page - 1) * limit
	err := r.db.
		Where("post_id = ?", postID).
		Preload("User").
		Preload("User.Profile").
		Preload("Reactions", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at DESC").Limit(commentEngagementPreloadLimit)
		}).
		Preload("Votes", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at DESC").Limit(commentEngagementPreloadLimit)
		}).
		Order("created_at asc").
		Offset(offset).
		Limit(limit).
		Find(&comments).Error
	return comments, total, err
}

func (r *postRepository) UpdatePost(post *models.Post) error {
	return r.db.Save(post).Error
}

func (r *postRepository) DeletePost(id uint) error {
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

func (r *postRepository) CreatePostImage(image *models.PostImage) error {
	return r.db.Create(image).Error
}

func (r *postRepository) DeletePostImagesByPostID(postID uint) error {
	return r.db.Where("post_id = ?", postID).Delete(&models.PostImage{}).Error
}

func (r *postRepository) DB() *gorm.DB { return r.db }

// CreatePostWithImages creates post + images atomically.
func (r *postRepository) CreatePostWithImages(post *models.Post, imageURLs []string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit(clause.Associations).Create(post).Error; err != nil {
			return err
		}
		createdImages := make([]models.PostImage, 0, len(imageURLs))
		for _, u := range imageURLs {
			if u == "" {
				continue
			}
			img := models.PostImage{PostID: post.ID, ImageURL: u}
			if err := tx.Create(&img).Error; err != nil {
				return err
			}
			createdImages = append(createdImages, img)
		}
		post.Images = createdImages
		return nil
	})
}

// UpdatePostWithImages replaces images atomically (delete old, insert new) + saves post.
func (r *postRepository) UpdatePostWithImages(post *models.Post, imageURLs []string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var newImages []models.PostImage
		if len(imageURLs) > 0 {
			if err := tx.Where("post_id = ?", post.ID).Delete(&models.PostImage{}).Error; err != nil {
				return err
			}
			newImages = make([]models.PostImage, 0, len(imageURLs))
			for _, u := range imageURLs {
				if u == "" {
					continue
				}
				img := models.PostImage{PostID: post.ID, ImageURL: u}
				if err := tx.Create(&img).Error; err != nil {
					return err
				}
				newImages = append(newImages, img)
			}
		}
		// Omit associations so stale preloaded Images/User/Reactions/Votes are not re-saved.
		if err := tx.Omit(clause.Associations).Save(post).Error; err != nil {
			return err
		}
		if len(imageURLs) > 0 {
			post.Images = newImages
		}
		return nil
	})
}
