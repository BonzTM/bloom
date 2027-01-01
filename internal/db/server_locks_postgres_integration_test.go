//go:build integration

package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/testutil"
)

// serverLockFixture is one media server with a catalog, a watch and an account, and the
// stores that write for it.
type serverLockFixture struct {
	rollupFixture
	pool       *sql.DB
	authority  db.AuthorityStore
	exclusions core.ExclusionStore
	owner      core.Account
	watched    core.PlaybackMutation
}

func TestPostgresServerLocks(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping live PostgreSQL lock test")
	}
	pool, err := db.Open(t.Context(), config.DatabaseConfig{
		Driver: config.DriverPostgres, DSN: dsn, MaxOpenConns: 8, MaxIdleConns: 8,
		ConnMaxLifetime: time.Minute, ConnMaxIdleTime: time.Minute,
	}, discardLogger())
	if err != nil {
		t.Fatalf("Open postgres: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err = errors.Join(db.MigrateDownAll(t.Context(), pool, config.DriverPostgres), db.Migrate(t.Context(), pool, config.DriverPostgres)); err != nil {
		t.Fatalf("prepare postgres: %v", err)
	}
	t.Run("writers that meet take turns", func(t *testing.T) { testServerWritersTakeTurns(t, pool) })
	t.Run("a writer after the delete finds no server", func(t *testing.T) { testWriterAfterServerDelete(t, pool) })
	t.Run("a delete that waits stops no other account change", func(t *testing.T) { testWaitingDeleteStopsNobody(t, pool) })
	t.Run("a cleanup of resets meets the delete of another server", func(t *testing.T) { testResetCleanupMeetsServerDelete(t, pool) })
	t.Run("a cleanup of resets does not wait for a delete", func(t *testing.T) { testResetCleanupDoesNotWait(t, pool) })
	t.Run("a cleanup of email confirmations does not wait", func(t *testing.T) { testConfirmationCleanupDoesNotWait(t, pool) })
	t.Run("a cleanup of sessions does not wait", func(t *testing.T) { testSessionCleanupDoesNotWait(t, pool) })
	t.Run("a rebuild is not compiled", func(t *testing.T) { testRebuildIsNotCompiled(t, pool) })
	t.Run("a signup for a new invite meets the delete", func(t *testing.T) { testSignupMeetsServerDelete(t, pool) })
}

func newServerLockFixture(t *testing.T, pool *sql.DB) serverLockFixture {
	t.Helper()
	f := serverLockFixture{pool: pool, rollupFixture: newRollupFixture(t, pool, config.DriverPostgres, "Locks "+mustID(t))}
	var err error
	if f.authority, err = db.NewAuthorityStore(pool, config.DriverPostgres, db.OIDCState{}, testutil.NewFakeClock(f.now)); err != nil {
		t.Fatalf("NewAuthorityStore: %v", err)
	}
	if f.exclusions, err = db.NewExclusionStore(pool, config.DriverPostgres); err != nil {
		t.Fatalf("NewExclusionStore: %v", err)
	}
	accounts, _, err := db.NewAccountStores(pool, config.DriverPostgres)
	if err != nil {
		t.Fatalf("NewAccountStores: %v", err)
	}
	f.owner = core.Account{ID: mustID(t), Username: "locks-" + mustID(t), CreatedAt: f.now}
	if err = accounts.CreateAccount(t.Context(), f.owner); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	f.watched = f.watch(t, rollupFirstID, "user-1", 0)
	if err = f.playback.SaveWatches(t.Context(), []core.PlaybackMutation{f.watched}); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	return f
}

func (f serverLockFixture) deleteServer(ctx context.Context) error {
	return f.authority.DeleteMediaServer(ctx, f.serverID)
}

func (f serverLockFixture) exclude(ctx context.Context) error {
	return f.exclusions.ReplaceExclusions(ctx, core.MediaServerExclusions{MediaServerID: f.serverID, MediaUserIDs: []string{"user-9"}})
}

func (f serverLockFixture) removal(*testing.T) func(context.Context) error { return f.deleteServer }

func (f serverLockFixture) exclusion(*testing.T) func(context.Context) error { return f.exclude }

// accountRemoval deletes the account that makes the resets and the confirmation.
func (f serverLockFixture) accountRemoval(*testing.T) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := f.pool.ExecContext(ctx, "DELETE FROM accounts WHERE id = $1", f.owner.ID)
		return err
	}
}

