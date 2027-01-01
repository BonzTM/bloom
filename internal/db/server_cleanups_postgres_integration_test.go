//go:build integration

package db_test

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

// expiredResets gives the server two expired resets. The cleanup finds "b" first, in
// the order of time, and the cascade of a delete finds "a" first, in that of the key.
func (f serverLockFixture) expiredResets(t *testing.T) {
	t.Helper()
	insert := `INSERT INTO media_user_password_resets
		(media_server_id, media_user_id, username, code_hash, created_by_account_id, expires_at, created_at)
		SELECT $1, $2 || n, 'sam', decode(md5($1 || $2 || n) || md5($2 || n || $1), 'hex'), $3, $4, $5 FROM generate_series(1, $6::int) n`
	for user, expired := range map[string]time.Duration{"b": 2 * time.Hour, "a": time.Hour} {
		execTestSQL(t, f.pool, insert, f.serverID, user, f.owner.ID, f.now.Add(-expired), f.now.Add(-3*time.Hour), 1)
	}
	// Enough live ones of another server for PostgreSQL to use the indexes.
	other := newServerLockFixture(t, f.pool)
	execTestSQL(t, f.pool, insert, other.serverID, "live", f.owner.ID, f.now.AddDate(1, 0, 0), f.now, 5000)
	execTestSQL(t, f.pool, "ANALYZE media_user_password_resets")
}

func (f serverLockFixture) resetCount(t *testing.T) (count int) {
	t.Helper()
	if err := f.pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM media_user_password_resets WHERE media_server_id = $1", f.serverID).Scan(&count); err != nil {
		t.Fatalf("count password resets: %v", err)
	}
	return count
}

// The cleanup stops with one expired reset of the other server, and its delete starts.
func testResetCleanupMeetsServerDelete(t *testing.T, pool *sql.DB) {
	t.Helper()
	deleted, asked := newServerLockFixture(t, pool), newServerLockFixture(t, pool)
	reset := asked.reset(t)
	deleted.expiredResets(t)
	open := closeGate(t, pool, "BEFORE DELETE ON media_user_password_resets FOR EACH ROW WHEN (OLD.media_user_id = 'b1')")
	first := start(t, reset)
	waitForLockWaiters(t, pool, 1)
	second := start(t, deleted.deleteServer)
	waitForLockWaiters(t, pool, 2)
	open()
	if err := errors.Join(<-first, <-second); err != nil {
		t.Fatal(err)
	}
}

// The delete has the expired resets of its server and has not committed. A reset for
// another server leaves them alone, and the next one removes what is left.
func testResetCleanupDoesNotWait(t *testing.T, pool *sql.DB) {
	t.Helper()
	deleted, asked, next := newServerLockFixture(t, pool), newServerLockFixture(t, pool), newServerLockFixture(t, pool)
	reset, later := asked.reset(t), next.reset(t)
	deleted.expiredResets(t)
	holder, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer rollBack(t, holder)
	if _, err = holder.ExecContext(t.Context(), "DELETE FROM media_servers WHERE id = $1", deleted.serverID); err != nil {
		t.Fatalf("delete without a commit: %v", err)
	}
	select {
	case err = <-start(t, reset):
		if err != nil {
			t.Fatalf("password reset: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the password reset waits for the delete of another server")
	}
	rollBack(t, holder)
	if count := deleted.resetCount(t); count != 2 {
		t.Fatalf("%d expired resets after the refused delete, want 2", count)
	}
	if err = later(t.Context()); err != nil {
		t.Fatalf("next password reset: %v", err)
	}
	if count := deleted.resetCount(t); count != 0 {
		t.Fatalf("%d expired resets after the next one, want none", count)
	}
}

// Somebody else holds one expired session, as the delete of a server does. The cleanup
// removes the other one and leaves this one for its next turn.
func testSessionCleanupDoesNotWait(t *testing.T, pool *sql.DB) {
	t.Helper()
	f := newServerLockFixture(t, pool)
	store, err := db.NewSessionStore(pool, config.DriverPostgres, nil, discardLogger(), testutil.NewFakeClock(f.now))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	for _, token := range []string{"held", "free"} {
		execTestSQL(t, pool, "INSERT INTO sessions (token, data, expiry) VALUES ($1, '', $2)", token, f.now.Add(-time.Hour))
	}
	holder, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer rollBack(t, holder)
	if _, err = holder.ExecContext(t.Context(), "SELECT 1 FROM sessions WHERE token = 'held' FOR UPDATE"); err != nil {
		t.Fatalf("hold a session: %v", err)
	}
	for range 64 { // The store cleans up with each 64th session.
		if err = store.CommitCtx(t.Context(), "live", []byte("x"), f.now.Add(time.Hour)); err != nil {
			t.Fatalf("CommitCtx: %v", err)
		}
	}
	var held, free int
	if err = pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FILTER (WHERE token = 'held'),
		COUNT(*) FILTER (WHERE token = 'free') FROM sessions`).Scan(&held, &free); err != nil || held != 1 || free != 0 {
		t.Fatalf("held = %d, free = %d, %v; want 1 and 0", held, free, err)
	}
}
