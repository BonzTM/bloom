//go:build integration

package db_test

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func TestPostgresBackup(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the backup of a live PostgreSQL")
	}
	cfg := config.DatabaseConfig{
		Driver: config.DriverPostgres, DSN: dsn, MaxOpenConns: 4, MaxIdleConns: 4,
		ConnMaxLifetime: time.Minute, ConnMaxIdleTime: time.Minute,
	}
	admin, err := db.Open(t.Context(), cfg, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	schema := fmt.Sprintf("bloom_backup_%d", os.Getpid())
	backupExec(t, admin, "CREATE SCHEMA "+schema)
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	cfg.DSN = parsed.String()
	pool, err := db.Open(t.Context(), cfg, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pool.Close()
		// The context of the test has ended here.
		if _, err = admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil { //nolint:noctx // See above.
			t.Errorf("drop the schema: %v", err)
		}
	})
	runBackupSuite(t, pool, config.DriverPostgres)
	source, err := db.NewBackupSource(pool, config.DriverPostgres, discardLogger())
	if err != nil {
		t.Fatal(err)
	}

	t.Run("the same columns as SQLite", func(t *testing.T) {
		other := openSQLiteFile(t, filepath.Join(t.TempDir(), "bloom.db"), "5000")
		if err := db.Migrate(t.Context(), other, config.DriverSQLite); err != nil {
			t.Fatal(err)
		}
		sqlite, err := db.NewBackupSource(other, config.DriverSQLite, discardLogger())
		if err != nil {
			t.Fatal(err)
		}
		sameBackupSchemas(t, backupSchema(t, source), backupSchema(t, sqlite))
	})
	t.Run("no migration rewrites a table meanwhile", func(t *testing.T) {
		err := source.ReadSnapshot(t.Context(), func(core.BackupSnapshot) error {
			_, err := pool.ExecContext(t.Context(), "SET lock_timeout = 200; TRUNCATE sessions; RESET lock_timeout")
			if err == nil || !strings.Contains(err.Error(), "lock timeout") {
				t.Errorf("rewrite during the backup = %v, want a lock timeout", err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("generated values", func(t *testing.T) {
		backupExec(t, pool, "ALTER TABLE metadata_providers ADD COLUMN number BIGINT GENERATED ALWAYS AS IDENTITY")
		err := source.ReadSnapshot(t.Context(), nothing)
		if err == nil || !strings.Contains(err.Error(), "metadata_providers.number") {
			t.Errorf("backup of a generated column = %v, want its name", err)
		}
	})
}

// sameBackupSchemas keeps a file of one database readable for the other one.
func sameBackupSchemas(t *testing.T, one, other core.BackupSchema) {
	t.Helper()
	describe := func(schema core.BackupSchema) []string {
		var columns []string
		for _, table := range schema.Tables {
			for _, column := range table.Columns {
				columns = append(columns, fmt.Sprintf("%s.%s %s", table.Name, column.Name, column.Kind))
			}
		}
		slices.Sort(columns)
		return columns
	}
	a, b := describe(one), describe(other)
	for _, column := range a {
		if !slices.Contains(b, column) {
			t.Errorf("only one database has %s", column)
		}
	}
	if len(a) != len(b) || one.Version != other.Version {
		t.Errorf("%d and %d columns, versions %d and %d", len(a), len(b), one.Version, other.Version)
	}
}
