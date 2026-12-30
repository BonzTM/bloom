//go:build integration

package db_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

// testPostgresRollupWritersSerialize holds one rollup writer open while a second
// session saves a watch of the same series. The second must wait and then count
// the first writer's watch; counting from an older snapshot would lose it.
func testPostgresRollupWritersSerialize(t *testing.T, pool *sql.DB) {
	t.Helper()
	fixture := newRollupFixture(t, pool, config.DriverPostgres, "Rollup Serialization")
	tx, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin first writer: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err = postgres.New(tx).LockWatchDedup(t.Context(), "catalog-rollup:"+fixture.serverID); err != nil {
		t.Fatalf("take rollup lock: %v", err)
	}
	if _, err = tx.ExecContext(t.Context(), `INSERT INTO watches
(id,media_server_id,media_user_id,username,device_id,device_name,client,server_session_id,item_id,item_name,
 item_type,series_name,play_method,state,started_at,last_seen_at,ended_at,active_seconds,last_position_ms,
 source,created_at,updated_at)
VALUES ($1,$2,'user-9','u','d','d','c','s',$3,'e','Episode','s','direct_play','stopped',$4,$4,$4,60,0,'poll',$4,$4)`,
		mustID(t), fixture.serverID, rollupFirstID, fixture.now); err != nil {
		t.Fatalf("insert first writer's watch: %v", err)
	}
	mutation := fixture.watch(t, rollupSecondID, "user-1", time.Hour)
	saved := make(chan error, 1)
	go func() { saved <- fixture.playback.SaveWatches(t.Context(), []core.PlaybackMutation{mutation}) }()
	waitForAdvisoryWaiter(t, pool, saved)
	if err = tx.Commit(); err != nil {
		t.Fatalf("commit first writer: %v", err)
	}
	if err = <-saved; err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	fixture.assertRollup(t, rollupSeriesID, rollupWant{2, 120, 2, 0, time.Hour})
}

// testPostgresRebuildIgnoresStaleStatistics rebuilds a server whose items
// arrived after the last ANALYZE. The planner then expects a few rows for it,
// and nested loops over tens of thousands take minutes.
func testPostgresRebuildIgnoresStaleStatistics(t *testing.T, pool *sql.DB) {
	t.Helper()
	serverID, now := mustID(t), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	other := newRollupFixture(t, pool, config.DriverPostgres, "Rollup Statistics Other")
	createCatalogServer(t, pool, config.DriverPostgres, serverID, "Rollup Statistics", now)
	analyzeCatalogPlanTables(t, pool, config.DriverPostgres)
	size := newLargeRollupSize(config.DriverPostgres)
	seedLargeRollupCatalog(t, pool, config.DriverPostgres, serverID, size)
	store, err := db.NewExclusionStore(pool, config.DriverPostgres)
	if err != nil {
		t.Fatalf("NewExclusionStore: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*largeRollupBudget)
	defer cancel()
	started := time.Now()
	if err = store.ReplaceExclusions(ctx, core.MediaServerExclusions{MediaServerID: serverID}); err != nil {
		t.Fatalf("rebuild with stale statistics after %s: %v", time.Since(started), err)
	}
	t.Logf("rebuild with stale statistics took %s", time.Since(started))
	var plays int
	if err = pool.QueryRowContext(t.Context(), `SELECT SUM(plays) FROM library_items
WHERE media_server_id=$1 AND item_type='Series'`, serverID).Scan(&plays); err != nil || plays != size.watches {
		t.Fatalf("series plays = %d, %v; want %d", plays, err, size.watches)
	}
	for _, id := range []string{serverID, other.serverID} {
		execTestSQL(t, pool, "DELETE FROM media_servers WHERE id=$1", id)
	}
	analyzeCatalogPlanTables(t, pool, config.DriverPostgres)
}

func waitForAdvisoryWaiter(t *testing.T, pool *sql.DB, saved <-chan error) {
	t.Helper()
	for range 200 {
		var waiting int
		if err := pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pg_locks
WHERE locktype='advisory' AND NOT granted
  AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`).Scan(&waiting); err != nil {
			t.Fatalf("read advisory waiters: %v", err)
		}
		if waiting > 0 {
			return
		}
		select {
		case err := <-saved:
			t.Fatalf("the second writer finished (%v) while the first held the rollup lock", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("the second writer never waited for the rollup lock")
}
