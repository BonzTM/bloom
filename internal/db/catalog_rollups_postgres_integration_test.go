//go:build integration

package db_test

import (
	"database/sql"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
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
