package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
)

func TestSecurityHeadersRequestIDAndJSONLogging(t *testing.T) {
	t.Setenv("APP_ENV", "production")

	var logBuf bytes.Buffer
	jsonLogger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	app := fiber.New(fiber.Config{BodyLimit: 10 << 20})
	app.Use(RequestID())
	app.Use(SecurityHeaders())
	app.Use(RequestLogger(jsonLogger))
	app.Use(cors.New(cors.Config{
		AllowOrigins:     "*",
		AllowCredentials: false,
	}))
	app.Get("/ping", func(c *fiber.Ctx) error { return c.SendString("pong") })
	app.Post("/upload", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	// 1. Helmet headers + X-Request-ID + no credentials with wildcard CORS + JSON log
	req := httptest.NewRequest("GET", "/ping", nil)
	req.Header.Set("Origin", "https://evil.com")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	if res.Header.Get(fiber.HeaderXRequestID) == "" {
		t.Fatal("expected X-Request-ID response header")
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options=%q want nosniff", res.Header.Get("X-Content-Type-Options"))
	}
	if res.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("X-Frame-Options=%q want DENY", res.Header.Get("X-Frame-Options"))
	}
	if res.Header.Get("Strict-Transport-Security") == "" {
		t.Fatal("expected HSTS header in production")
	}
	if res.Header.Get("Access-Control-Allow-Credentials") == "true" {
		t.Fatal("wildcard CORS must never return Access-Control-Allow-Credentials: true")
	}

	var logEntry map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(logBuf.Bytes()), &logEntry); err != nil {
		t.Fatalf("expected valid JSON log line, got %q: %v", logBuf.String(), err)
	}
	if logEntry["request_id"] == "" || logEntry["request_id"] == nil {
		t.Fatalf("expected request_id in structured log: %v", logEntry)
	}

	// 2. >10MB upload rejected by BodyLimit (413 over HTTP / ErrBodyTooLarge in app.Test)
	oversized := strings.NewReader(strings.Repeat("a", (10<<20)+64))
	res2, err := app.Test(httptest.NewRequest("POST", "/upload", oversized))
	if err != nil {
		if !strings.Contains(err.Error(), "body size exceeds") {
			t.Fatalf("unexpected error for oversized upload: %v", err)
		}
	} else {
		res2.Body.Close()
		if res2.StatusCode != fiber.StatusRequestEntityTooLarge {
			t.Fatalf("oversized status=%d want 413", res2.StatusCode)
		}
	}
}

func TestFixedWindowRateLimiterReturns429(t *testing.T) {
	app := fiber.New()
	app.Post("/api/auth/login", NewFixedWindowRateLimiter(3, 60_000_000_000), func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	for i := 1; i <= 4; i++ {
		res, err := app.Test(httptest.NewRequest("POST", "/api/auth/login", nil))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		want := fiber.StatusOK
		if i == 4 {
			want = fiber.StatusTooManyRequests
		}
		if res.StatusCode != want {
			t.Fatalf("req %d: status=%d want %d", i, res.StatusCode, want)
		}
	}
}
