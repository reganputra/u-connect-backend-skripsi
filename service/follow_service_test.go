package service

import (
	"context"
	"errors"
	"testing"

	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
)

type stubFollowRepo struct {
	repository.FollowRepository
	isFollowing bool
	followErr   error
	unfollowed  bool
}

func (r *stubFollowRepo) IsFollowing(uint, uint) (bool, error) { return r.isFollowing, nil }
func (r *stubFollowRepo) Follow(uint, uint) error              { return r.followErr }
func (r *stubFollowRepo) Unfollow(uint, uint) error            { r.unfollowed = true; return nil }

type stubFollowUserRepo struct {
	repository.UserRepository
}

func (r *stubFollowUserRepo) FindUserByID(id uint) (*models.User, error) {
	u := &models.User{Name: "Alice"}
	u.ID = id
	return u, nil
}

func TestFollowService_Follow(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		followerID  uint
		followingID uint
		role        string
		repo        *stubFollowRepo
		wantErr     error
	}{
		{
			name:        "partner role forbidden",
			followerID:  1,
			followingID: 2,
			role:        constant.RolePartner,
			repo:        &stubFollowRepo{},
			wantErr:     ErrForbidden,
		},
		{
			name:        "self follow rejected",
			followerID:  1,
			followingID: 1,
			role:        constant.RoleStudent,
			repo:        &stubFollowRepo{},
			wantErr:     ErrBadRequest,
		},
		{
			name:        "already following returns conflict",
			followerID:  1,
			followingID: 2,
			role:        constant.RoleAlumni,
			repo:        &stubFollowRepo{isFollowing: true},
			wantErr:     ErrConflict,
		},
		{
			name:        "concurrent insert race maps to conflict",
			followerID:  1,
			followingID: 2,
			role:        constant.RoleStudent,
			repo:        &stubFollowRepo{followErr: repository.ErrAlreadyFollowing},
			wantErr:     ErrConflict,
		},
		{
			name:        "valid follow succeeds",
			followerID:  1,
			followingID: 2,
			role:        constant.RoleStudent,
			repo:        &stubFollowRepo{},
			wantErr:     nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			nRepo := &memNotificationRepo{}
			notifSvc := NewNotificationServiceWithBounds(nRepo, nil, 1, 8)
			t.Cleanup(func() { _ = notifSvc.Shutdown(context.Background()) })
			svc := NewFollowService(tt.repo, &stubFollowUserRepo{}, notifSvc)

			err := svc.Follow(tt.followerID, tt.followingID, tt.role)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else if !errors.Is(err, tt.wantErr) {
				t.Fatalf("got err=%v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestFollowService_Unfollow(t *testing.T) {
	t.Parallel()

	t.Run("self unfollow rejected", func(t *testing.T) {
		t.Parallel()
		svc := NewFollowService(&stubFollowRepo{isFollowing: true}, nil, nil)
		if err := svc.Unfollow(1, 1); err == nil {
			t.Fatal("expected error for self unfollow")
		}
	})

	t.Run("not following rejected", func(t *testing.T) {
		t.Parallel()
		svc := NewFollowService(&stubFollowRepo{isFollowing: false}, nil, nil)
		if err := svc.Unfollow(1, 2); err == nil {
			t.Fatal("expected error when not following")
		}
	})

	t.Run("valid unfollow succeeds", func(t *testing.T) {
		t.Parallel()
		repo := &stubFollowRepo{isFollowing: true}
		svc := NewFollowService(repo, nil, nil)
		if err := svc.Unfollow(1, 2); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !repo.unfollowed {
			t.Fatal("expected repo.Unfollow to be called")
		}
	})
}
