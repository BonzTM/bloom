package db

import (
	"context"
	"database/sql"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// queuedFile opens a database file with one table, and returns its queue.
func queuedFile(t *testing.T, busyTimeout string) (*sql.DB, writeQueue) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bloom.db")
	connector, err := newQueuedConnector("file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(" + busyTimeout + ")&_txlock=immediate")
	if err != nil {
		t.Fatalf("newQueuedConnector: %v", err)
	}
	pool := sql.OpenDB(connector)
	t.Cleanup(func() { _ = pool.Close() })
	if _, err := pool.ExecContext(t.Context(), "CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	queued, ok := connector.(*queuedConnector)
	if !ok {
		t.Fatalf("connector has type %T", connector)
	}
	return pool, queued.queue
}

// writePaths lists every way in which database/sql lets a caller write.
var writePaths = map[string]func(context.Context, *sql.DB) error{
	"statement": func(ctx context.Context, pool *sql.DB) error {
		_, err := pool.ExecContext(ctx, "INSERT INTO notes (body) VALUES ($1)", "a")
		return err
	},
	"statement with returned row": func(ctx context.Context, pool *sql.DB) error {
		var id int64
		return pool.QueryRowContext(ctx, "-- name: Insert :one\nINSERT INTO notes (body) VALUES ('a') RETURNING id").Scan(&id)
	},
	"prepared statement": func(ctx context.Context, pool *sql.DB) error {
		stmt, err := pool.PrepareContext(ctx, "INSERT INTO notes (body) VALUES ($1)")
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		_, err = stmt.ExecContext(ctx, "a")
		return err
	},
	"prepared statement with returned row": func(ctx context.Context, pool *sql.DB) error {
		stmt, err := pool.PrepareContext(ctx, "INSERT INTO notes (body) VALUES ($1) RETURNING id")
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		var id int64
		return stmt.QueryRowContext(ctx, "a").Scan(&id)
	},
	"transaction": func(ctx context.Context, pool *sql.DB) error {
		return withTransaction(ctx, pool, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "INSERT INTO notes (body) VALUES ('a')")
			return err
		})
	},
	"transaction on a connection": func(ctx context.Context, pool *sql.DB) error {
		return withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
			_, err := conn.ExecContext(ctx, "INSERT INTO notes (body) VALUES ('a')")
			return err
		})
	},
}