func rollBack(t *testing.T, tx *sql.Tx) {
	t.Helper()
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		t.Errorf("roll back: %v", err)
	}
}

// The writers below prepare their work and return the one transaction that is tested.

// page writes a known item and a new one.
func (f serverLockFixture) page(t *testing.T) func(context.Context) error {
	t.Helper()
	sync := claimCatalogSync(t, f.store, f.serverID, f.now)
	items := []core.LibraryItem{rollupItems(f.serverID, f.now)[1], catalogSuiteItem(f.serverID, "new", "new", f.now)}
	return func(ctx context.Context) error {
		_, err := f.store.CommitLibrarySyncPage(ctx, sync, items, "", f.now)
		return err
	}
}

// finish ends a second walk that found a new movie.
func (f serverLockFixture) finish(t *testing.T) func(context.Context) error {
	t.Helper()
	sync := claimCatalogSync(t, f.store, f.serverID, f.now.Add(time.Minute))
	movie := catalogSuiteItem(f.serverID, "movie", "movie", f.now.Add(time.Minute))
	movie.ItemType = "Movie"
	sync, err := f.store.CommitLibrarySyncPage(t.Context(), sync, []core.LibraryItem{movie}, "", f.now.Add(time.Minute))
	if err != nil {
		t.Fatalf("CommitLibrarySyncPage: %v", err)
	}
	return func(ctx context.Context) error {
		_, err := f.store.FinishLibrarySync(ctx, sync, f.now.Add(time.Minute))
		return err
	}
}

func (f serverLockFixture) importBatch(t *testing.T) func(context.Context) error {
	t.Helper()
	store, err := db.NewImportStore(f.pool, config.DriverPostgres)
	if err != nil {
		t.Fatalf("NewImportStore: %v", err)
	}
	fixture := importFixture{store: store, serverID: f.serverID, ownerID: f.owner.ID, now: f.now}
	job := createClaimedImport(t, fixture, core.ImportSourcePlaybackReporting, "0")
	return func(ctx context.Context) error {
		_, err := store.CommitImportBatch(ctx, singleImportBatch(fixture, job, importedRecord("1", "imported", f.now)))
		return err
	}
}

// save updates the stored watch and then adds one.
func (f serverLockFixture) save(t *testing.T) func(context.Context) error {
	t.Helper()
	changed := f.watched
	changed.Watch.ActiveTime += time.Minute
	added := f.watch(t, "imported", "user-2", time.Hour)
	return func(ctx context.Context) error {
		return f.playback.SaveWatches(ctx, []core.PlaybackMutation{changed, added})
	}
}

// reset replaces an expired password reset of the same server.
func (f serverLockFixture) reset(t *testing.T) func(context.Context) error {
	t.Helper()
	store, err := db.NewMediaUserPasswordResetStore(f.pool, config.DriverPostgres)
	if err != nil {
		t.Fatalf("NewMediaUserPasswordResetStore: %v", err)
	}
	value := core.MediaUserPasswordReset{
		MediaServerID: f.serverID, MediaUserID: mustID(t), Username: "sam", CreatedBy: f.owner.ID,
		CreatedAt: f.now, ExpiresAt: f.now.Add(core.MediaUserPasswordResetLifetime),
	}
	_, first := resetCode(t)
	_, second := resetCode(t)
	if err = store.ReplaceMediaUserPasswordReset(t.Context(), value, first); err != nil {
		t.Fatalf("ReplaceMediaUserPasswordReset: %v", err)
	}
	value.MediaUserID = mustID(t)
	value.CreatedAt, value.ExpiresAt = value.ExpiresAt, value.ExpiresAt.Add(core.MediaUserPasswordResetLifetime)
	return func(ctx context.Context) error { return store.ReplaceMediaUserPasswordReset(ctx, value, second) }
}

