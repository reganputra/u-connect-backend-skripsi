package middleware

import (
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

// ViewCooldownDuration is the minimum interval before the same authenticated
// user can generate another PageView event for the same content item.
const ViewCooldownDuration = 1 * time.Hour

// PageViewTracker abstracts PageView persistence so middleware does not query
// the database directly (M-1). Implemented by repository.AnalyticsRepository.
type PageViewTracker interface {
	RecordPageView(targetType string, targetID uint, userID *uint, cooldown time.Duration) error
}

// viewTrackSem bounds concurrent background view-tracking goroutines (C-5).
var viewTrackSem = make(chan struct{}, 64)

// TrackView records a PageView asynchronously after a successful GET 200 response.
func TrackView(targetType string, tracker PageViewTracker) fiber.Handler {
	return func(c *fiber.Ctx) error {
		err := c.Next()

		if tracker == nil || c.Method() != fiber.MethodGet || c.Response().StatusCode() != fiber.StatusOK {
			return err
		}

		idStr := c.Params("id")
		id, parseErr := strconv.ParseUint(idStr, 10, 64)
		if parseErr != nil || id == 0 {
			return err
		}

		userID := extractViewUserID(c)

		select {
		case viewTrackSem <- struct{}{}:
			go func(uid *uint, tid uint) {
				defer func() { <-viewTrackSem }()
				_ = tracker.RecordPageView(targetType, tid, uid, ViewCooldownDuration)
			}(userID, uint(id))
		default:
			// Shed view-tracking side effect if 64 workers are saturated.
		}

		return err
	}
}

func extractViewUserID(c *fiber.Ctx) *uint {
	token, ok := c.Locals("user").(*jwt.Token)
	if !ok {
		return nil
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil
	}
	idFloat, ok := claims["user_id"].(float64)
	if !ok || idFloat <= 0 {
		return nil
	}
	id := uint(idFloat)
	return &id
}
