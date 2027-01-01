package db_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	sqlitelib "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

const writeLockServerID = "88000000-0000-4000-8000-000000000001"

var writeLockNow = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

// writeLockCase prepares one store method that reads before it writes, and
// returns the call that must wait for another writer.
type writeLockCase struct {
	name    string
	prepare func(*testing.T, *sql.DB) func(context.Context) error
}

// TestSQLiteWriteTransactionsWaitForAnotherWriter holds the write lock on a
// second pool. SQLite refuses at once to upgrade a transaction that already
// read, whatever the busy timeout, so each method must take the lock first.
func TestSQLiteWriteTransactionsWaitForAnotherWriter(t *testing.T) {
	for _, test := range []writeLockCase{
		{"library sync page", preparePageCommit},
		{"library sync archives", prepareArchiveCommit},
		{"library sync completion", prepareSyncCompletion},
		{"import claim", prepareImportClaim},
		{"role grant", prepareRoleGrant},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bloom.db")
			pool := openSQLiteFile(t, path, "5000")
			if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
				t.Fatalf("Migrate: %v", err)
			}
			createCatalogServer(t, pool, config.DriverSQLite, writeLockServerID, "Write Lock", writeLockNow)
			call := test.prepare(t, pool)
			other := holdSQLiteWriteLock(t, openSQLiteFile(t, path, "5000"))
			done := make(chan error, 1)
			go func() { done <- call(t.Context()) }()
			select {
			case err := <-done:
				t.Fatalf("call ended while another writer held the lock: %v", err)
			case <-time.After(500 * time.Millisecond):
			}
			if err := other.Commit(); err != nil {
				t.Fatalf("commit other writer: %v", err)
			}
			if err := <-done; err != nil {
				t.Fatalf("call after the other writer committed: %v", err)
			}
		})
	}
}

// A writer that never ends still costs no more than the busy timeout, and a
// read-only transaction does not wait for it at all.
func TestSQLiteWriteLockBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bloom.db")
	pool := openSQLiteFile(t, path, "300")
	if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	holdSQLiteWriteLock(t, openSQLiteFile(t, path, "300"))

	start := time.Now()
	_, err := pool.BeginTx(t.Context(), nil)
	waited := time.Since(start)
	var busy *sqlitelib.Error
	if !errors.As(err, &busy) || busy.Code() != sqlite3.SQLITE_BUSY {
		t.Fatalf("BeginTx during a long write = %v, want SQLITE_BUSY", err)
	}
	// SQLite's last pause can end just before the timeout. The driver's own
	// default is five seconds.
	if waited < 150*time.Millisecond || waited > 3*time.Second {
		t.Fatalf("BeginTx waited %s, want about the busy timeout of 300ms", waited)
	}
	// The writer still holds the lock, so a reader that waited for it would fail.
	reader, err := pool.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("read-only BeginTx during a long write: %v", err)
	}
	defer endSQLiteTest(t, reader)
	var servers int
	if err := reader.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM media_servers").Scan(&servers); err != nil {
		t.Fatalf("read during a long write: %v", err)
	}
}

func openSQLiteFile(t *testing.T, path, busyTimeout string) *sql.DB {
	t.Helper()
	pool, err := db.Open(t.Context(), config.DatabaseConfig{
		Driver:       config.DriverSQLite,
		DSN:          "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(" + busyTimeout + ")",
		MaxOpenConns: 4, MaxIdleConns: 4, ConnMaxLifetime: time.Hour, ConnMaxIdleTime: time.Hour,
	}, discardLogger())
	if err != nil {
		t.Fatalf("open SQLite file: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func holdSQLiteWriteLock(t *testing.T, pool *sql.DB) *sql.Tx {
	t.Helper()
	tx, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin other writer: %v", err)
	}
	t.Cleanup(func() { endSQLiteTest(t, tx) })
	if _, err := tx.ExecContext(t.Context(), "UPDATE roles SET description = description"); err != nil {
		t.Fatalf("write as other writer: %v", err)
	}
	return tx
}

func endSQLiteTest(t *testing.T, tx *sql.Tx) {
	t.Helper()
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		t.Errorf("roll back: %v", err)
	}
}

func claimWriteLockSync(t *testing.T, pool *sql.DB) (core.LibraryCatalogStore, core.LibrarySync) {
	t.Helper()
	store, err := db.NewLibraryCatalogStore(pool, config.DriverSQLite)
	if err != nil {
		t.Fatalf("NewLibraryCatalogStore: %v", err)
	}
	return store, claimCatalogSync(t, store, writeLockServerID, writeLockNow)
}

func preparePageCommit(t *testing.T, pool *sql.DB) func(context.Context) error {
	t.Helper()
	store, sync := claimWriteLockSync(t, pool)
	return func(ctx context.Context) error {
		item := catalogSuiteItem(writeLockServerID, "item-a", "Alpha", writeLockNow)
		_, err := store.CommitLibrarySyncPage(ctx, sync, []core.LibraryItem{item}, "", writeLockNow)
		if err != nil {
			return err
		}
		var name string
		return pool.QueryRowContext(ctx, "SELECT name FROM library_items WHERE item_id = 'item-a'").Scan(&name)
	}
}

func prepareArchiveCommit(t *testing.T, pool *sql.DB) func(context.Context) error {
	t.Helper()
	store, sync := claimWriteLockSync(t, pool)
	return func(ctx context.Context) error {
		_, err := store.CommitLibrarySyncArchives(ctx, sync, []string{"item-a"}, "", writeLockNow)
		return err
	}
}

func prepareSyncCompletion(t *testing.T, pool *sql.DB) func(context.Context) error {
	t.Helper()
	store, sync := claimWriteLockSync(t, pool)
	return func(ctx context.Context) error {
		_, err := store.FinishLibrarySync(ctx, sync, writeLockNow)
		return err
	}
}

func prepareImportClaim(t *testing.T, pool *sql.DB) func(context.Context) error {
	t.Helper()
	fixture := newImportFixture(t, pool, config.DriverSQLite)
	job := fixture.job(t, core.ImportSourcePlaybackReporting, "0", fixture.now)
	if err := fixture.store.CreateImport(t.Context(), job); err != nil {
		t.Fatalf("CreateImport: %v", err)
	}
	return func(ctx context.Context) error {
		lease := core.ImportLease{Token: "write-lock", ExpiresAt: fixture.now.Add(time.Minute)}
		_, err := fixture.store.ClaimImport(ctx, lease, fixture.now)
		return err
	}
}

func prepareRoleGrant(t *testing.T, pool *sql.DB) func(context.Context) error {
	t.Helper()
	_, _, admin := newAuthorizationTestStores(t, pool, config.DriverSQLite)
	account := core.Account{ID: mustID(t), Username: "write-lock", CreatedAt: writeLockNow}
	if err := admin.CreateAccountWithRole(t.Context(), account, "member"); err != nil {
		t.Fatalf("CreateAccountWithRole: %v", err)
	}
	return func(ctx context.Context) error {
		_, err := admin.GrantRole(ctx, account.ID, "owner")
		return err
	}
}
