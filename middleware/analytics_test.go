package middleware

import (
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

type stubPageViewTracker struct {
	calls      atomic.Int32
	lastType   string
	lastID     uint
	lastUserID *uint
	done       chan struct{}
}

func (s *stubPageViewTracker) RecordPageView(targetType string, targetID uint, userID *uint, cooldown time.Duration) error {
	s.lastType = targetType
	s.lastID = targetID
	s.lastUserID = userID
	s.calls.Add(1)
	select {
	case s.done <- struct{}{}:
	default:
	}
	return nil
}

func TestTrackViewUsesRepositoryAbstractionWithoutDB(t *testing.T) {
	tracker := &stubPageViewTracker{done: make(chan struct{}, 1)}
	app := fiber.New()
	app.Get("/feed/:id", func(c *fiber.Ctx) error {
		c.Locals("user", &jwt.Token{Claims: jwt.MapClaims{"user_id": float64(77)}})
		return c.Next()
	}, TrackView("post", tracker), func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	res, err := app.Test(httptest.NewRequest("GET", "/feed/15", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	select {
	case <-tracker.done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for async RecordPageView")
	}

	if tracker.calls.Load() != 1 || tracker.lastType != "post" || tracker.lastID != 15 || tracker.lastUserID == nil || *tracker.lastUserID != 77 {
		t.Fatalf("unexpected tracker state: calls=%d type=%q id=%d user=%v",
			tracker.calls.Load(), tracker.lastType, tracker.lastID, tracker.lastUserID)
	}
}