// Each writer stops in the middle of its transaction, when it has changed a record of
// the server and is about to add one. Then the rival starts and waits. With two lock
// orders, PostgreSQL ends one of them with "deadlock detected" when the writer goes on.
func testServerWritersTakeTurns(t *testing.T, pool *sql.DB) {
	t.Helper()
	type work func(serverLockFixture, *testing.T) func(context.Context) error
	remove, exclude := serverLockFixture.removal, serverLockFixture.exclusion
	for _, test := range []struct {
		name          string
		writer, rival work
		gate          string
	}{
		{"sync page and delete", serverLockFixture.page, remove, "INSERT ON library_item_genres"},
		{"sync completion and delete", serverLockFixture.finish, remove, "INSERT ON library_title_stays"},
		{"import and delete", serverLockFixture.importBatch, remove, "INSERT ON watches"},
		{"playback and delete", serverLockFixture.save, remove, "INSERT ON watches FOR EACH ROW WHEN (NEW.item_id = 'imported')"},
		{"password reset and delete", serverLockFixture.reset, remove, "INSERT ON media_user_password_resets"},
		{"password reset and delete of its author", serverLockFixture.reset, serverLockFixture.accountRemoval, "DELETE ON media_user_password_resets"},
		{
			"email confirmation and delete of its account", serverLockFixture.confirmation, serverLockFixture.accountRemoval,
			"DELETE ON account_email_confirmations FOR EACH ROW WHEN (OLD.email = 'other@example.com')",
		},
		{"sync completion and exclusions", serverLockFixture.finish, exclude, "INSERT ON library_title_stays"},
		{"sync page and playback", serverLockFixture.page, serverLockFixture.save, "INSERT ON library_item_genres"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newServerLockFixture(t, pool)
			writer, rival := test.writer(f, t), test.rival(f, t)
			open := closeGate(t, pool, "BEFORE "+test.gate)
			first := start(t, writer)
			waitForLockWaiters(t, pool, 1)
			second := start(t, rival)
			waitForLockWaiters(t, pool, 2)
			open()
			if err := errors.Join(<-first, <-second); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The delete stops before its commit, and the writer starts.
func testWriterAfterServerDelete(t *testing.T, pool *sql.DB) {
	t.Helper()
	for name, test := range map[string]struct {
		writer func(serverLockFixture, *testing.T) func(context.Context) error
		want   error
	}{
		"sync page":       {serverLockFixture.page, core.ErrLibrarySyncLeaseLost},
		"sync completion": {serverLockFixture.finish, core.ErrLibrarySyncLeaseLost},
		"import":          {serverLockFixture.importBatch, core.ErrImportLeaseLost},
		"password reset":  {serverLockFixture.reset, core.ErrNotFound},
		"exclusions":      {serverLockFixture.exclusion, core.ErrNotFound},
		"watch deletion":  {serverLockFixture.forgetWatch, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newServerLockFixture(t, pool)
			writer := test.writer(f, t)
			open := closeGate(t, pool, "AFTER DELETE ON media_servers")
			deleted := start(t, f.deleteServer)
			waitForLockWaiters(t, pool, 1)
			late := start(t, writer)
			waitForLockWaiters(t, pool, 2)
			open()
			if err := <-deleted; err != nil {
				t.Fatalf("delete: %v", err)
			}
			if err := <-late; !errors.Is(err, test.want) {
				t.Fatalf("writer = %v, want %v", err, test.want)
			}
		})
	}
}

// Every sign-in and account change needs the authority lock. A delete that waits for a
// long library sync must not hold it meanwhile.
func testWaitingDeleteStopsNobody(t *testing.T, pool *sql.DB) {
	t.Helper()
	busy, other := newServerLockFixture(t, pool), newServerLockFixture(t, pool)
	writer := busy.finish(t)
	open := closeGate(t, pool, "BEFORE INSERT ON library_title_stays")
	finished := start(t, writer)
	waitForLockWaiters(t, pool, 1)
	waiting := start(t, busy.deleteServer)
	waitForLockWaiters(t, pool, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := other.deleteServer(ctx); err != nil {
		t.Errorf("change next to the waiting delete: %v", err)
	}
	open()
	if err := errors.Join(<-finished, <-waiting); err != nil {
		t.Fatal(err)
	}
}

// A rebuild keeps the lock of its server. Compiling its plan took longer than the work.
func testRebuildIsNotCompiled(t *testing.T, pool *sql.DB) {
	t.Helper()
	tx, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer rollBack(t, tx)
	if err = postgres.New(tx).PreferSetBasedPlans(t.Context()); err != nil {
		t.Fatalf("PreferSetBasedPlans: %v", err)
	}
	var jit string
	if err = tx.QueryRowContext(t.Context(), "SELECT current_setting('jit')").Scan(&jit); err != nil || jit != "off" {
		t.Fatalf("jit = %q, %v; want off", jit, err)
	}
}

func (f serverLockFixture) forgetWatch(t *testing.T) func(context.Context) error {
	t.Helper()
	store, err := db.NewWatchDeletionStore(f.pool, config.DriverPostgres)
	if err != nil {
		t.Fatalf("NewWatchDeletionStore: %v", err)
	}
	ended := f.watched.Watch.StartedAt.Add(time.Minute)
	execTestSQL(t, f.pool, "UPDATE watches SET state = 'stopped', ended_at = $1 WHERE id = $2", ended, f.watched.Watch.ID)
	return func(ctx context.Context) error {
		result, err := store.DeleteWatches(ctx, core.WatchDeletion{
			WatchIDs: []string{f.watched.Watch.ID}, ActiveAfter: ended.Add(time.Hour), Now: ended.Add(2 * time.Hour),
		})
		if err == nil && len(result.Missing) != 1 {
			err = fmt.Errorf("result = %+v, want the watch missing", result)
		}
		return err
	}
}

// The delete has looked for invites and waits for the server. Meanwhile somebody makes
// an invite, and a signup uses it.
func testSignupMeetsServerDelete(t *testing.T, pool *sql.DB) {
	t.Helper()
	f := newServerLockFixture(t, pool)
	_, invites, err := db.NewInviteStores(pool, config.DriverPostgres)
	if err != nil {
		t.Fatalf("NewInviteStores: %v", err)
	}
	holder, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer rollBack(t, holder)
	if _, err = holder.ExecContext(t.Context(), "SELECT 1 FROM media_servers WHERE id = $1 FOR KEY SHARE", f.serverID); err != nil {
		t.Fatalf("keep the server: %v", err)
	}
	deleted := start(t, f.deleteServer)
	waitForLockWaiters(t, pool, 1)
	_, hash := createInviteFixture(t, invites, f.owner.ID, f.serverID, "New", f.now)
	open := closeGate(t, pool, "BEFORE INSERT ON invite_provisioning_failures")
	refused := errors.New("the media server refused")
	signedUp := start(t, func(ctx context.Context) error {
		_, redeemErr := invites.RedeemInvite(ctx, inviteSignup(hash), testutil.NewFakeClock(f.now.Add(time.Minute)),
			func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
				return core.InviteRedemption{}, refused
			})
		return redeemErr
	})
	waitForLockWaiters(t, pool, 2)
	if err = holder.Commit(); err != nil {
		t.Fatalf("let the server go: %v", err)
	}
	waitForLockWaiters(t, pool, 2)
	time.Sleep(50 * time.Millisecond) // The delete goes from one lock to the next.
	waitForLockWaiters(t, pool, 2)
	open()
	if err = <-signedUp; !errors.Is(err, refused) {
		t.Errorf("signup = %v, want the answer of the media server", err)
	}
	if err = <-deleted; !errors.Is(err, core.ErrMediaServerHasInvites) {
		t.Errorf("delete = %v, want %v", err, core.ErrMediaServerHasInvites)
	}
}

// closeGate stops every transaction at a trigger until the returned function is called.
func closeGate(t *testing.T, pool *sql.DB, event string) (open func()) {
	t.Helper()
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("connection for the gate: %v", err)
	}
	execTestSQL(t, pool, `CREATE OR REPLACE FUNCTION test_gate() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock_shared(424242); RETURN COALESCE(NEW, OLD); END $$`)
	if _, err = conn.ExecContext(t.Context(), "SELECT pg_advisory_lock(424242)"); err != nil {
		t.Fatalf("close the gate: %v", err)
	}
	// The name comes after those of the foreign keys, so an AFTER trigger runs last.
	if !strings.Contains(event, "FOR EACH ROW") {
		event += " FOR EACH ROW"
	}
	execTestSQL(t, pool, "CREATE TRIGGER zz_test_gate "+event+" EXECUTE FUNCTION test_gate()")
	opened := false
	open = func() {
		if opened {
			return
		}
		opened = true
		if _, err := conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock(424242)"); err != nil {
			t.Errorf("open the gate: %v", err)
		}
		_ = conn.Close()
	}
	t.Cleanup(func() {
		open()
		if _, err := pool.ExecContext(context.Background(), "DROP FUNCTION test_gate CASCADE"); err != nil {
			t.Errorf("remove the gate: %v", err)
		}
	})
	return open
}

func start(t *testing.T, work func(context.Context) error) <-chan error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- work(ctx) }()
	return done
}

func waitForLockWaiters(t *testing.T, pool *sql.DB, want int) {
	t.Helper()
	var waiting int
	for range 500 {
		if err := pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatalf("count waiting transactions: %v", err)
		}
		if waiting == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%d transactions wait for a lock, want %d", waiting, want)
}
