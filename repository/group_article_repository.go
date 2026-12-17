package repository

import (
	"github.com/reganputra/skripsi-backend/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type GroupArticleRepository interface {
	CreateGroupArticle(article *models.GroupArticle) error
	FindGroupArticles(groupID uint) ([]models.GroupArticle, error)
	// FindGroupArticlesPaginated returns paginated articles without comments;
	// use for group detail to avoid loading unbounded nested data.
	FindGroupArticlesPaginated(groupID uint, page, limit int) ([]models.GroupArticle, int64, error)
	FindGroupArticleByID(id uint) (*models.GroupArticle, error)
	FindAllCommentsByArticleID(articleID uint) ([]models.GroupComment, error)
	UpdateGroupArticle(article *models.GroupArticle) error
	DeleteGroupArticle(id uint) error
	// Image management
	FindArticleImages(articleID uint) ([]models.GroupArticleImage, error)
	DeleteArticleImages(articleID uint) error
	CreateArticleImage(img *models.GroupArticleImage) error
	// C-3: Atomic helpers
	CreateArticleWithImages(article *models.GroupArticle, imageURLs []string) error
	UpdateArticleWithImages(article *models.GroupArticle, imageURLs []string) error
}

type groupArticleRepository struct {
	db *gorm.DB
}

func NewGroupArticleRepository(db *gorm.DB) GroupArticleRepository {
	return &groupArticleRepository{db: db}
}

func (r *groupArticleRepository) CreateGroupArticle(article *models.GroupArticle) error {
	return r.db.Create(article).Error
}

func (r *groupArticleRepository) FindGroupArticles(groupID uint) ([]models.GroupArticle, error) {
	var articles []models.GroupArticle
	err := r.db.
		Where("group_id = ?", groupID).
		Preload("User").
		Preload("User.Profile").
		Order("created_at desc").
		Find(&articles).Error
	return articles, err
}

// FindGroupArticlesPaginated returns articles for a group with pagination.
// It does NOT preload comments (use GetGroupArticleDetail for that),
// keeping this query bounded for use in group detail responses.
func (r *groupArticleRepository) FindGroupArticlesPaginated(groupID uint, page, limit int) ([]models.GroupArticle, int64, error) {
	var articles []models.GroupArticle
	var total int64

	base := r.db.Model(&models.GroupArticle{}).Where("group_id = ?", groupID)
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	err := r.db.
		Where("group_id = ?", groupID).
		Preload("User").
		Preload("User.Profile").
		Preload("Medias").
		Preload("Reactions").
		Order("created_at desc").
		Offset(offset).
		Limit(limit).
		Find(&articles).Error
	return articles, total, err
}

func (r *groupArticleRepository) FindGroupArticleByID(id uint) (*models.GroupArticle, error) {
	var article models.GroupArticle
	err := r.db.
		Preload("User").
		Preload("User.Profile").
		Preload("Reactions").
		First(&article, id).Error
	if err != nil {
		return nil, err
	}
	return &article, nil
}

func (r *groupArticleRepository) FindAllCommentsByArticleID(articleID uint) ([]models.GroupComment, error) {
	var comments []models.GroupComment
	err := r.db.
		Where("article_id = ?", articleID).
		Preload("User").
		Preload("User.Profile").
		Preload("Reactions").
		Order("created_at asc").
		Find(&comments).Error
	return comments, err
}

func (r *groupArticleRepository) UpdateGroupArticle(article *models.GroupArticle) error {
	return r.db.Save(article).Error
}

func (r *groupArticleRepository) DeleteGroupArticle(id uint) error {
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

// ─── Image management ─────────────────────────────────────────────────────────

func (r *groupArticleRepository) FindArticleImages(articleID uint) ([]models.GroupArticleImage, error) {
	var images []models.GroupArticleImage
	err := r.db.
		Where("article_id = ?", articleID).
		Order("created_at asc").
		Find(&images).Error
	return images, err
}

func (r *groupArticleRepository) DeleteArticleImages(articleID uint) error {
	return r.db.Where("article_id = ?", articleID).Delete(&models.GroupArticleImage{}).Error
}

func (r *groupArticleRepository) CreateArticleImage(img *models.GroupArticleImage) error {
	return r.db.Create(img).Error
}

func (r *groupArticleRepository) CreateArticleWithImages(article *models.GroupArticle, imageURLs []string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit(clause.Associations).Create(article).Error; err != nil {
			return err
		}
		createdImages := make([]models.GroupArticleImage, 0, len(imageURLs))
		for _, u := range imageURLs {
			if u == "" {
				continue
			}
			img := models.GroupArticleImage{ArticleID: article.ID, ImageURL: u}
			if err := tx.Create(&img).Error; err != nil {
				return err
			}
			createdImages = append(createdImages, img)
		}
		article.Medias = createdImages
		return nil
	})
}

func (r *groupArticleRepository) UpdateArticleWithImages(article *models.GroupArticle, imageURLs []string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var newImages []models.GroupArticleImage
		if len(imageURLs) > 0 {
			if err := tx.Where("article_id = ?", article.ID).Delete(&models.GroupArticleImage{}).Error; err != nil {
				return err
			}
			newImages = make([]models.GroupArticleImage, 0, len(imageURLs))
			for _, u := range imageURLs {
				if u == "" {
					continue
				}
				img := models.GroupArticleImage{ArticleID: article.ID, ImageURL: u}
				if err := tx.Create(&img).Error; err != nil {
					return err
				}
				newImages = append(newImages, img)
			}
		}
		if err := tx.Omit(clause.Associations).Save(article).Error; err != nil {
			return err
		}
		if len(imageURLs) > 0 {
			article.Medias = newImages
		}
		return nil
	})
}
