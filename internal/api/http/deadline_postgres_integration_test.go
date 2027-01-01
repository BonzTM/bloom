//go:build integration

package http

import (
	"os"
	"testing"

	"github.com/BonzTM/bloom/internal/config"
)

func TestSlowPostgresIsUnavailable(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping live PostgreSQL deadline test")
	}
	requireSlowDatabaseUnavailable(t, config.DatabaseConfig{Driver: config.DriverPostgres, DSN: dsn}, "SELECT pg_sleep(10)")
}
