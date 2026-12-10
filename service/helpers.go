package service

import (
	"github.com/golang-jwt/jwt/v5"
	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
)

// ApplyUserPicture promotes profile.ProfilePicture to user.PictureURL and nils
// out the Profile field to prevent leaking raw profile data in API responses.
//
// All service files in this package use this single canonical implementation
// instead of their own private copies (feed, group, event, message services).
func ApplyUserPicture(user *models.User) {
	if user == nil {
		return
	}
	if user.Profile != nil {
		if user.Profile.ProfilePicture != "" {
			picture := user.Profile.ProfilePicture
			user.PictureURL = &picture
		} else {
			user.PictureURL = nil
		}
		user.Profile = nil
	}
}

// TruncateText shortens s to at most max runes, appending an ellipsis when
// truncated. It is the single canonical implementation previously duplicated
// as truncate (notification_service) and truncateNotifyText (admin_service).
func TruncateText(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 3 {
		return string(runes[:max])
	}
	return string(runes[:max-3]) + "..."
}

// IsOwnerOrAdmin reports whether userID is the content owner (ownerID) or has RoleAdmin.
func IsOwnerOrAdmin(userRepo repository.UserRepository, userID, ownerID uint) bool {
	return IsOwnerOrAdminClaims(nil, userRepo, userID, ownerID)
}

// IsOwnerOrAdminClaims checks whether userID equals ownerID or carries role=="admin"
// in JWT claims, falling back to userRepo.FindUserByID only when the role claim is absent (M-1).
func IsOwnerOrAdminClaims(claims jwt.MapClaims, userRepo repository.UserRepository, userID, ownerID uint) bool {
	if userID == ownerID {
		return true
	}
	if claims != nil {
		if role, ok := claims["role"].(string); ok && role != "" {
			return role == constant.RoleAdmin
		}
	}
	if userRepo != nil {
		user, err := userRepo.FindUserByID(userID)
		if err == nil && user != nil && user.Role == constant.RoleAdmin {
			return true
		}
	}
	return false
}

// replacedAssetURLs returns URLs from oldURLs that are no longer referenced in newURLs.
func replacedAssetURLs(oldURLs, newURLs []string) []string {
	if len(oldURLs) == 0 {
		return nil
	}
	keep := make(map[string]struct{}, len(newURLs))
	for _, u := range newURLs {
		if u != "" {
			keep[u] = struct{}{}
		}
	}
	var removed []string
	for _, u := range oldURLs {
		if u == "" {
			continue
		}
		if _, stillUsed := keep[u]; !stillUsed {
			removed = append(removed, u)
		}
	}
	return removed
}