// Only the queue holds these writes back: nobody has the lock of SQLite.
func TestEveryWritePathWaitsForItsTurn(t *testing.T) {
	for name, write := range writePaths {
		t.Run(name, func(t *testing.T) {
			pool, queue := queuedFile(t, "5000")
			queue <- struct{}{}
			done := make(chan error, 1)
			go func() { done <- write(t.Context(), pool) }()
			select {
			case err := <-done:
				t.Fatalf("the write went around the queue: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			queue.leave()
			if err := <-done; err != nil {
				t.Fatalf("write in its turn: %v", err)
			}
			requireRows(t, pool, 1)
			requireFree(t, queue)
		})
	}
}

func TestReadsDoNotQueue(t *testing.T) {
	pool, queue := queuedFile(t, "5000")
	queue <- struct{}{}
	defer queue.leave()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	requireRows(t, pool, 0)
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("read-only BeginTx: %v", err)
	}
	var count int
	err = tx.QueryRowContext(ctx, "WITH n AS (SELECT * FROM notes) SELECT COUNT(*) FROM n").Scan(&count)
	if err = errors.Join(err, tx.Commit()); err != nil {
		t.Fatalf("read-only transaction: %v", err)
	}
}

func TestWritersAreServedInOrderAndCanGiveUp(t *testing.T) {
	queue := newWriteQueue()
	queue <- struct{}{}
	ctx, giveUp := context.WithCancel(t.Context())
	served, left := make(chan int, 8), make(chan error, 1)
	for i := range 8 {
		go func() {
			if i == 3 {
				left <- queue.enter(ctx, time.Minute)
				return
			}
			if queue.enter(t.Context(), time.Minute) == nil {
				served <- i
				queue.leave()
			}
		}()
		time.Sleep(20 * time.Millisecond) // The next writer comes later.
	}
	giveUp()
	select {
	case err := <-left:
		if !errors.Is(err, context.Canceled) || errors.Is(err, core.ErrDatabaseBusy) {
			t.Fatalf("writer that gave up = %v, want only context.Canceled", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("a writer that gave up stayed in the queue")
	}
	queue.leave()
	got := make([]int, 0, 7)
	for range 7 {
		got = append(got, <-served)
	}
	if want := []int{0, 1, 2, 4, 5, 6, 7}; !slices.Equal(got, want) {
		t.Fatalf("writers were served as %v, want %v", got, want)
	}
	requireFree(t, queue)
}

// Each of these writes fails in its own way, and the next one still gets a turn.
func TestFailedWritesGiveTheTurnBack(t *testing.T) {
	failure := errors.New("refused")
	for name, fail := range map[string]func(context.Context, *sql.DB) error{
		"statement": func(ctx context.Context, pool *sql.DB) error {
			_, err := pool.ExecContext(ctx, "INSERT INTO missing VALUES (1)")
			return err
		},
		"work": func(ctx context.Context, pool *sql.DB) error {
			return withSQLiteWriteTransaction(ctx, pool, func(*sql.Conn) error { return failure })
		},
		"canceled transaction": func(ctx context.Context, pool *sql.DB) error {
			ctx, cancel := context.WithCancel(ctx)
			return withTransaction(ctx, pool, func(tx *sql.Tx) error {
				cancel()
				_, err := tx.ExecContext(ctx, "INSERT INTO notes (body) VALUES ('a')")
				return err
			})
		},
		"rollback that SQLite already did": func(ctx context.Context, pool *sql.DB) error {
			return withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
				_, err := conn.ExecContext(ctx, "INSERT OR ROLLBACK INTO notes (id) VALUES (1), (1)")
				return err
			})
		},
		"panic": func(ctx context.Context, pool *sql.DB) (err error) {
			defer func() {
				if recover() != nil {
					err = failure
				}
			}()
			return withSQLiteWriteTransaction(ctx, pool, func(*sql.Conn) error { panic("boom") })
		},
	} {
		t.Run(name, func(t *testing.T) {
			pool, queue := queuedFile(t, "1000")
			if err := fail(t.Context(), pool); err == nil {
				t.Fatal("the write did not fail")
			}
			for name, write := range writePaths {
				if err := write(t.Context(), pool); err != nil {
					t.Fatalf("%s after the failure: %v", name, err)
				}
			}
			requireRows(t, pool, len(writePaths))
			requireFree(t, queue)
		})
	}
}

// A write that waits for the transaction around it cannot succeed. It ends after
// the busy timeout, and the transaction goes on.
func TestWriteInsideAnotherTransactionEnds(t *testing.T) {
	pool, queue := queuedFile(t, "200")
	err := withSQLiteWriteTransaction(t.Context(), pool, func(conn *sql.Conn) error {
		if err := writePaths["statement"](t.Context(), pool); !errors.Is(err, core.ErrDatabaseBusy) {
			t.Errorf("nested write = %v, want ErrDatabaseBusy", err)
		}
		_, err := conn.ExecContext(t.Context(), "INSERT INTO notes (body) VALUES ('a')")
		return err
	})
	if err != nil {
		t.Fatalf("outer transaction: %v", err)
	}
	requireRows(t, pool, 1)
	requireFree(t, queue)
}

func requireRows(t *testing.T, pool *sql.DB, want int) {
	t.Helper()
	var got int
	if err := pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM notes").Scan(&got); err != nil || got != want {
		t.Fatalf("rows = %d, %v, want %d", got, err, want)
	}
}

func requireFree(t *testing.T, queue writeQueue) {
	t.Helper()
	// database/sql rolls a canceled transaction back in the background.
	if err := queue.enter(t.Context(), 30*time.Second); err != nil {
		t.Fatalf("the turn was not given back: %v", err)
	}
	queue.leave()
}

func TestStatementKindOf(t *testing.T) {
	for query, want := range map[string]statementKind{
		"":                                     statementUnknown,
		"-- only a comment":                    statementUnknown,
		"/*/ SELECT 1":                         statementUnknown,
		"/* a */ -- b\n select 1 ; ":           statementReads,
		"\f\r\n\tSELECT\f1":                    statementReads,
		"SELECT 1; DELETE FROM a":              statementUnknown,
		"SELECT/**/1":                          statementReads,
		"WITH a AS (SELECT 1) SELECT * FROM a": statementReads,
		"WITH a AS (SELECT 1) DELETE FROM b":   statementWrites,
		"WITH a AS (SELECT 1) SELECT replace(b, c) FROM a": statementWrites,
		"insert into a values (1);":                        statementWrites,
		"INSERT INTO a VALUES (1); SAVEPOINT b":            statementUnknown,
		"PRAGMA user_version = 1":                          statementUnknown,
		"SAVEPOINT a":                                      statementControls,
		"begin immediate":                                  statementControls,
		"\fBEGIN\fTRANSACTION":                             statementControls,
		"BEGIN /* now */":                                  statementControls,
		"BEGIN; SELECT 1":                                  statementControls,
		"COMMIT;":                                          statementControls,
		"ROLLBACK TRANSACTION":                             statementControls,
		"ROLLBACK TO a":                                    statementControls,
	} {
		if got := statementKindOf(query); got != want {
			t.Errorf("statementKindOf(%q) = %d, want %d", query, got, want)
		}
	}
}

