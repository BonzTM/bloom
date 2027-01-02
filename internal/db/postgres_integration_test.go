//go:build integration

// The PostgreSQL half of the ADR 0004 parity proof runs the SAME engine suite
// as the SQLite test against a LIVE database. It is gated behind the
// `integration` build tag so the default `make verify` stays green offline;
// run it with:
//
//	BLOOM_TEST_POSTGRES_DSN='postgres://bloom:bloom@localhost:5432/bloom?sslmode=disable' \
//		go test -tags=integration ./internal/db/...
//
// CI sets the DSN against a service container (.github/workflows/ci.yml).
package db_test

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func TestPostgresEngineSuite(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping live PostgreSQL parity test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, config.DatabaseConfig{
		Driver:          config.DriverPostgres,
		DSN:             dsn,
		MaxOpenConns:    5,
		MaxIdleConns:    5,
		ConnMaxLifetime: time.Minute,
		ConnMaxIdleTime: time.Minute,
	}, discardLogger())
	if err != nil {
		t.Fatalf("Open postgres: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	// Start from a clean slate so a previous run's rows cannot collide; the
	// suite's own up/down/up then proves the migrations.
	if err := db.MigrateDownAll(ctx, pool, config.DriverPostgres); err != nil {
		t.Fatalf("MigrateDownAll (pre-clean): %v", err)
	}

	runEngineSuite(t, pool, config.DriverPostgres)
	t.Run("concurrent cross-source activity deduplication", func(t *testing.T) {
		testConcurrentPostgresCrossSourceDeduplication(
			t, pool, newImportFixture(t, pool, config.DriverPostgres),
		)
	})
	t.Run("catalog rollup writers serialize per server", func(t *testing.T) {
		testPostgresRollupWritersSerialize(t, pool)
	})
	t.Run("full rebuild survives stale statistics", func(t *testing.T) {
		testPostgresRebuildIgnoresStaleStatistics(t, pool)
	})
	assertPostgresSchema(t, pool)
}

func TestPostgresPlans(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping live PostgreSQL plan test")
	}
	pool, err := db.Open(t.Context(), config.DatabaseConfig{
		Driver: config.DriverPostgres, DSN: ownSchema(t, dsn, "plans"), MaxOpenConns: 1, MaxIdleConns: 1,
		ConnMaxLifetime: time.Hour, ConnMaxIdleTime: time.Hour,
	}, discardLogger())
	if err != nil {
		t.Fatalf("Open postgres: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	runPlanTests(t, pool, config.DriverPostgres)
}

func testConcurrentPostgresCrossSourceDeduplication(
	t *testing.T, pool *sql.DB, fixture importFixture,
) {
	t.Helper()
	reporting := createClaimedImport(t, fixture, core.ImportSourcePlaybackReporting, "0")
	backup := createClaimedImport(t, fixture, core.ImportSourceStatisticsBackup, `{"id":"upload","offset":0}`)
	reportingRecord := importedRecord("77", "reporting-item", fixture.now)
	reportingRecord.MediaUserID = "reporting-user"
	statisticsBackupRecord := importedRecord("backup-activity", "backup-item", fixture.now)
	statisticsBackupRecord.OriginRecordID = "77"
	statisticsBackupRecord.MediaUserID = "backup-user"

	start := make(chan struct{})
	results := make(chan core.ImportBatchResult, 2)
	errorsFound := make(chan error, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for _, candidate := range []struct {
		job    core.ImportJob
		record core.ImportedWatch
	}{{reporting, reportingRecord}, {backup, statisticsBackupRecord}} {
		go func() {
			ready.Done()
			<-start
			result, err := fixture.store.CommitImportBatch(
				t.Context(), singleImportBatch(fixture, candidate.job, candidate.record),
			)
			results <- result
			errorsFound <- err
		}()
	}
	ready.Wait()
	close(start)
	var imported, duplicate int64
	for range 2 {
		if err := <-errorsFound; err != nil {
			t.Fatalf("concurrent cross-source commit: %v", err)
		}
		result := <-results
		imported += result.Imported
		duplicate += result.Duplicate
	}
	if imported != 1 || duplicate != 1 {
		t.Fatalf("concurrent counters = imported %d duplicate %d", imported, duplicate)
	}
	var watches int
	err := pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM watches
		WHERE media_server_id = $1 AND import_source IN ('playback_reporting', 'jellystat')
		  AND (import_record_id = '77' OR import_origin_record_id = '77')`, fixture.serverID).Scan(&watches)
	if err != nil || watches != 1 {
		t.Fatalf("cross-source watches = %d, %v", watches, err)
	}
}

func assertPostgresSchema(t *testing.T, pool *sql.DB) {
	t.Helper()
	assertColumns(t, pool, postgresColumns, expectedAccountColumns)
	assertColumns(t, pool, postgresSessionColumns, expectedSessionColumns)
	assertColumns(t, pool, postgresRoleColumns, expectedRoleColumns)
	assertColumns(t, pool, postgresRolePermissionColumns, expectedRolePermissionColumns)
	assertColumns(t, pool, postgresAccountRoleColumns, expectedAccountRoleColumns)
	assertColumns(t, pool, postgresMediaServerColumns, expectedMediaServerColumns)
	assertColumns(t, pool, postgresIdentityColumns, expectedIdentityColumns)
	assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
		return postgresTableColumns(ctx, pool, "invites")
	}, expectedInviteColumns)
	assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
		return postgresTableColumns(ctx, pool, "invite_libraries")
	}, expectedInviteLibraryColumns)
	assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
		return postgresTableColumns(ctx, pool, "invite_redemptions")
	}, expectedInviteRedemptionColumns)
	assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
		return postgresTableColumns(ctx, pool, "invite_provisioning_failures")
	}, expectedInviteProvisioningFailureColumns)
	assertColumns(t, pool, postgresWatchColumns, expectedWatchColumns)
	assertColumns(t, pool, postgresWatchSegmentColumns, expectedWatchSegmentColumns)
	assertColumns(t, pool, postgresWatchPositionColumns, expectedWatchPositionColumns)
	assertColumns(t, pool, postgresImportColumns, expectedImportColumns)
	assertColumns(t, pool, postgresImportUploadColumns, expectedImportUploadColumns)
	assertColumns(t, pool, postgresRequestColumns, expectedRequestColumns)
	for table, want := range map[string][]string{
		"library_items": expectedLibraryItemColumns, "library_item_genres": expectedLibraryItemGenreColumns,
		"library_syncs": expectedLibrarySyncColumns,
	} {
		assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
			return postgresTableColumns(ctx, pool, table)
		}, want)
	}
	assertCatalogIndexes(t, pool, postgresTableIndexes)
}

func postgresSessionColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	rows, err := pool.QueryContext(ctx,
		"SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'sessions' ORDER BY column_name")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanStrings(rows)
}

func postgresRoleColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "roles")
}

func postgresRolePermissionColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "role_permissions")
}

func postgresAccountRoleColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "account_roles")
}

func postgresMediaServerColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "media_servers")
}

func postgresIdentityColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "account_identities")
}

func postgresWatchColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "watches")
}

func postgresWatchSegmentColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "watch_segments")
}

func postgresWatchPositionColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "watch_positions")
}

func postgresImportColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "imports")
}

func postgresImportUploadColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "import_uploads")
}

func postgresRequestColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return postgresTableColumns(ctx, pool, "requests")
}

func postgresTableColumns(ctx context.Context, pool *sql.DB, table string) ([]string, error) {
	rows, err := pool.QueryContext(ctx,
		"SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 ORDER BY column_name", table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanStrings(rows)
}

func postgresTableIndexes(ctx context.Context, pool *sql.DB, table string) ([]string, error) {
	rows, err := pool.QueryContext(ctx, `SELECT indexname FROM pg_indexes
        WHERE schemaname=current_schema() AND tablename=$1 AND indexname NOT LIKE '%_pkey' ORDER BY indexname`, table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanStrings(rows)
}

// postgresColumns lists the accounts columns via information_schema.
func postgresColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	rows, err := pool.QueryContext(ctx,
		"SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'accounts' ORDER BY column_name")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanStrings(rows)
}
