package repository

import (
	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type DirectorySummary struct {
	UserID            uint    `json:"user_id"`
	Name              string  `json:"name"`
	Role              string  `json:"role"`
	ProfilePicture    string  `json:"profile_picture"`
	Bio               *string `json:"bio"`
	Location          *string `json:"location"`
	JobStatus         *string `json:"job_status"`
	Position          *string `json:"position"`
	CompanyName       *string `json:"company_name"`
	Skills            *string `json:"skills"`
	Interests         *string `json:"interests"`
	MentorDescription *string `json:"mentor_description"`
}

type ProfileRepository interface {
	CreateProfile(profile *models.UserProfile) error
	FindProfileByUserID(userID uint) (*models.UserProfile, error)
	EnsureProfileExists(userID uint) error
	BackfillMissingPartnerProfiles() error
	UpdateProfile(profile *models.UserProfile) error
	UpdateProfileWithUserName(profile *models.UserProfile, userName *string) error
	DeleteProfileByUserID(userID uint) error
	AddExperience(exp *models.UserExperience) error
	FindExperienceByID(id uint) (*models.UserExperience, error)
	UpdateExperience(exp *models.UserExperience) error
	DeleteExperience(id uint) error
	// Directory browsing
	GetAllProfiles(page, limit int) ([]DirectorySummary, int64, error)
	SearchProfiles(query string, page, limit int) ([]DirectorySummary, int64, error)
	GetProfilesByRole(role string, page, limit int) ([]DirectorySummary, int64, error)
	// Admin: partial update of any user's profile
	PatchProfileByUserID(userID uint, updates map[string]interface{}) error
}

type profileRepository struct {
	db *gorm.DB
}

func NewProfileRepository(db *gorm.DB) ProfileRepository {
	return &profileRepository{db: db}
}

func (r *profileRepository) CreateProfile(profile *models.UserProfile) error {
	return r.db.Create(profile).Error
}

func (r *profileRepository) FindProfileByUserID(userID uint) (*models.UserProfile, error) {
	var profile models.UserProfile
	result := r.db.
		Preload("User").
		Preload("Experiences").
		Where("user_id = ?", userID).
		First(&profile)
	if result.Error != nil {
		return nil, result.Error
	}
	return &profile, nil
}

func (r *profileRepository) PatchProfileByUserID(userID uint, updates map[string]interface{}) error {
	return r.db.Model(&models.UserProfile{}).
		Where("user_id = ?", userID).
		Updates(updates).Error
}

func (r *profileRepository) EnsureProfileExists(userID uint) error {
	profile := &models.UserProfile{UserID: userID}
	return r.db.Where(models.UserProfile{UserID: userID}).FirstOrCreate(profile).Error
}

func (r *profileRepository) BackfillMissingPartnerProfiles() error {
	var missingUserIDs []uint
	if err := r.db.
		Table("users as u").
		Select("u.id").
		Joins("LEFT JOIN user_profiles up ON up.user_id = u.id").
		Where("u.role = ? AND up.user_id IS NULL", constant.RolePartner).
		Scan(&missingUserIDs).Error; err != nil {
		return err
	}

	for _, userID := range missingUserIDs {
		if err := r.EnsureProfileExists(userID); err != nil {
			return err
		}
	}

	return nil
}

func (r *profileRepository) UpdateProfile(profile *models.UserProfile) error {
	return r.db.Omit(clause.Associations).Save(profile).Error
}

// UpdateProfileWithUserName atomically updates users.name (when provided) and
// saves the user profile in a single transaction (C-3).
func (r *profileRepository) UpdateProfileWithUserName(profile *models.UserProfile, userName *string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if userName != nil && *userName != "" {
			if err := tx.Model(&models.User{}).Where("id = ?", profile.UserID).Update("name", *userName).Error; err != nil {
				return err
			}
			profile.User.Name = *userName
		}
		return tx.Omit(clause.Associations).Save(profile).Error
	})
}

