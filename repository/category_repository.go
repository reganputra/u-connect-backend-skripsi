package repository

import (
	"errors"

	"github.com/reganputra/skripsi-backend/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CategoryRepository interface {
	Create(c *models.Category) error
	FindAll() ([]models.Category, error)
	FindByID(id uint) (*models.Category, error)
	Update(c *models.Category) error
	Delete(id uint) error
	// M-1: Transactional category rename/delete with content reassignment
	UpdateAndRenameContent(id uint, newName string, newDesc *string) (*models.Category, error)
	DeleteAndReassignToFallback(id uint, fallbackName string) error
}

type categoryRepository struct{ db *gorm.DB }

func NewCategoryRepository(db *gorm.DB) CategoryRepository {
	return &categoryRepository{db: db}
}

func (r *categoryRepository) Create(c *models.Category) error {
	return r.db.Create(c).Error
}

func (r *categoryRepository) FindAll() ([]models.Category, error) {
	var cats []models.Category
	err := r.db.Order("name asc").Find(&cats).Error
	return cats, err
}

func (r *categoryRepository) FindByID(id uint) (*models.Category, error) {
	var c models.Category
	if err := r.db.First(&c, id).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *categoryRepository) Update(c *models.Category) error {
	return r.db.Save(c).Error
}

func (r *categoryRepository) Delete(id uint) error {
	return r.db.Delete(&models.Category{}, id).Error
}

func (r *categoryRepository) UpdateAndRenameContent(id uint, newName string, newDesc *string) (*models.Category, error) {
	var updated *models.Category
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var cat models.Category
		if err := tx.First(&cat, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return gorm.ErrRecordNotFound
			}
			return err
		}

		oldName := cat.Name
		if newName != "" {
			cat.Name = newName
		}
		if newDesc != nil {
			cat.Description = newDesc
		}

		if err := tx.Save(&cat).Error; err != nil {
			return errors.New("gagal memperbarui kategori")
		}

		if newName != "" && newName != oldName {
			if err := replaceCategoryInContentTx(tx, oldName, newName); err != nil {
				return err
			}
		}

		updated = &cat
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

func (r *categoryRepository) DeleteAndReassignToFallback(id uint, fallbackName string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var cat models.Category
		if err := tx.First(&cat, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return gorm.ErrRecordNotFound
			}
			return err
		}
		if cat.Name == fallbackName {
			return errors.New("kategori General tidak dapat dihapus")
		}

		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "name"}},
			DoNothing: true,
		}).Create(&models.Category{Name: fallbackName}).Error; err != nil {
			return errors.New("gagal menyiapkan kategori General")
		}

		if err := replaceCategoryInContentTx(tx, cat.Name, fallbackName); err != nil {
			return err
		}
		if err := tx.Delete(&models.Category{}, id).Error; err != nil {
			return errors.New("gagal menghapus kategori")
		}
		return nil
	})
}

func replaceCategoryInContentTx(tx *gorm.DB, oldName, newName string) error {
	if err := tx.Model(&models.Post{}).Where("category = ?", oldName).Update("category", newName).Error; err != nil {
		return errors.New("gagal memperbarui kategori pada postingan")
	}
	if err := tx.Model(&models.Group{}).Where("category = ?", oldName).Update("category", newName).Error; err != nil {
		return errors.New("gagal memperbarui kategori pada grup")
	}
	if err := tx.Model(&models.PortfolioItem{}).Where("category = ?", oldName).Update("category", newName).Error; err != nil {
		return errors.New("gagal memperbarui kategori pada portofolio")
	}
	return nil
}
