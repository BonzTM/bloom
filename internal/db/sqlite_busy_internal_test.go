package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// twoPrograms returns a pool and one connection of another program on one file. It has
// a rollback journal, where readers and writers wait for each other.
func twoPrograms(t *testing.T) (*sql.DB, *sql.Conn) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bloom.db")
	dsn := "file:" + path + "?_pragma=busy_timeout(200)&_pragma=journal_mode(DELETE)&_txlock=immediate"
	pool, err := openPool("sqlite", dsn)
	if err != nil {
		t.Fatalf("open the pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	plain, err := sql.Open("sqlite", dsn) // Another program has no queue.
	if err != nil {
		t.Fatalf("open the other program: %v", err)
	}
	t.Cleanup(func() { _ = plain.Close() })
	mustExec(t, pool, "CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)")
	other, err := plain.Conn(t.Context())
	if err != nil {
		t.Fatalf("open the other program: %v", err)
	}
	t.Cleanup(func() { _ = other.Close() })
	return pool, other
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func mustExec(t *testing.T, on execer, query string) {
	t.Helper()
	if _, err := on.ExecContext(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func readNotes(ctx context.Context, pool *sql.DB) error {
	var count int
	return pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM notes").Scan(&count)
}

// requireTemporary runs a call until the busy timeout ends it, and again until its
// own deadline does.
func requireTemporary(t *testing.T, name string, call func(context.Context) error) {
	t.Helper()
	if err := call(t.Context()); !errors.Is(err, core.ErrDatabaseBusy) {
		t.Errorf("%s after the busy timeout = %v, want ErrDatabaseBusy", name, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	if err := call(ctx); !errors.Is(err, core.ErrDatabaseBusy) {
		t.Errorf("%s after its deadline = %v, want ErrDatabaseBusy", name, err)
	}
}

func TestBusyWhileAConnectionOpens(t *testing.T) {
	pool, other := twoPrograms(t)
	pool.SetMaxIdleConns(-1) // Each call opens a connection.
	mustExec(t, other, "BEGIN EXCLUSIVE")
	if err := readNotes(t.Context(), pool); !errors.Is(err, core.ErrDatabaseBusy) {
		t.Errorf("read on a new connection = %v, want ErrDatabaseBusy", err)
	}
	mustExec(t, other, "ROLLBACK")
	if err := readNotes(t.Context(), pool); err != nil {
		t.Errorf("read after the other program ended: %v", err)
	}
}

func TestBusyOnEveryStatement(t *testing.T) {
	pool, other := twoPrograms(t)
	if err := readNotes(t.Context(), pool); err != nil { // Leaves an open connection.
		t.Fatalf("read: %v", err)
	}
	pool.SetMaxOpenConns(1)
	mustExec(t, other, "BEGIN EXCLUSIVE")
	requireTemporary(t, "read", func(ctx context.Context) error { return readNotes(ctx, pool) })
	requireTemporary(t, "ping", func(ctx context.Context) error {
		if _, err := pool.ExecContext(ctx, "PRAGMA user_version"); err != nil {
			return err
		}
		return pool.PingContext(ctx)
	})
	for name, write := range writePaths {
		requireTemporary(t, name, func(ctx context.Context) error { return write(ctx, pool) })
	}
}

// With a rollback journal, a reader of another program holds up only the commit.
func TestBusyOnCommit(t *testing.T) {
	pool, other := twoPrograms(t)
	mustExec(t, pool, "INSERT INTO notes (body) VALUES ('a')")
	mustExec(t, other, "BEGIN DEFERRED")
	var id int
	if err := other.QueryRowContext(t.Context(), "SELECT id FROM notes").Scan(&id); err != nil {
		t.Fatalf("read as the other program: %v", err)
	}
	for name, write := range writePaths {
		requireTemporary(t, name, func(ctx context.Context) error { return write(ctx, pool) })
	}
	mustExec(t, other, "ROLLBACK")
	requireRows(t, pool, 1)
	for name, write := range writePaths {
		if err := write(t.Context(), pool); err != nil {
			t.Errorf("%s after the other program ended: %v", name, err)
		}
	}
	requireRows(t, pool, 1+len(writePaths))
}

// Nobody else uses the database, so the error must not blame a lock.
func TestSlowStatementDoesNotBlameALock(t *testing.T) {
	pool, _ := queuedFile(t, "5000")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := pool.ExecContext(ctx, `INSERT INTO notes (body)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1000000000) SELECT max(i) FROM n`)
	if !errors.Is(err, core.ErrDatabaseBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow statement = %v, want ErrDatabaseBusy and the deadline", err)
	}
	if strings.Contains(err.Error(), "lock") || strings.Contains(err.Error(), "other") {
		t.Errorf("slow statement without a competitor = %q, which blames somebody", err)
	}
}

func TestOtherFailuresAreNotBusy(t *testing.T) {
	pool, _ := queuedFile(t, "5000")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for query, ctx := range map[string]context.Context{
		"INSERT INTO notes (id) VALUES (1), (1)": t.Context(),
		"SELECT * FROM missing":                  t.Context(),
		"SELEC":                                  t.Context(),
		"INSERT INTO notes (body) VALUES ('a')":  canceled,
	} {
		if _, err := pool.ExecContext(ctx, query); err == nil || errors.Is(err, core.ErrDatabaseBusy) {
			t.Errorf("%s = %v, want an error that is not ErrDatabaseBusy", query, err)
		}
	}
}

// A write has ended before the caller reads its rows, so open rows keep no turn.
func TestTurnEndsWithTheStatementThatTookIt(t *testing.T) {
	pool, queue := queuedFile(t, "5000")
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	defer func() { _ = conn.Close() }()
	for _, query := range []string{
		"INSERT INTO notes (body) VALUES ('a'), ('b') RETURNING id",
		"SELECT 1",
		"INSERT INTO notes (body) VALUES ('a'), ('b') RETURNING id",
	} {
		rows, err := conn.QueryContext(t.Context(), query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		defer func() {
			if err := errors.Join(rows.Close(), rows.Err()); err != nil {
				t.Errorf("close the rows of %s: %v", query, err)
			}
		}()
		requireFree(t, queue)
	}
	mustExec(t, conn, "INSERT INTO notes (body) VALUES ('c')")
	requireFree(t, queue)
	requireRows(t, pool, 5)
}

// A transaction that stays open on a connection of the pool would take in the
// writes of the next caller, and lose them.
func TestNoTransactionStaysOpenInThePool(t *testing.T) {
	for _, query := range []string{
		"SAVEPOINT a",
		"BEGIN",
		"begin immediate",
		"; BEGIN",
		"\ufeffBEGIN",
		"\f\vBEGIN",
		"\fBEGIN IMMEDIATE",
		"BEGIN /* now */ IMMEDIATE",
		"BEGIN; INSERT INTO missing VALUES (1)",
		"BEGIN; SELECT 1",
		"SELECT 1; BEGIN",
		"INSERT INTO notes (body) VALUES ('x'); SAVEPOINT a",
		"/* a */ -- b\n SAVEPOINT a",
		"COMMIT; BEGIN",
	} {
		for name, run := range map[string]func(*sql.DB) error{
			"exec": func(pool *sql.DB) error { _, err := pool.ExecContext(t.Context(), query); return err },
			"query": func(pool *sql.DB) error {
				rows, err := pool.QueryContext(t.Context(), query)
				if err != nil {
					return err
				}
				return errors.Join(rows.Err(), rows.Close()) //nolint:sqlclosecheck // The test is about the error of Close.
			},
			"prepared": func(pool *sql.DB) error {
				stmt, err := pool.PrepareContext(t.Context(), query)
				if err != nil {
					return err
				}
				defer func() { _ = stmt.Close() }()
				_, err = stmt.ExecContext(t.Context())
				return err
			},
		} {
			t.Run(name+" "+query, func(t *testing.T) {
				pool, queue := queuedFile(t, "1000")
				pool.SetMaxOpenConns(1)
				if err := run(pool); err == nil {
					t.Error("a statement that leaves a transaction open was accepted")
				}
				requireFree(t, queue)
				mustExec(t, pool, "INSERT INTO notes (body) VALUES ('kept')")
				if _, err := pool.ExecContext(t.Context(), "ROLLBACK"); err == nil {
					t.Error("the next caller wrote into an open transaction")
				}
				var kept int
				if err := pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM notes WHERE body = 'kept'").Scan(&kept); err != nil || kept != 1 {
					t.Errorf("kept rows = %d, %v, want 1", kept, err)
				}
			})
		}
	}
}

// A script without a transaction, a schema change and a PRAGMA stay allowed.
func TestCleanScriptsAreAllowed(t *testing.T) {
	pool, queue := queuedFile(t, "1000")
	for _, query := range []string{
		"INSERT INTO notes (body) VALUES ('a'); INSERT INTO notes (body) VALUES ('b')",
		"CREATE TABLE more (id INTEGER)",
		"PRAGMA user_version = 3",
		"VACUUM",                       // SQLite refuses it inside a transaction.
		"PRAGMA journal_mode = DELETE", // And this one.
	} {
		mustExec(t, pool, query)
		requireFree(t, queue)
	}
	requireRows(t, pool, 2)
}

// Also while the rows of a write are open, no later statement leaves a transaction.
func TestNoTransactionStaysOpenBehindOpenRows(t *testing.T) {
	pool, queue := queuedFile(t, "1000")
	pool.SetMaxOpenConns(1)
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	rows, err := conn.QueryContext(t.Context(), "INSERT INTO notes (body) VALUES ('a'), ('b') RETURNING id")
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	_, savepointErr := conn.ExecContext(t.Context(), "SELECT 1; SAVEPOINT a")
	if err := errors.Join(savepointErr, rows.Err(), rows.Close(), conn.Close()); err == nil { //nolint:sqlclosecheck // The test is about when the rows close.
		t.Error("a transaction that stays open was accepted")
	}
	requireFree(t, queue)
	mustExec(t, pool, "INSERT INTO notes (body) VALUES ('kept')")
	if _, err := pool.ExecContext(t.Context(), "ROLLBACK"); err == nil {
		t.Error("the next caller wrote into an open transaction")
	}
}

// The three texts of withSQLiteWriteTransaction are the only ones that control a
// transaction. Each other one is refused, and the transaction goes on.
func TestOtherTransactionControlIsRefused(t *testing.T) {
	pool, queue := queuedFile(t, "1000")
	refused := []string{
		"BEGIN", "COMMIT", "END", "ROLLBACK", "SAVEPOINT a", "RELEASE a", "commit", "COMMIT;", "ROLLBACK/**/",
		"ROLLBACK" + strings.Repeat(" ", 56) + "TO x", "-- a\nCOMMIT", "COMMIT; BEGIN",
	}
	err := withSQLiteWriteTransaction(t.Context(), pool, func(conn *sql.Conn) error {
		mustExec(t, conn, "INSERT INTO notes (body) VALUES ('a')")
		for _, query := range refused {
			if query != "COMMIT" && query != "ROLLBACK" {
				if _, err := conn.ExecContext(t.Context(), query); err == nil || !strings.Contains(err.Error(), "BeginTx") {
					t.Errorf("exec %q = %v, want a refusal that names BeginTx", query, err)
				}
			}
			rows, err := conn.QueryContext(t.Context(), query)
			if err == nil {
				t.Errorf("query %q was accepted: %v", query, errors.Join(rows.Err(), rows.Close())) //nolint:sqlclosecheck // Only after a failure.
			}
			stmt, err := conn.PrepareContext(t.Context(), query)
			if err == nil {
				t.Errorf("prepare %q was accepted: %v", query, stmt.Close()) //nolint:sqlclosecheck // Only after a failure.
			}
		}
		mustExec(t, conn, "INSERT INTO notes (body) VALUES ('b')")
		return nil
	})
	if err != nil {
		t.Fatalf("the transaction did not go on: %v", err)
	}
	requireRows(t, pool, 2)
	requireFree(t, queue)
}

// The caller used up its time before it asked, so the database is not to blame.
func TestDeadlineBeforeTheStatementIsNotBusy(t *testing.T) {
	pool, _ := queuedFile(t, "5000")
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for _, query := range []string{"SELECT 1", "INSERT INTO notes (body) VALUES ('a')", "PRAGMA user_version", "COMMIT"} {
		_, err := conn.ExecContext(ctx, query)
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, core.ErrDatabaseBusy) {
			t.Errorf("%s = %v, want only the deadline", query, err)
		}
	}
}

type lateClock struct{}

func (lateClock) Now() time.Time { return time.Now() }

// A slow password hash used up the whole time of a request. The database was free, and
// the log must not send the operator to look for a lock.
func TestDeadlineBeforeTheConnectionIsNotBusy(t *testing.T) {
	pool, queue := queuedFile(t, "5000")
	permissions := newSQLiteAuthorization(pool)
	accounts := &sqliteAccounts{q: sqliteQueries(pool)}
	sessions := &sessionStore{pool: pool, driver: config.DriverSQLite, clock: lateClock{}}
	own := &accountSessionStore{pool: pool, driver: config.DriverSQLite, clock: lateClock{}}
	late, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for name, ask := range map[string]func() error{
		"a write transaction": func() error {
			return withSQLiteWriteTransaction(late, pool, func(*sql.Conn) error { return nil })
		},
		"a transaction":     func() error { return withTransaction(late, pool, func(*sql.Tx) error { return nil }) },
		"one write":         func() error { return sqliteQueries(pool).DeleteEmailConfirmations(late, "x") },
		"permissions":       func() error { _, err := permissions.Permissions(late, "x"); return err },
		"roles":             func() error { _, err := permissions.ListRoles(late, "", 1); return err },
		"an account":        func() error { _, err := accounts.GetAccount(late, "x"); return err },
		"find a session":    func() error { _, _, err := sessions.FindCtx(late, "x"); return err },
		"save a session":    func() error { return sessions.CommitCtx(late, "x", nil, time.Now()) },
		"delete a session":  func() error { return sessions.DeleteCtx(late, "x") },
		"claim a sign-in":   func() error { _, err := (&oidcFlowStore{pool: pool}).ClaimOIDCFlow(late, "x"); return err },
		"list the sessions": func() error { _, err := own.load(late, core.Account{ID: "x"}); return err },
	} {
		err := ask()
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, core.ErrDatabaseBusy) || !strings.Contains(err.Error(), "the time of the request was over before") {
			t.Errorf("%s = %v, want that the request came too late", name, err)
		}
	}
	requireFree(t, queue)
}
