//go:build integration

package db_test

import (
	"os"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
)

func TestPostgresAuthoritySuite(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping live PostgreSQL authority test")
	}
	pool, err := db.Open(t.Context(), config.DatabaseConfig{
		Driver: config.DriverPostgres, DSN: dsn, MaxOpenConns: 5, MaxIdleConns: 5,
		ConnMaxLifetime: time.Minute, ConnMaxIdleTime: time.Minute,
	}, discardLogger())
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.MigrateDownAll(t.Context(), pool, config.DriverPostgres); err != nil {
		t.Fatalf("clean postgres: %v", err)
	}
	runAuthoritySuite(t, pool, config.DriverPostgres)
}
