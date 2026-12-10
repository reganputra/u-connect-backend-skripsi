package utils

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/reganputra/skripsi-backend/constant"
)

func TestLoadEnvFileSupportsQuotesAndExportWithoutOverriding(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := `
# comment line
export TEST_QUOTED_KEY="hello world # inside quotes"
TEST_SINGLE_QUOTED='single value'
TEST_EXISTING_KEY="from_file"
`
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TEST_EXISTING_KEY", "from_os")
	_ = os.Unsetenv("TEST_QUOTED_KEY")
	_ = os.Unsetenv("TEST_SINGLE_QUOTED")
	t.Cleanup(func() {
		_ = os.Unsetenv("TEST_QUOTED_KEY")
		_ = os.Unsetenv("TEST_SINGLE_QUOTED")
	})

	LoadEnvFile(envPath)

	if got := os.Getenv("TEST_QUOTED_KEY"); got != "hello world # inside quotes" {
		t.Fatalf("TEST_QUOTED_KEY=%q", got)
	}
	if got := os.Getenv("TEST_SINGLE_QUOTED"); got != "single value" {
		t.Fatalf("TEST_SINGLE_QUOTED=%q", got)
	}
	if got := os.Getenv("TEST_EXISTING_KEY"); got != "from_os" {
		t.Fatalf("existing env was overwritten: %q", got)
	}
}

func TestValidateRequiredEnvFailFast(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	if err := ValidateRequiredEnv(); err == nil {
		t.Fatal("expected error when JWT_SECRET is empty")
	}

	t.Setenv("JWT_SECRET", "secret")
	t.Setenv("REDIS_URL", "")
	if err := ValidateRequiredEnv(); err == nil {
		t.Fatal("expected error when REDIS_URL is empty")
	}

	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DB_HOST", "")
	if err := ValidateRequiredEnv(); err == nil {
		t.Fatal("expected error in production without DATABASE_URL or DB_HOST")
	}

	t.Setenv("DATABASE_URL", "postgres://user:pass@db:5432/app")
	if err := ValidateRequiredEnv(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParsePaginationCanonicalBounds(t *testing.T) {
	app := fiber.New()
	var got PaginationParams
	app.Get("/list", func(c *fiber.Ctx) error {
		got = ParsePaginationParams(c, constant.DefaultLimit)
		return c.SendStatus(fiber.StatusOK)
	})

	res, err := app.Test(httptest.NewRequest("GET", "/list?page=-3&limit=999", nil))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got.Page != 1 || got.Limit != constant.MaxLimit {
		t.Fatalf("got %+v, want Page=1 Limit=%d", got, constant.MaxLimit)
	}

	res2, err := app.Test(httptest.NewRequest("GET", "/list", nil))
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if got.Page != constant.DefaultPage || got.Limit != constant.DefaultLimit {
		t.Fatalf("got %+v, want defaults Page=%d Limit=%d", got, constant.DefaultPage, constant.DefaultLimit)
	}
}
