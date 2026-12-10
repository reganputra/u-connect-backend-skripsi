package service

import (
	"testing"

	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
	"gorm.io/gorm"
)

func TestReplacedAssetURLs(t *testing.T) {
	old := []string{"https://cdn/1.jpg", "https://cdn/2.jpg", "https://cdn/3.jpg", ""}
	keep := []string{"https://cdn/2.jpg", "https://cdn/4.jpg"}

	got := replacedAssetURLs(old, keep)
	if len(got) != 2 || got[0] != "https://cdn/1.jpg" || got[1] != "https://cdn/3.jpg" {
		t.Fatalf("replacedAssetURLs = %v, want [https://cdn/1.jpg https://cdn/3.jpg]", got)
	}
}

type stubProfileRepo struct {
	repository.ProfileRepository
	profile               *models.UserProfile
	updateWithNameCalled  bool
	updateWithNameUserArg *string
}

func (s *stubProfileRepo) FindProfileByUserID(userID uint) (*models.UserProfile, error) {
	return s.profile, nil
}

func (s *stubProfileRepo) UpdateProfileWithUserName(profile *models.UserProfile, userName *string) error {
	s.updateWithNameCalled = true
	s.updateWithNameUserArg = userName
	return nil
}

type stubUserRepoForProfile struct {
	repository.UserRepository
	updateNameCalled bool
}

func (s *stubUserRepoForProfile) UpdateUserName(userID uint, name string) error {
	s.updateNameCalled = true
	return nil
}

func TestUpdateProfileValidatesBeforeMutatingUserName(t *testing.T) {
	pRepo := &stubProfileRepo{
		profile: &models.UserProfile{
			Model:  gorm.Model{ID: 10},
			UserID: 7,
		},
	}
	uRepo := &stubUserRepoForProfile{}
	svc := NewProfileService(pRepo, uRepo)

	newName := "Should Not Be Saved"
	invalidStatus := "employed" // missing required position + company_name
	_, err := svc.UpdateProfile(7, ProfileRequest{
		Name:      &newName,
		JobStatus: &invalidStatus,
	})
	if err == nil {
		t.Fatal("expected validation error for employed without position/company_name")
	}
	if uRepo.updateNameCalled {
		t.Fatal("UpdateUserName was called before validation succeeded")
	}
	if pRepo.updateWithNameCalled {
		t.Fatal("UpdateProfileWithUserName was called despite validation failure")
	}
}

func TestUpdateProfileUsesAtomicUpdateWithUserName(t *testing.T) {
	pRepo := &stubProfileRepo{
		profile: &models.UserProfile{
			Model:  gorm.Model{ID: 10},
			UserID: 7,
		},
	}
	uRepo := &stubUserRepoForProfile{}
	svc := NewProfileService(pRepo, uRepo)

	newName := "Valid Name"
	bio := "Updated bio"
	_, err := svc.UpdateProfile(7, ProfileRequest{
		Name: &newName,
		Bio:  &bio,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if uRepo.updateNameCalled {
		t.Fatal("expected users.name update to go through atomic UpdateProfileWithUserName, not standalone UpdateUserName")
	}
	if !pRepo.updateWithNameCalled || pRepo.updateWithNameUserArg == nil || *pRepo.updateWithNameUserArg != newName {
		t.Fatalf("expected UpdateProfileWithUserName to be called with %q", newName)
	}
}
