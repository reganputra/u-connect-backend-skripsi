package service

import (
	"errors"
	"fmt"

	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
)

type FollowService interface {
	Follow(followerID, followingID uint, followerRole string) error
	Unfollow(followerID, followingID uint) error
	GetFollowers(userID uint) ([]models.User, error)
	GetFollowing(userID uint) ([]models.User, error)
}

type followService struct {
	repo     repository.FollowRepository
	userRepo repository.UserRepository
	notifSvc NotificationService
}

func NewFollowService(repo repository.FollowRepository, userRepo repository.UserRepository, notifSvc NotificationService) FollowService {
	return &followService{repo: repo, userRepo: userRepo, notifSvc: notifSvc}
}

func (s *followService) Follow(followerID, followingID uint, followerRole string) error {
	// Role guard
	if followerRole != constant.RoleStudent && followerRole != constant.RoleAlumni {
		return ForbiddenError("hanya student dan alumni yang dapat mengikuti pengguna")
	}
	// Self-follow guard
	if followerID == followingID {
		return BadRequestError("tidak dapat mengikuti diri sendiri")
	}
	// Duplicate guard (pre-check to avoid unnecessary DB write)
	already, err := s.repo.IsFollowing(followerID, followingID)
	if err != nil {
		return err
	}
	if already {
		return ConflictError("anda sudah mengikuti pengguna ini")
	}
	if err := s.repo.Follow(followerID, followingID); err != nil {
		// Race condition: another request created the row between IsFollowing and Follow.
		if errors.Is(err, repository.ErrAlreadyFollowing) {
			return ConflictError("anda sudah mengikuti pengguna ini")
		}
		return err
	}
	// Notify the followed user
	if follower, err := s.userRepo.FindUserByID(followerID); err == nil {
		_ = s.notifSvc.Notify(
			followingID,
			"new_follower",
			"Pengikut baru",
			fmt.Sprintf("%s mulai mengikutimu", follower.Name),
			"follow",
			followerID,
		)
	}
	return nil
}

func (s *followService) Unfollow(followerID, followingID uint) error {
	if followerID == followingID {
		return errors.New("tidak dapat berhenti mengikuti diri sendiri")
	}
	following, err := s.repo.IsFollowing(followerID, followingID)
	if err != nil {
		return err
	}
	if !following {
		return errors.New("anda tidak mengikuti pengguna ini")
	}
	return s.repo.Unfollow(followerID, followingID)
}

func (s *followService) GetFollowers(userID uint) ([]models.User, error) {
	return s.repo.GetFollowers(userID)
}

func (s *followService) GetFollowing(userID uint) ([]models.User, error) {
	return s.repo.GetFollowing(userID)
}
