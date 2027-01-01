//go:build integration

package runtime

import (
	"os"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
)

func TestOP6AlertsPostgres(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the alerts on PostgreSQL")
	}
	runAlertSuite(t, func(t *testing.T) config.DatabaseConfig {
		t.Helper()
		return config.DatabaseConfig{
			Driver: config.DriverPostgres, DSN: isolatedBootstrapDSN(t, dsn) + "&synchronous_commit=off", MaxOpenConns: 4, MaxIdleConns: 4,
			ConnMaxLifetime: 1000 * time.Hour, ConnMaxIdleTime: 1000 * time.Hour,
		}
	})
}
