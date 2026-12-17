package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/metrics"
	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
)

const (
	// NotificationWorkerCount caps concurrent notification delivery workers (C-5).
	NotificationWorkerCount = 64
	// NotificationQueueSize bounds buffered realtime delivery jobs before shedding WS pushes.
	NotificationQueueSize = 2048
	// notificationEnqueueTimeout gives brief headroom under burst before falling back to REST-only.
	notificationEnqueueTimeout = 25 * time.Millisecond
)

// Deliverer is satisfied by *ws.Hub — avoids import cycle between service and ws packages.
type Deliverer interface {
	SendToUser(userID uint, payload []byte) bool
}

// NotificationThrottler provides atomic check-and-set deduplication for
// NotifyThrottled so concurrent calls within the throttle window insert once (M-4).
type NotificationThrottler interface {
	Allow(ctx context.Context, key string, ttl time.Duration) (bool, error)
}

type redisNotificationThrottler struct {
	client *redis.Client
}

// NewRedisNotificationThrottler enforces atomic cross-replica throttling via Redis SETNX + TTL.
func NewRedisNotificationThrottler(client *redis.Client) NotificationThrottler {
	if client == nil {
		return NewInMemoryNotificationThrottler()
	}
	return &redisNotificationThrottler{client: client}
}

func (t *redisNotificationThrottler) Allow(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		return true, nil
	}
	return t.client.SetNX(ctx, "uconnect:notif:throttle:"+key, "1", ttl).Result()
}

type inMemoryNotificationThrottler struct {
	mu      sync.Mutex
	entries map[string]time.Time
}

// NewInMemoryNotificationThrottler provides atomic in-process throttling (used when Redis is nil/in unit tests).
func NewInMemoryNotificationThrottler() NotificationThrottler {
	return &inMemoryNotificationThrottler{entries: make(map[string]time.Time)}
}

func (t *inMemoryNotificationThrottler) Allow(_ context.Context, key string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		return true, nil
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if exp, ok := t.entries[key]; ok && now.Before(exp) {
		return false, nil
	}
	if len(t.entries) > 10000 {
		for k, exp := range t.entries {
			if !now.Before(exp) {
				delete(t.entries, k)
			}
		}
	}
	t.entries[key] = now.Add(ttl)
	return true, nil
}

type NotificationService interface {
	Notify(userID uint, notifType, title, body, refType string, refID uint) error
	NotifyBulk(userIDs []uint, notifType, title, body, refType string, refID uint, redirectURL string) error
	NotifyThrottled(userID uint, notifType, title, body, refType string, refID uint, throttle time.Duration) error
	SetThrottler(throttler NotificationThrottler)
	PublishPersisted(n *models.Notification)
	GetMyNotifications(userID uint, page, limit int) ([]models.Notification, int64, error)
	MarkAsRead(notificationID, userID uint) error
	MarkAllAsRead(userID uint) error
	CountUnread(userID uint) (int64, error)
	Shutdown(ctx context.Context) error
}

type notificationJob struct {
	notif          *models.Notification
	resolveURL     bool
	userID         uint
	refType        string
	refID          uint
}

type notificationService struct {
	repo        repository.NotificationRepository
	deliverer   Deliverer
	throttlerMu sync.RWMutex
	throttler   NotificationThrottler
	jobs        chan notificationJob
	quit        chan struct{}
	closeMu     sync.RWMutex
	closed      bool
	closeOnce   sync.Once
	wg          sync.WaitGroup
}

func NewNotificationService(repo repository.NotificationRepository, deliverer Deliverer) NotificationService {
	return NewNotificationServiceWithBounds(repo, deliverer, NotificationWorkerCount, NotificationQueueSize)
}

// NewNotificationServiceWithBounds constructs a notification service with an
// explicit bounded worker pool and queue capacity (used directly in C-5 tests).
func NewNotificationServiceWithBounds(repo repository.NotificationRepository, deliverer Deliverer, workers, queueSize int) NotificationService {
	if workers <= 0 {
		workers = NotificationWorkerCount
	}
	if queueSize <= 0 {
		queueSize = NotificationQueueSize
	}
	s := &notificationService{
		repo:      repo,
		deliverer: deliverer,
		throttler: NewInMemoryNotificationThrottler(),
		jobs:      make(chan notificationJob, queueSize),
		quit:      make(chan struct{}),
	}
	metrics.RegisterGaugeFunc("notification_queue_depth", "Pending notification delivery jobs in the bounded worker queue.", func() int64 {
		return int64(len(s.jobs))
	})
	for i := 0; i < workers; i++ {
		s.wg.Add(1)
		go s.worker()
	}
	return s
}

func (s *notificationService) worker() {
	defer s.wg.Done()
	for job := range s.jobs {
		s.processJob(job)
	}
}

func (s *notificationService) processJob(job notificationJob) {
	n := job.notif
	if n == nil {
		return
	}
	if job.resolveURL && s.repo != nil {
		n.RedirectURL = s.repo.ResolveRedirectURL(job.userID, job.refType, job.refID)
		if err := s.repo.UpdateRedirectURL(n.ID, n.RedirectURL); err != nil {
			log.Printf("[NOTIF] redirect update failed id=%d: %v", n.ID, err)
		}
	}
	s.deliver(n)
}

