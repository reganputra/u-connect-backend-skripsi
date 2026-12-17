package middleware

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/helmet"
	"github.com/gofiber/fiber/v2/middleware/requestid"
)

// InitStructuredLogger configures slog to emit JSON in production and readable
// text in development (L-1).
func InitStructuredLogger() *slog.Logger {
	var handler slog.Handler
	if isProduction() {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	} else {
		handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	}
	l := slog.New(handler)
	slog.SetDefault(l)
	return l
}

// RequestID echoes X-Request-ID on every response and stores it in c.Locals("requestid") (L-1).
func RequestID() fiber.Handler {
	return requestid.New(requestid.Config{
		Header:     fiber.HeaderXRequestID,
		ContextKey: "requestid",
	})
}

// RequestLogger logs every HTTP request via slog with request_id correlation (L-1).
func RequestLogger(logger *slog.Logger) fiber.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return func(c *fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		reqID, _ := c.Locals("requestid").(string)
		logger.Info("http_request",
			"request_id", reqID,
			"method", c.Method(),
			"path", c.Path(),
			"status", c.Response().StatusCode(),
			"latency_ms", time.Since(start).Milliseconds(),
			"ip", c.IP(),
		)
		return err
	}
}

// SecurityHeaders applies Helmet headers (X-Frame-Options, X-Content-Type-Options,
// Referrer-Policy, and HSTS in production) (L-2).
func SecurityHeaders() fiber.Handler {
	prod := isProduction()
	cfg := helmet.Config{
		XSSProtection:      "1; mode=block",
		ContentTypeNosniff: "nosniff",
		XFrameOptions:      "DENY",
		ReferrerPolicy:     "strict-origin-when-cross-origin",
	}
	if prod {
		cfg.HSTSMaxAge = 31536000
		cfg.HSTSPreloadEnabled = true
	}
	h := helmet.New(cfg)
	return func(c *fiber.Ctx) error {
		if prod {
			c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains; preload")
		}
		return h(c)
	}
}

// AuthRateLimiter caps /api/auth/* requests to 60/min per IP (L-1).
func AuthRateLimiter() fiber.Handler {
	return NewFixedWindowRateLimiter(60, 1*time.Minute)
}

// NewFixedWindowRateLimiter enforces at most maxReq requests per window per client IP.
func NewFixedWindowRateLimiter(maxReq int, window time.Duration) fiber.Handler {
	type bucket struct {
		count   int
		resetAt time.Time
	}
	var mu sync.Mutex
	buckets := make(map[string]*bucket)
	var lastSweep time.Time

	return func(c *fiber.Ctx) error {
		ip := c.IP()
		now := time.Now()

		mu.Lock()
		if len(buckets) > 10000 && now.Sub(lastSweep) >= window {
			for k, b := range buckets {
				if now.After(b.resetAt) {
					delete(buckets, k)
				}
			}
			if len(buckets) > 10000 {
				buckets = make(map[string]*bucket)
			}
			lastSweep = now
		}
		b, ok := buckets[ip]
		if !ok || now.After(b.resetAt) {
			b = &bucket{count: 0, resetAt: now.Add(window)}
			buckets[ip] = b
		}
		b.count++
		count := b.count
		resetAt := b.resetAt
		mu.Unlock()

		remaining := maxReq - count
		if remaining < 0 {
			remaining = 0
		}
		c.Set("X-RateLimit-Limit", strconv.Itoa(maxReq))
		c.Set("X-RateLimit-Remaining", strconv.Itoa(remaining))

		if count > maxReq {
			retryAfter := int(time.Until(resetAt).Seconds()) + 1
			if retryAfter < 1 {
				retryAfter = 1
			}
			c.Set("Retry-After", strconv.Itoa(retryAfter))
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"success": false,
				"code":    "TOO_MANY_REQUESTS",
				"error":   "terlalu banyak permintaan, coba lagi nanti",
			})
		}
		return c.Next()
	}
}

func isProduction() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "production")
}
