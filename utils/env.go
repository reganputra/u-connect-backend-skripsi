package utils

import (
	"fmt"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// LoadEnvFile loads environment variables from filename using godotenv (supporting
// quoted values, export prefixes, and inline comments) without overriding variables
// already present in the process environment (M-5). Missing files are ignored.
func LoadEnvFile(filename string) {
	if _, err := os.Stat(filename); err != nil {
		return
	}
	_ = godotenv.Load(filename)
}

// GetEnv returns the non-empty environment variable key, or fallback if unset/empty.
func GetEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}

// ValidateRequiredEnv enforces fail-fast checks on mandatory configuration (M-5).
func ValidateRequiredEnv() error {
	if strings.TrimSpace(os.Getenv("JWT_SECRET")) == "" {
		return fmt.Errorf("JWT_SECRET environment variable is not set")
	}
	if strings.TrimSpace(os.Getenv("REDIS_URL")) == "" {
		return fmt.Errorf("REDIS_URL environment variable is not set")
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "production") {
		if strings.TrimSpace(os.Getenv("DATABASE_URL")) == "" && strings.TrimSpace(os.Getenv("DB_HOST")) == "" {
			return fmt.Errorf("DATABASE_URL (or DB_HOST) must be set when APP_ENV=production")
		}
	}
	return nil
}