func (r *profileRepository) DeleteProfileByUserID(userID uint) error {
	return r.db.Where("user_id = ?", userID).Delete(&models.UserProfile{}).Error
}

func (r *profileRepository) AddExperience(exp *models.UserExperience) error {
	return r.db.Create(exp).Error
}

func (r *profileRepository) FindExperienceByID(id uint) (*models.UserExperience, error) {
	var exp models.UserExperience
	if err := r.db.First(&exp, id).Error; err != nil {
		return nil, err
	}
	return &exp, nil
}

func (r *profileRepository) UpdateExperience(exp *models.UserExperience) error {
	return r.db.Save(exp).Error
}

func (r *profileRepository) DeleteExperience(id uint) error {
	return r.db.Delete(&models.UserExperience{}, id).Error
}

// GetAllProfiles returns paginated list of all user profiles (newest first).
// Uses LEFT JOIN so users who haven't completed their profile still appear.
func (r *profileRepository) GetAllProfiles(page, limit int) ([]DirectorySummary, int64, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	var profiles []DirectorySummary
	var total int64

	base := r.db.
		Table("users as u").
		Select(
			"u.id AS user_id, u.name, u.role, "+
				"COALESCE(up.profile_picture, '') AS profile_picture, "+
				"up.bio, up.location, up.job_status, up.position, up.company_name, "+
				"up.skills, up.interests, up.mentor_description",
		).
		Joins("LEFT JOIN user_profiles up ON up.user_id = u.id").
		Where("u.role IN (?, ?, ?) AND u.is_active = true", constant.RoleStudent, constant.RoleAlumni, constant.RolePartner).
		Order("u.created_at DESC")

	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	err := base.Offset(offset).Limit(limit).Scan(&profiles).Error

	return profiles, total, err
}

// SearchProfiles searches profiles by name, skills, company, or interests.
func (r *profileRepository) SearchProfiles(query string, page, limit int) ([]DirectorySummary, int64, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	var profiles []DirectorySummary
	var total int64

	searchPattern := "%" + query + "%"

	base := r.db.
		Table("users as u").
		Select(
			"u.id AS user_id, u.name, u.role, "+
				"COALESCE(up.profile_picture, '') AS profile_picture, "+
				"up.bio, up.location, up.job_status, up.position, up.company_name, "+
				"up.skills, up.interests, up.mentor_description",
		).
		Joins("LEFT JOIN user_profiles up ON up.user_id = u.id").
		Where("u.role IN (?, ?, ?) AND u.is_active = true", constant.RoleStudent, constant.RoleAlumni, constant.RolePartner).
		Where(
			"u.name ILIKE ? OR up.skills ILIKE ? OR up.company_name ILIKE ? OR up.interests ILIKE ?",
			searchPattern, searchPattern, searchPattern, searchPattern,
		).
		Order("u.created_at DESC")

	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	err := base.Offset(offset).Limit(limit).Scan(&profiles).Error

	return profiles, total, err
}

// GetProfilesByRole returns paginated profiles filtered by user role.
func (r *profileRepository) GetProfilesByRole(role string, page, limit int) ([]DirectorySummary, int64, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	// Only allow filtering by student, alumni, or partner
	if !constant.IsValidDirectoryRole(role) {
		return []DirectorySummary{}, 0, nil
	}

	var profiles []DirectorySummary
	var total int64

	base := r.db.
		Table("users as u").
		Select(
			"u.id AS user_id, u.name, u.role, "+
				"COALESCE(up.profile_picture, '') AS profile_picture, "+
				"up.bio, up.location, up.job_status, up.position, up.company_name, "+
				"up.skills, up.interests, up.mentor_description",
		).
		Joins("LEFT JOIN user_profiles up ON up.user_id = u.id").
		Where("u.role = ? AND u.is_active = true", role).
		Order("u.created_at DESC")

	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	err := base.Offset(offset).Limit(limit).Scan(&profiles).Error

	return profiles, total, err
}
