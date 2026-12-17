package middleware

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/reganputra/skripsi-backend/models"
)

// ViewCooldownDuration is the minimum interval before the same authenticated
// user can generate another PageView event for the same content item.
const ViewCooldownDuration = 1 * time.Hour

const (
	defaultPageViewFlushInterval = 5 * time.Second
	defaultPageViewBatchSize     = 100
	defaultPageViewQueueSize     = 4096
	maxCooldownCacheEntries      = 50000
)

// PageViewTracker abstracts PageView persistence so middleware does not query
// the database directly (M-1). Implemented by PageViewBatcher and AnalyticsRepository.
type PageViewTracker interface {
	RecordPageView(targetType string, targetID uint, userID *uint, cooldown time.Duration) error
}

// PageViewBatchWriter persists buffered PageView slices in bulk (M-4).
// Implemented by repository.AnalyticsRepository.
type PageViewBatchWriter interface {
	CreatePageViewsBatch(views []models.PageView) error
}

type viewCooldownKey struct {
	userID     uint
	targetType string
	targetID   uint
}

// PageViewBatcher buffers PageView writes in memory, deduplicates authenticated
// views within the cooldown window without per-request DB COUNTs, and flushes
// in batches every flushInterval (default 5s) or maxBatchSize (default 100) (M-4).
type PageViewBatcher struct {
	writer        PageViewBatchWriter
	flushInterval time.Duration
	maxBatchSize  int
	queue         chan models.PageView
	closeMu       sync.RWMutex
	closed        bool
	closeOnce     sync.Once
	wg            sync.WaitGroup

	cooldownMu sync.Mutex
	seenUntil  map[viewCooldownKey]time.Time
}

// NewPageViewBatcher creates and starts a background batching flusher.
func NewPageViewBatcher(writer PageViewBatchWriter, flushInterval time.Duration, maxBatchSize int) *PageViewBatcher {
	if flushInterval <= 0 {
		flushInterval = defaultPageViewFlushInterval
	}
	if maxBatchSize <= 0 {
		maxBatchSize = defaultPageViewBatchSize
	}
	b := &PageViewBatcher{
		writer:        writer,
		flushInterval: flushInterval,
		maxBatchSize:  maxBatchSize,
		queue:         make(chan models.PageView, defaultPageViewQueueSize),
		seenUntil:     make(map[viewCooldownKey]time.Time),
	}
	b.wg.Add(1)
	go b.loop()
	return b
}

// RecordPageView deduplicates authenticated views in-memory and enqueues the
// view into the batcher channel without blocking the HTTP request path.
func (b *PageViewBatcher) RecordPageView(targetType string, targetID uint, userID *uint, cooldown time.Duration) error {
	if b == nil || b.writer == nil {
		return nil
	}
	b.closeMu.RLock()
	if b.closed {
		b.closeMu.RUnlock()
		return nil
	}
	b.closeMu.RUnlock()

	now := time.Now().UTC()
	if userID != nil && cooldown > 0 {
		key := viewCooldownKey{userID: *userID, targetType: targetType, targetID: targetID}
		b.cooldownMu.Lock()
		if exp, ok := b.seenUntil[key]; ok && now.Before(exp) {
			b.cooldownMu.Unlock()
			return nil
		}
		if len(b.seenUntil) >= maxCooldownCacheEntries {
			for k, exp := range b.seenUntil {
				if !now.Before(exp) {
					delete(b.seenUntil, k)
				}
			}
			if len(b.seenUntil) >= maxCooldownCacheEntries {
				b.seenUntil = make(map[viewCooldownKey]time.Time)
			}
		}
		b.seenUntil[key] = now.Add(cooldown)
		b.cooldownMu.Unlock()
	}

	view := models.PageView{
		CreatedAt:  now,
		UserID:     userID,
		TargetType: targetType,
		TargetID:   targetID,
	}
	b.closeMu.RLock()
	if !b.closed {
		select {
		case b.queue <- view:
		default:
			// Drop excess analytics events under extreme saturation to protect request latency.
		}
	}
	b.closeMu.RUnlock()
	return nil
}

func (b *PageViewBatcher) loop() {
	defer b.wg.Done()
	ticker := time.NewTicker(b.flushInterval)
	defer ticker.Stop()

	batch := make([]models.PageView, 0, b.maxBatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		toWrite := make([]models.PageView, len(batch))
		copy(toWrite, batch)
		batch = batch[:0]
		_ = b.writer.CreatePageViewsBatch(toWrite)
	}

	for {
		select {
		case v, ok := <-b.queue:
			if !ok {
				flush()
				return
			}
			batch = append(batch, v)
			if len(batch) >= b.maxBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// Shutdown closes the batch queue and flushes any remaining buffered PageViews.
func (b *PageViewBatcher) Shutdown(ctx context.Context) error {
	if b == nil {
		return nil
	}
	b.closeOnce.Do(func() {
		b.closeMu.Lock()
		b.closed = true
		close(b.queue)
		b.closeMu.Unlock()
	})
	done := make(chan struct{})
	go func() {
		b.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// viewTrackSem bounds concurrent fallback goroutines when a non-batching tracker is used.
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

		// Fast non-blocking enqueue when backed by PageViewBatcher (no goroutine spawn).
		if batcher, ok := tracker.(*PageViewBatcher); ok {
			_ = batcher.RecordPageView(targetType, uint(id), userID, ViewCooldownDuration)
			return err
		}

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
