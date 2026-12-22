package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/reganputra/skripsi-backend/config"
	"github.com/reganputra/skripsi-backend/container"
	"github.com/reganputra/skripsi-backend/controllers"
	"github.com/reganputra/skripsi-backend/metrics"
	"github.com/reganputra/skripsi-backend/middleware"
	"github.com/reganputra/skripsi-backend/routes"
	"github.com/reganputra/skripsi-backend/scheduler"
	"github.com/reganputra/skripsi-backend/utils"
	"github.com/reganputra/skripsi-backend/ws"
)

func main() {

	log.SetOutput(os.Stdout)
	log.SetFlags(log.Ltime | log.Lmsgprefix) // match Fiber's time-only prefix style

	// Load environment variables from .env file
	utils.LoadEnvFile(".env")
	structuredLogger := middleware.InitStructuredLogger()

	// Validate required environment variables before starting (M-5 / L-5 fail-fast).
	if err := utils.ValidateRequiredEnv(); err != nil {
		log.Fatalf("❌ %v", err)
	}

	// Connect to the database
	config.ConnectDB()

	// Initialize Cloudflare R2 object storage
	config.ConnectR2()

	// ── C-1: Synchronous migration before serving traffic (no background goroutine).
	// Set SKIP_MIGRATIONS=true when migrations are run out-of-band via `go run ./cmd/migrate`.
	if os.Getenv("SKIP_MIGRATIONS") != "true" {
		if err := config.RunMigrations(config.DB); err != nil {
			log.Fatalf("❌ Migration failed: %v", err)
		}
	}

	db := config.DB

	// ── WebSocket Hub ──────────────
	redisCtx, redisCancel := context.WithTimeout(context.Background(), 5*time.Second)
	redisClient, err := config.OpenRedis(redisCtx, os.Getenv("REDIS_URL"))
	redisCancel()
	if err != nil {
		log.Fatalf("Redis startup failed: %v", err)
	}
	hubCtx, hubCancel := context.WithTimeout(context.Background(), 5*time.Second)
	hub, err := ws.NewRedisHub(hubCtx, redisClient)
	hubCancel()
	if err != nil {
		_ = redisClient.Close()
		log.Fatalf("WebSocket startup failed: %v", err)
	}
	tickets := ws.NewTicketStore(redisClient)
	metrics.RegisterGaugeFunc("ws_connected_clients", "Locally connected WebSocket clients on this replica.", func() int64 {
		return int64(hub.ClientCount())
	})
	metrics.RegisterGaugeFunc("go_goroutines", "Number of active goroutines.", func() int64 {
		return int64(runtime.NumGoroutine())
	})
	metrics.RegisterGaugeFunc("go_mem_alloc_bytes", "Current allocated heap bytes.", func() int64 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.Alloc)
	})
	if sqlDB, err := db.DB(); err == nil {
		metrics.RegisterGaugeFunc("db_pool_open_connections", "Open PostgreSQL connections in the pool.", func() int64 {
			return int64(sqlDB.Stats().OpenConnections)
		})
		metrics.RegisterGaugeFunc("db_pool_in_use", "PostgreSQL connections currently in use.", func() int64 {
			return int64(sqlDB.Stats().InUse)
		})
		metrics.RegisterGaugeFunc("db_pool_idle", "Idle PostgreSQL connections in the pool.", func() int64 {
			return int64(sqlDB.Stats().Idle)
		})
		metrics.RegisterGaugeFunc("db_pool_wait_total", "Total number of DB pool connection waits.", func() int64 {
			return sqlDB.Stats().WaitCount
		})
	}
	go hub.Run()

	// ── Build Dependencies via Container ──────────────────────────────────────
	c := container.BuildWithRedis(db, hub, redisClient)

	// ── Fiber app ─────────────────────────────────────────────────────────────
	app := fiber.New(fiber.Config{
		AppName:      "Alumni Community Platform API v1.0",
		BodyLimit:    10 << 20, // 10 MB (L-1)
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
		ErrorHandler: controllers.CentralErrorHandler,
	})

	// Panic recovery — catches any handler panic, logs it with stack
	// trace, and returns 500 without crashing the server.
	app.Use(recover.New(recover.Config{
		EnableStackTrace: true,
		StackTraceHandler: func(c *fiber.Ctx, e interface{}) {
			log.Printf("[PANIC] recovered: %v | %s %s\n%s", e, c.Method(), c.Path(), string(debug.Stack()))
		},
	}))

	app.Use(middleware.RequestID())
	app.Use(middleware.SecurityHeaders())
	app.Use(middleware.RequestLogger(structuredLogger))

	// ── CORS ──────────────────────────────────────────────────────────────────
	allowedOrigins := os.Getenv("CORS_ALLOWED_ORIGINS")
	if allowedOrigins == "" { // prod
		allowedOrigins = "http://localhost:5173" // dev
	}
	app.Use(cors.New(cors.Config{
		Next:             func(c *fiber.Ctx) bool { return c.Path() == "/api/ws" },
		AllowOrigins:     allowedOrigins,
		AllowMethods:     "GET,POST,PUT,PATCH,DELETE,OPTIONS",
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization, Sec-WebSocket-Key, Sec-WebSocket-Version, Sec-WebSocket-Extensions, Connection, Upgrade, ngrok-skip-browser-warning",
		ExposeHeaders:    "Content-Length",
		AllowCredentials: allowedOrigins != "*", // credentials not allowed with wildcard
	}))

	// ── Health probes (C-1) ───────────────────────────────────────────────────
	app.Get("/health", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"status":  "ok",
			"message": "Server is running",
		})
	})
	app.Get("/ready", func(c *fiber.Ctx) error {
		sqlDB, err := config.DB.DB()
		if err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status": "not_ready",
				"error":  "db handle unavailable",
			})
		}
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()
		if err := sqlDB.PingContext(ctx); err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status": "not_ready",
				"error":  "db ping failed",
			})
		}
		if err := redisClient.Ping(ctx).Err(); err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status": "not_ready",
				"error":  "redis ping failed",
			})
		}
		schemaVersion, err := config.CurrentSchemaVersion(ctx, config.DB)
		if err != nil || schemaVersion < config.LatestSchemaVersion() {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status": "not_ready",
				"error":  "schema not ready",
			})
		}
		return c.JSON(fiber.Map{
			"status":         "ready",
			"message":        "Server is ready",
			"schema_version": schemaVersion,
		})
	})

	// ── Operational metrics (C-5) ─────────────────────────────────────────────
	app.Get("/metrics", func(c *fiber.Ctx) error {
		if expected := strings.TrimSpace(os.Getenv("METRICS_TOKEN")); expected != "" {
			parts := strings.Fields(c.Get("Authorization"))
			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") ||
				subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expected)) != 1 {
				return c.SendStatus(fiber.StatusUnauthorized)
			}
		}
		var buf bytes.Buffer
		if err := metrics.WritePrometheus(&buf); err != nil {
			return c.SendStatus(fiber.StatusInternalServerError)
		}
		c.Set(fiber.HeaderContentType, "text/plain; version=0.0.4; charset=utf-8")
		return c.Send(buf.Bytes())
	})

	app.Use(func(ctx *fiber.Ctx) error { ctx.Locals("auth_user_repository", c.UserRepo); return ctx.Next() })

	// ── Routes ────────────────────────────────────────────────────────────────
	routes.RegisterAuthRoutes(app, c.AuthCtrl)
	routes.RegisterProfileRoutes(app, c.ProfileCtrl)
	routes.SetupDirectoryRoutes(app, c.DirectoryCtrl)
	routes.RegisterCompanyRoutes(app, c.CompanyCtrl)
	routes.RegisterPortfolioRoutes(app, c.PortfolioCtrl)
	routes.RegisterFeedRoutes(app, c.FeedCtrl, c.PageViewBatcher)
	routes.RegisterGroupRoutes(app, c.GroupCtrl, c.PageViewBatcher)
	routes.RegisterEventRoutes(app, c.EventCtrl, c.PageViewBatcher)
	routes.RegisterJobRoutes(app, c.JobCtrl, c.PageViewBatcher)
	routes.RegisterReportRoutes(app, c.ReportCtrl)
	routes.RegisterAdminRoutes(app, c.AdminCtrl, c.AuthCtrl, c.EvalCtrl)
	routes.RegisterMentorRoutes(app, c.MentorCtrl)
	routes.SetupFollowRoutes(app, c.FollowCtrl)
	routes.SetupMessageRoutes(app, c.MessageCtrl, hub, c.MessageSvc, c.UserRepo, c.NotifSvc, tickets)
	routes.SetupNotificationRoutes(app, c.NotifCtrl)
	routes.RegisterActivityRoutes(app, c.ActivityCtrl)
	routes.RegisterAnalyticsRoutes(app, c.AnalyticsCtrl)
	routes.RegisterAnnouncementRoutes(app, c.AnnouncementCtrl)

	// ── Background Schedulers (with context for graceful shutdown) ──────────────
	schedulerCtx, cancelSchedulers := context.WithCancel(context.Background())
	var schedulerWg sync.WaitGroup
	schedulerWg.Go(func() { scheduler.StartEventReminderScheduler(schedulerCtx, db, c.NotifSvc) })
	schedulerWg.Go(func() { scheduler.StartEventStatusScheduler(schedulerCtx, db) })
	// go scheduler.StartAnalyticsSnapshotScheduler(schedulerCtx, c.AnalyticsCtrl.Svc())
	// Backfill: compute snapshots for last 90 days on first boot
	// go func() {
	// 	if err := c.AnalyticsCtrl.Svc().BackfillSnapshots(90); err != nil {
	// 		log.Printf("[analytics] backfill error: %v", err)
	// 	}
	// }()

	// ── Start server ──────────────────────────────────────────────────────────
	// Prefer the `PORT` env var (platforms like Vercel provide this),
	// fall back to `APP_PORT`, then to `8080` for local dev.
	port := os.Getenv("PORT")
	if port == "" {
		port = os.Getenv("APP_PORT")
	}
	if port == "" {
		port = "8080"
	}

	// ── Graceful Shutdown ─────────────────────────────────────────────────────
	shutdownChan := make(chan os.Signal, 1)
	signal.Notify(shutdownChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-shutdownChan
		log.Println("⏳ Shutting down gracefully...")

		// 1. Stop accepting new HTTP requests (30 second drain window)
		if err := app.ShutdownWithTimeout(30 * time.Second); err != nil {
			log.Printf("⚠️  App shutdown error: %v", err)
		}

		// 2. Cancel context → stop and wait for in-flight schedulers
		cancelSchedulers()
		drainCtx, drainCancel := context.WithTimeout(context.Background(), 5*time.Second)
		schedDone := make(chan struct{})
		go func() {
			schedulerWg.Wait()
			close(schedDone)
		}()
		select {
		case <-schedDone:
		case <-drainCtx.Done():
		}

		// 3. Flush buffered PageViews, wait for in-flight broadcasts, drain bounded notification pool, and stop cache invalidation listener
		_ = c.PageViewBatcher.Shutdown(drainCtx)
		_ = c.AnnouncementSvc.Shutdown(drainCtx)
		_ = c.NotifSvc.Shutdown(drainCtx)
		drainCancel()
		c.RecommendSvc.Close()

		// 4. Close WebSocket hub (signals all clients to disconnect)
		hub.Close()
		_ = redisClient.Close()

		// 4. Close database connection pool
		if sqlDB, err := config.DB.DB(); err == nil {
			_ = sqlDB.Close()
		}

		log.Println("✅ Server stopped cleanly")
	}()

	log.Printf("🚀 Server starting on port %s", port)
	if err := app.Listen(":" + port); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Fatalf("❌ Failed to start server: %v", err)
	}
}