// trickyQueries hide a write from a reader who looks only at the start.
var trickyQueries = []string{
	"WITH s AS (SELECT ?) REPLACE /*upsert*/ INTO notes(body) SELECT * FROM s RETURNING id",
	"WITH s AS (SELECT 1) replace\finto notes(body) SELECT * FROM s",
	"WITH s AS (SELECT 1)INSERT INTO notes(body)SELECT*FROM s",
	"WITH s AS (SELECT 1)/**/DELETE FROM notes",
	"WITH s AS (SELECT 'x')UPDATE notes SET body = 'a'",
	"/* SELECT */ DELETE FROM notes",
	"-- SELECT\nDELETE FROM notes",
	"\fDELETE\fFROM notes",
	"\ufeffDELETE FROM notes",
}

// SQLite itself tells for each query whether it takes the write lock. A write that
// counts as a read would go around the queue.
func TestStatementKindMatchesSQLiteForEveryQuery(t *testing.T) {
	pool, err := Open(t.Context(), config.DatabaseConfig{
		Driver: config.DriverSQLite, DSN: "file:" + filepath.Join(t.TempDir(), "bloom.db"), MaxOpenConns: 2, MaxIdleConns: 2,
	}, discardTestLogger())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustExec(t, pool, "CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)")
	for _, query := range trickyQueries {
		if !takesWriteLock(t, pool, query) || statementKindOf(query) == statementReads {
			t.Errorf("this write counts as a read: %q", query)
		}
	}
	reads, writes := 0, 0
	for _, query := range generatedSQLiteQueries(t) {
		isRead, takesLock := statementKindOf(query) == statementReads, takesWriteLock(t, pool, query)
		if takesLock == isRead {
			t.Errorf("SQLite takes the write lock: %t, but it counts as a read: %t, for\n%s", takesLock, isRead, query)
		}
		if takesLock {
			writes++
		} else {
			reads++
		}
	}
	if reads < 100 || writes < 100 {
		t.Fatalf("checked %d reads and %d writes, want at least 100 of each", reads, writes)
	}
}

// takesWriteLock reads the program of a query: its Transaction step has 1 in the
// second operand when it writes.
func takesWriteLock(t *testing.T, pool *sql.DB, query string) bool {
	t.Helper()
	rows, err := pool.QueryContext(t.Context(), "EXPLAIN "+query, make([]any, strings.Count(query, "?"))...)
	if err != nil {
		t.Fatalf("explain %s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	writes := false
	for rows.Next() {
		var address, p1, p2, p3, p5 int
		var opcode string
		var p4, comment sql.NullString
		if err := rows.Scan(&address, &opcode, &p1, &p2, &p3, &p4, &p5, &comment); err != nil {
			t.Fatalf("read program: %v", err)
		}
		writes = writes || (opcode == "Transaction" && p2 != 0)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read program of %s: %v", query, err)
	}
	return writes
}

func generatedSQLiteQueries(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("sqlite/*.sql.go")
	if err != nil {
		t.Fatalf("list generated queries: %v", err)
	}
	queries := make([]string, 0, 400)
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(literal.Value)
			if err == nil && strings.HasPrefix(text, "-- name: ") {
				queries = append(queries, text)
			}
			return true
		})
	}
	return queries
}

// A second pool, or the plain driver, would write without the queue.
func TestOnlyOpenPoolOpensDatabases(t *testing.T) {
	openers := make([]string, 0, 2)
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(parsed, func(node ast.Node) bool {
				if call, ok := node.(*ast.SelectorExpr); ok {
					if name, ok := call.X.(*ast.Ident); ok && name.Name == "sql" && (call.Sel.Name == "Open" || call.Sel.Name == "OpenDB") {
						openers = append(openers, filepath.Base(path)+" sql."+call.Sel.Name)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("read the sources: %v", err)
		}
	}
	if want := []string{"db.go sql.Open", "db.go sql.OpenDB"}; !slices.Equal(openers, want) {
		t.Fatalf("databases are opened by %v, want only %v: use db.Open", openers, want)
	}
}

// A lock on a person that cannot be written yet is not taken, and the caller
// tries again. It does not matter whether Bloom or another program is in the way.
func TestMediaUserLockIsNotTakenWhileOthersWrite(t *testing.T) {
	pool, queue := queuedFile(t, "50")
	queue <- struct{}{}
	defer queue.leave()
	now := time.Now()
	taken, err := newSqliteUserLocks(pool).AcquireMediaUserLock(t.Context(), core.MediaUserLock{
		MediaServerID: "88000000-0000-4000-8000-000000000001", MediaUserID: "88000000000040008000000000000003",
		Token: "88000000-0000-4000-8000-000000000002", ExpiresAt: now.Add(time.Minute),
	}, now)
	if taken || err != nil {
		t.Fatalf("lock during other writes = %t, %v, want false without an error", taken, err)
	}
}