func (s *notificationService) enqueue(job notificationJob) {
	s.closeMu.RLock()
	defer s.closeMu.RUnlock()
	if s.closed {
		metrics.NotificationDropped.IncReason("shutdown")
		return
	}
	// Fast path
	select {
	case <-s.quit:
		metrics.NotificationDropped.IncReason("shutdown")
		return
	case s.jobs <- job:
		metrics.NotificationQueued.Inc()
		return
	default:
	}

	timer := time.NewTimer(notificationEnqueueTimeout)
	defer timer.Stop()
	select {
	case <-s.quit:
		metrics.NotificationDropped.IncReason("shutdown")
	case s.jobs <- job:
		metrics.NotificationQueued.Inc()
	case <-timer.C:
		// Row is already persisted in Postgres (delivered_at IS NULL); offline/REST polling recovers it.
		metrics.NotificationDropped.IncReason("queue_full")
	}
}

// Shutdown stops accepting new realtime delivery jobs and drains queued ones
// until completion or ctx cancellation.
func (s *notificationService) Shutdown(ctx context.Context) error {
	s.closeOnce.Do(func() {
		// Unblock any enqueue waiting on s.quit before taking closeMu.Lock.
		close(s.quit)
		s.closeMu.Lock()
		s.closed = true
		close(s.jobs)
		s.closeMu.Unlock()
	})
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Notify persists a notification synchronously and hands redirect resolution +
// realtime WebSocket push to the bounded worker pool (C-5).
func (s *notificationService) Notify(userID uint, notifType, title, body, refType string, refID uint) error {
	n := &models.Notification{
		UserID:           userID,
		NotificationType: notifType,
		Title:            title,
		Body:             body,
		ReferenceType:    refType,
		ReferenceID:      refID,
	}
	if err := s.repo.Create(n); err != nil {
		return err
	}
	s.enqueue(notificationJob{
		notif:      n,
		resolveURL: true,
		userID:     userID,
		refType:    refType,
		refID:      refID,
	})
	return nil
}

// NotifyBulk batch-inserts notifications in chunks of 500 with RedirectURL
// pre-populated, then pushes each committed row via the bounded worker pool.
func (s *notificationService) NotifyBulk(userIDs []uint, notifType, title, body, refType string, refID uint, redirectURL string) error {
	const chunkSize = 500
	for start := 0; start < len(userIDs); start += chunkSize {
		end := start + chunkSize
		if end > len(userIDs) {
			end = len(userIDs)
		}
		batch := make([]*models.Notification, 0, end-start)
		for _, uid := range userIDs[start:end] {
			batch = append(batch, &models.Notification{
				UserID:           uid,
				NotificationType: notifType,
				Title:            title,
				Body:             body,
				ReferenceType:    refType,
				ReferenceID:      refID,
				RedirectURL:      redirectURL,
			})
		}
		if err := s.repo.CreateBatch(batch); err != nil {
			return err
		}
		for _, n := range batch {
			s.PublishPersisted(n)
		}
	}
	return nil
}

func (s *notificationService) SetThrottler(throttler NotificationThrottler) {
	if throttler == nil {
		return
	}
	s.throttlerMu.Lock()
	s.throttler = throttler
	s.throttlerMu.Unlock()
}

func (s *notificationService) NotifyThrottled(userID uint, notifType, title, body, refType string, refID uint, throttle time.Duration) error {
	s.throttlerMu.RLock()
	throttler := s.throttler
	s.throttlerMu.RUnlock()

	if throttler != nil && throttle > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		key := fmt.Sprintf("%d:%s:%s:%d", userID, notifType, refType, refID)
		allowed, err := throttler.Allow(ctx, key, throttle)
		cancel()
		if err == nil {
			if !allowed {
				return nil
			}
			return s.Notify(userID, notifType, title, body, refType, refID)
		}
		log.Printf("[NOTIF] throttle check failed (falling back to DB): %v", err)
	}

	exists, err := s.repo.ExistsRecent(userID, notifType, refType, refID, throttle)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return s.Notify(userID, notifType, title, body, refType, refID)
}

func (s *notificationService) GetMyNotifications(userID uint, page, limit int) ([]models.Notification, int64, error) {
	if page <= 0 {
		page = constant.DefaultPage
	}
	if limit <= 0 || limit > constant.MaxLimit {
		limit = constant.DefaultLimit
	}
	return s.repo.GetByUserID(userID, page, limit)
}

func (s *notificationService) MarkAsRead(notificationID, userID uint) error {
	return s.repo.MarkAsRead(notificationID, userID)
}

func (s *notificationService) MarkAllAsRead(userID uint) error {
	return s.repo.MarkAllAsRead(userID)
}

func (s *notificationService) CountUnread(userID uint) (int64, error) {
	return s.repo.CountUnread(userID)
}

// PublishPersisted delivers an already committed notification via the bounded
// worker pool without inserting another row.
func (s *notificationService) PublishPersisted(n *models.Notification) {
	if n == nil || s.deliverer == nil {
		return
	}
	copyNotif := *n
	s.enqueue(notificationJob{
		notif:      &copyNotif,
		resolveURL: false,
	})
}

func (s *notificationService) deliver(n *models.Notification) {
	if s.deliverer == nil {
		return
	}
	type outgoing struct {
		Type string               `json:"type"`
		Data *models.Notification `json:"data"`
	}
	payload, err := json.Marshal(outgoing{Type: "notification", Data: n})
	if err != nil {
		return
	}
	if s.deliverer.SendToUser(n.UserID, payload) && s.repo != nil && n.ID != 0 {
		_ = s.repo.MarkDelivered(n.ID, time.Now().UTC())
	}
}
