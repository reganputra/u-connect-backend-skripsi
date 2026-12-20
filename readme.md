# Alumni Community Platform – Backend API

RESTful + WebSocket API for an alumni networking platform built with **Go 1.25**, **Fiber v2**, **GORM**, **PostgreSQL 17**, and **Redis 7**.

📖 **Developer & Integration Documentation:**
- **[Full API Reference](docs/API.md)**
- **[Week 2 Auth & Redis Scaling Guide](docs/WEEK2_AUTH_SCALING.md)**
- **[Event Scheduler Safety Notes](scheduler/Event%20scheduler%20safety.md)**
- **[Frontend Repo](https://github.com/reganputra/frontend-skripsi.git)**

For frontend, read the integration guardrails in:
- **[Frontend Integration Contract](docs/API.md#frontend-integration-contract)**.
- **[Frontend Repository](https://github.com/reganputra/frontend-skripsi.git)**.

---

## Tech Stack

| Layer         | Technology                                                                       |
| ------------- | -------------------------------------------------------------------------------- |
| Framework     | [Fiber v2](https://gofiber.io/) (Helmet, Request-ID, BodyLimit 10 MB, Rate Limit)|
| ORM           | [GORM](https://gorm.io/)                                                         |
| Database      | PostgreSQL 17 (versioned `schema_migrations`, `SKIP LOCKED` scheduler)           |
| Cache / PubSub| Redis 7 (cross-replica WS delivery, WS tickets, cache invalidation, throttling)  |
| Auth          | JWT (`golang-jwt/jwt/v5`) — 15m access + rotating HttpOnly `SameSite=Strict` refresh cookie + DB `token_version` revocation |
| Storage       | [Cloudflare R2](https://developers.cloudflare.com/r2/) (S3-compatible, pre-upload MIME/size validation + rollback)|
| Observability | `log/slog` (JSON in production) + Prometheus `GET /metrics`                      |
| Language      | Go 1.25                                                                          |

---

## Project Structure

```
backend-skripsi/
├── cmd/migrate/      # Standalone migration CLI (`go run ./cmd/migrate`)
├── config/           # DB, Redis, Cloudflare R2, and versioned migration runner
├── constant/         # Shared constants (roles, statuses, pagination, JWT TTLs)
├── container/        # Dependency injection wiring
├── controllers/      # HTTP handlers & central sentinel error mapping
├── dto/              # Shared request/response DTOs & pagination metadata
├── metrics/          # Prometheus text exposition counters & gauges
├── middleware/       # JWT auth, role guard, security headers, rate limit, batched PageViews
├── models/           # GORM models
├── repository/       # Database queries & atomic transactions
├── routes/           # Route registration
├── scheduler/        # Multi-replica-safe event reminder & status schedulers
├── service/          # Business logic, TF-IDF recommendation cache, bounded notification pool
├── utils/            # Env loader (godotenv), JWT, R2 upload validation/cleanup, NLP/TF-IDF
├── ws/               # Redis Pub/Sub WebSocket hub, handler, and single-use ticket store
├── test/             # Live-server E2E integration tests (requires localhost:8080)
├── docs/             # API & deployment documentation (`API.md`, `WEEK2_AUTH_SCALING.md`)
├── .env.example
├── Dockerfile        # Multi-stage alpine:3.20 non-root image (`server` + `migrate`)
├── docker-compose.yaml
└── main.go
```

---

## Getting Started

### Prerequisites

- Go 1.25+
- Docker Desktop

### 1. Clone & configure

```bash
git clone <repo-url>
cd backend-skripsi
```

Copy `.env.example` to `.env` and adjust values for local dev:

```env
APP_ENV=development
APP_PORT=8080

# Local Docker (docker-compose.yaml)
DB_HOST=localhost
DB_PORT=5432
DB_USER=postgres
DB_PASSWORD=rootpassword
DB_NAME=alumni_community_db
DB_SSLMODE=disable
REDIS_URL=redis://localhost:6379/0

JWT_SECRET=your_secret_key
R2_ACCOUNT_ID=your_cloudflare_account_id
R2_ACCESS_KEY_ID=your_r2_access_key_id
R2_SECRET_ACCESS_KEY=your_r2_secret_access_key
R2_BUCKET_NAME=alumni-platform
R2_PUBLIC_URL=https://pub-xxxx.r2.dev

# CORS — comma-separated origins (use explicit origins when credentials/cookies are enabled)
CORS_ALLOWED_ORIGINS=http://localhost:5173

# Optional: protect GET /metrics with a bearer token
# METRICS_TOKEN=your_metrics_token

# Admin seeder — runs once on startup if no admin exists
ADMIN_EMAIL=admin@yourapp.com
ADMIN_PASSWORD=yoursecurepassword
ADMIN_NAME=Administrator
```

> In `APP_ENV=production`, `DATABASE_URL`, `REDIS_URL`, and `JWT_SECRET` are mandatory (startup fails fast if missing). Set `PGBOUNCER=true` when connecting through a transaction pooler such as Supabase PgBouncer.

### 2. Start PostgreSQL & Redis

```bash
docker compose up -d --wait
```

### 3. Run the server

```bash
go run .
```

Server starts at `http://localhost:8080`. Migrations run synchronously before accepting traffic (`pg_advisory_xact_lock` + `schema_migrations`).

To run migrations out-of-band before starting multiple replicas:

```bash
go run ./cmd/migrate
SKIP_MIGRATIONS=true go run .
```

> On first boot, if `ADMIN_EMAIL` / `ADMIN_PASSWORD` are set and no admin account exists, one is created automatically.

---

## Roles

| Role      | Description             |
| --------- | ----------------------- |
| `alumni`  | Graduated students      |
| `student` | Current students        |
| `partner` | Company representatives |
| `admin`   | Platform administrators |

---

## Modules Overview

| Module              | Base Path                                                                 | Docs                                         |
| ------------------- | ------------------------------------------------------------------------- | -------------------------------------------- |
| Auth                | `/api/auth` (60 req/min rate limit)                                       | [→ Auth](docs/API.md#auth)                   |
| User Profile        | `/api/profile`                                                            | [→ Profile](docs/API.md#user-profile)        |
| Company Profile     | `/api/company`                                                            | [→ Company](docs/API.md#company-profile)     |
| Portfolio           | `/api/portfolio`                                                          | [→ Portfolio](docs/API.md#portfolio)         |
| Feed                | `/api/feed`                                                               | [→ Feed](docs/API.md#feed-posting)           |
| Group Forum         | `/api/groups`                                                             | [→ Groups](docs/API.md#group-forum)          |
| Events              | `/api/events`                                                             | [→ Events](docs/API.md#events)               |
| Jobs                | `/api/jobs`                                                               | [→ Jobs](docs/API.md#jobs)                   |
| Content Reporting   | `/api/reports`                                                            | [→ Reports](docs/API.md#content-reporting)   |
| Notifications       | `/api/notifications`                                                      | [→ Notifications](docs/API.md#notifications) |
| Admin               | `/api/admin`                                                              | [→ Admin](docs/API.md#admin-module)          |
| Categories (public) | `/api/categories`                                                         | [→ Categories](docs/API.md#categories)       |
| **Mentoring**       | `/api/mentors` · `/api/mentor` · `/api/student`                           | [→ Mentoring](docs/API.md#mentoring-module)  |
| **Messaging**       | `/api/messages` · `/api/users/:id/follow` · `/api/ws/ticket` · `/api/ws`  | [→ Messaging](docs/API.md#message-module)    |

---

## Response Format

All responses use a consistent envelope:

```json
// Success
{ "success": true, "data": { ... } }

// Error
{ "success": false, "code": "BAD_REQUEST", "error": "error message" }
```

> `code` is a stable English error code (`BAD_REQUEST`, `UNAUTHORIZED`, `FORBIDDEN`, `NOT_FOUND`, `CONFLICT`, `PAYLOAD_TOO_LARGE`, `TOO_MANY_REQUESTS`, `INTERNAL_ERROR`); `error` is human-readable in **Bahasa Indonesia**.

---

## Running Tests

### Unit & Security Tests (no live server required)

```bash
go test ./config ./controllers ./metrics ./middleware ./repository ./scheduler ./service ./utils ./ws
```

### Opt-in Redis & Postgres Integration Tests

```bash
# Cross-replica WebSocket Pub/Sub & single-use ticket tests (uses Redis DB 15)
TEST_REDIS_URL=redis://localhost:6379/15 go test ./ws -v

# Scheduler concurrency, SKIP LOCKED, and rollback tests (isolated temp schemas)
SCHEDULER_TEST_DSN='postgres://postgres:rootpassword@localhost:5432/alumni_community_db?sslmode=disable' go test ./scheduler -v -count=3
```

### Live-Server E2E Tests

Requires the server running on `localhost:8080` against a local database (mutates DB — never point at production):

```bash
go test -v ./test/...
```

> `TestAdmin` requires a seeded admin account (`ADMIN_EMAIL` + `ADMIN_PASSWORD` in `.env`).

---

## Health, Readiness & Metrics

| Endpoint       | Purpose                                                                                 |
| -------------- | --------------------------------------------------------------------------------------- |
| `GET /health`  | Process liveness (`200` `{ "status": "ok", "message": "Server is running" }`)           |
| `GET /ready`   | Readiness probe: checks Postgres ping, Redis ping, and `schema_migrations` version (`503` if not ready) |
| `GET /metrics` | Prometheus text metrics (`dropped_ws_total`, `notification_queue_depth`, etc.; bearer-protected when `METRICS_TOKEN` is set) |
