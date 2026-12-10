package repository

import (
	"github.com/reganputra/skripsi-backend/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CompanyRepository interface {
	CreateCompanyProfile(profile *models.CompanyProfile) error
	CreateCompanyAndLinkUser(profile *models.CompanyProfile, userID uint, companyName string, updateUserCompany, ensureUserProfile bool) error
	LinkUserToCompany(userID uint, companyName string, updateUserCompany, ensureUserProfile bool) error
	FindCompanyProfileByName(name string) (*models.CompanyProfile, error)
	FindCompanyProfileByID(id uint) (*models.CompanyProfile, error)
	UpdateCompanyProfile(profile *models.CompanyProfile) error
	DeleteCompanyProfile(id uint) error
}

type companyRepository struct {
	db *gorm.DB
}

func NewCompanyRepository(db *gorm.DB) CompanyRepository {
	return &companyRepository{db: db}
}

func (r *companyRepository) CreateCompanyProfile(profile *models.CompanyProfile) error {
	return r.db.Create(profile).Error
}

// CreateCompanyAndLinkUser atomically creates a CompanyProfile, updates the user's
// company_name (if requested), and ensures a UserProfile row exists (C-3).
func (r *companyRepository) CreateCompanyAndLinkUser(profile *models.CompanyProfile, userID uint, companyName string, updateUserCompany, ensureUserProfile bool) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(profile).Error; err != nil {
			return err
		}
		if updateUserCompany {
			if err := tx.Model(&models.User{}).Where("id = ?", userID).Update("company_name", companyName).Error; err != nil {
				return err
			}
		}
		if ensureUserProfile {
			up := &models.UserProfile{UserID: userID}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "user_id"}},
				DoNothing: true,
			}).Create(up).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// LinkUserToCompany atomically updates the user's company_name (if requested)
// and ensures a UserProfile row exists (C-3).
func (r *companyRepository) LinkUserToCompany(userID uint, companyName string, updateUserCompany, ensureUserProfile bool) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if updateUserCompany {
			if err := tx.Model(&models.User{}).Where("id = ?", userID).Update("company_name", companyName).Error; err != nil {
				return err
			}
		}
		if ensureUserProfile {
			up := &models.UserProfile{UserID: userID}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "user_id"}},
				DoNothing: true,
			}).Create(up).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *companyRepository) FindCompanyProfileByName(name string) (*models.CompanyProfile, error) {
	var profile models.CompanyProfile
	result := r.db.Where("company_name = ?", name).First(&profile)
	if result.Error != nil {
		return nil, result.Error
	}
	return &profile, nil
}

func (r *companyRepository) FindCompanyProfileByID(id uint) (*models.CompanyProfile, error) {
	var profile models.CompanyProfile
	if err := r.db.First(&profile, id).Error; err != nil {
		return nil, err
	}
	return &profile, nil
}

func (r *companyRepository) UpdateCompanyProfile(profile *models.CompanyProfile) error {
	return r.db.Save(profile).Error
}

func (r *companyRepository) DeleteCompanyProfile(id uint) error {
	return r.db.Delete(&models.CompanyProfile{}, id).Error
}
