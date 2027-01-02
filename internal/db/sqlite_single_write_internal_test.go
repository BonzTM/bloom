package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	sqlitelib "modernc.org/sqlite"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// singleWrites lists each way to run one statement that writes, and what it leaves
// of the two notes 'old'. Each one changes both notes or adds two. A caller on a slow
// computer needs a moment before it reads its rows.
func singleWrites() map[string]func(context.Context, *sql.DB) error {
	writes := map[string]func(context.Context, *sql.DB) error{}
	for verb, statement := range map[string]string{
		"INSERT": "INSERT INTO notes (body) VALUES ('new'), ('new')",
		"UPDATE": "UPDATE notes SET body = 'new'",
		"DELETE": "DELETE FROM notes WHERE body = 'old'",
	} {
		returning := statement + " RETURNING id"
		writes[verb] = func(ctx context.Context, pool *sql.DB) error {
			_, err := pool.ExecContext(ctx, statement)
			return err
		}
		writes[verb+" prepared"] = func(ctx context.Context, pool *sql.DB) error {
			return withPrepared(ctx, pool, statement, func(stmt *sql.Stmt) error {
				_, err := stmt.ExecContext(ctx)
				return err
			})
		}
		writes[verb+" RETURNING, first row"] = func(ctx context.Context, pool *sql.DB) error {
			var id int
			row := sqlitePool{pool}.QueryRowContext(ctx, returning)
			time.Sleep(slowCaller)
			return row.Scan(&id)
		}
		for rows, limit := range map[string]int{"no row": 0, "one row": 1, "all rows": 3} {
			writes[verb+" RETURNING, "+rows] = func(ctx context.Context, pool *sql.DB) error {
				found, err := sqlitePool{pool}.QueryContext(ctx, returning)
				return readSome(found, err, limit)
			}
			writes[verb+" RETURNING prepared, "+rows] = func(ctx context.Context, pool *sql.DB) error {
				ctx = untilStored(ctx, returning)
				return withPrepared(ctx, pool, returning, func(stmt *sql.Stmt) error {
					found, err := stmt.QueryContext(ctx)
					return readSome(found, err, limit)
				})
			}
		}
	}
	return writes
}

const slowCaller = 5 * time.Millisecond

func withPrepared(ctx context.Context, pool *sql.DB, query string, use func(*sql.Stmt) error) error {
	stmt, err := pool.PrepareContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	return use(stmt)
}

// readSome asks for at most limit rows. It looks at each error.
func readSome(rows *sql.Rows, err error, limit int) error {
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	time.Sleep(slowCaller)
	for range limit {
		if !rows.Next() {
			break
		}
	}
	return errors.Join(rows.Close(), rows.Err())
}

// changed tells whether a single write is stored. It needs a connection of another pool:
// one of the same pool can see a change that is not stored.
func changed(t *testing.T, observer *sql.DB) bool {
	t.Helper()
	var old, all int
	err := observer.QueryRowContext(t.Context(), "SELECT COUNT(*) FILTER (WHERE body = 'old'), COUNT(*) FROM notes").Scan(&old, &all)
	if err != nil {
		t.Fatalf("read the notes: %v", err)
	}
	return old != 2 || all != 2
}

// observe opens the file of a pool a second time, without the queue.
func observe(t *testing.T, pool *sql.DB) *sql.DB {
	t.Helper()
	var path string
	if err := pool.QueryRowContext(t.Context(), "SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path); err != nil {
		t.Fatalf("find the file: %v", err)
	}
	observer, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(1000)")
	if err != nil {
		t.Fatalf("open the observer: %v", err)
	}
	t.Cleanup(func() { _ = observer.Close() })
	return observer
}

// onCommit calls a function each time when SQLite starts to store a transaction. SQLite
// does not look for an interrupt after it. The commit fails when the function returns false.
func onCommit(t *testing.T, pool *sql.DB, call func() bool) {
	t.Helper()
	pool.SetMaxOpenConns(1)
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	err = conn.Raw(func(raw any) error {
		queued, ok := raw.(*queuedConn)
		if !ok {
			return fmt.Errorf("connection has type %T", raw)
		}
		hooks, ok := queued.Unwrap().(sqlitelib.HookRegisterer)
		if !ok {
			return fmt.Errorf("driver connection has type %T", queued.Unwrap())
		}
		hooks.RegisterCommitHook(func() int32 {
			if call() {
				return 0
			}
			return 1
		})
		return nil
	})
	if err = errors.Join(err, conn.Close()); err != nil {
		t.Fatalf("register the hook: %v", err)
	}
}

func twoNotes(t *testing.T) (pool, observer *sql.DB, queue writeQueue) {
	t.Helper()
	pool, queue = queuedFile(t, "1000")
	mustExec(t, pool, "INSERT INTO notes (body) VALUES ('old'), ('old')")
	return pool, observe(t, pool), queue
}

// The time of the caller ends while the disk stores the write. The write is stored, so
// the caller hears that, and can read its rows.
func TestStoredSingleWriteIsNotAFailure(t *testing.T) {
	for name, write := range singleWrites() {
		t.Run(name, func(t *testing.T) {
			if err := writeWhileItsTimeEnds(t, write); err != nil {
				t.Errorf("a stored write reports %v", err)
			}
		})
	}
}

// writeWhileItsTimeEnds returns what the caller hears, and checks that it is stored.
func writeWhileItsTimeEnds(t *testing.T, write func(context.Context, *sql.DB) error) error {
	t.Helper()
	pool, observer, queue := twoNotes(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	commits := 0
	onCommit(t, pool, func() bool {
		commits++
		cancel()
		time.Sleep(20 * time.Millisecond) // The driver notices the end.
		return true
	})
	err := write(ctx, pool)
	if commits != 1 || !changed(t, observer) {
		t.Errorf("%d commits, and stored is %v, want one stored write", commits, changed(t, observer))
	}
	requireFree(t, queue)
	return err
}

// A commit that fails is an error for every way to write, also when the time of the
// caller ends before, during or after it.
func TestFailedCommitOfASingleWriteIsAFailure(t *testing.T) {
	for name, write := range singleWrites() {
		t.Run(name, func(t *testing.T) {
			pool, observer, queue := twoNotes(t)
			commits, end := 0, func() {}
			onCommit(t, pool, func() bool { commits++; end(); return false })
			for when, arrange := range map[string]func(context.CancelFunc){
				"in time":           func(context.CancelFunc) { end = func() {} },
				"during the commit": func(cancel context.CancelFunc) { end = func() { cancel(); time.Sleep(5 * time.Millisecond) } },
				"right after it":    func(cancel context.CancelFunc) { end = func() { time.AfterFunc(20*time.Microsecond, cancel) } },
			} {
				ctx, cancel := context.WithCancel(t.Context())
				arrange(cancel)
				err := write(ctx, pool)
				cancel()
				if err == nil || changed(t, observer) {
					t.Errorf("%s: the write reports %v, and stored is %v", when, err, changed(t, observer))
				}
				requireFree(t, queue)
			}
			if commits != 3 {
				t.Errorf("%d commits, want 3", commits)
			}
		})
	}
}

// Success means stored and failure means not stored, wherever in the write the time ends,
// and also when each second commit fails. The health of a connection is one of Bloom's own writes with RETURNING.
func TestReportedSuccessIsStoredAtAnyDeadline(t *testing.T) {
	pool, _ := queuedFile(t, "1000")
	if err := Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustExec(t, pool, "INSERT INTO notes (body) VALUES ('0')")
	observer := observe(t, pool)
	observer.SetMaxOpenConns(1)
	store, err := NewConnectionHealthStore(pool, config.DriverSQLite)
	if err != nil {
		t.Fatalf("NewConnectionHealthStore: %v", err)
	}
	commits := 0
	onCommit(t, pool, func() bool { commits++; return commits%2 == 0 })
	mustExec(t, pool, "PRAGMA synchronous = OFF") // For many tries: the disk is not the subject.
	start := core.NormalizeTime(time.Now())
	at := func(try int) time.Time { return start.Add(time.Duration(try) * time.Millisecond) }
	for name, test := range map[string]struct {
		write func(context.Context, int) error
		read  string
		want  func(int) string
	}{
		"QueryRow": {
			func(ctx context.Context, try int) error {
				var id int
				return sqlitePool{pool}.QueryRowContext(ctx, "UPDATE notes SET body = $1 RETURNING id", strconv.Itoa(try)).Scan(&id)
			},
			"SELECT body FROM notes", strconv.Itoa,
		},
		"RecordConnectionCheck": {
			func(ctx context.Context, try int) error {
				_, recorded, err := store.RecordConnectionCheck(ctx, core.ConnectionCheck{
					Kind: core.ConnectionMediaServer, ID: "88000000-0000-4000-8000-000000000001", At: at(try), WrittenAt: at(try),
				})
				if err == nil && !recorded {
					err = errors.New("not recorded")
				}
				return err
			},
			"SELECT COALESCE(MAX(checked_at), '') FROM connection_health",
			func(try int) string { return formatSQLiteTime(at(try)) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			successes, failures, lost, storedFailures := 0, 0, 0, 0
			usual := time.Duration(0) // How long a write takes here. The time ends around that.
			for try := 1; try <= 30000; try++ {
				limit := time.Minute
				if try > 100 {
					limit = usual * time.Duration(50+try%100) / 100
				}
				ctx, cancel := context.WithTimeout(t.Context(), limit)
				began := time.Now()
				err := test.write(ctx, try)
				if took := time.Since(began); try <= 100 && (usual == 0 || took < usual) {
					usual = took
				}
				cancel()
				var found string
				if scanErr := observer.QueryRowContext(t.Context(), test.read).Scan(&found); scanErr != nil {
					t.Fatalf("read as the observer: %v", scanErr)
				}
				stored := found == test.want(try)
				switch {
				case err != nil && stored:
					storedFailures++
				case err != nil:
					failures++
				case stored:
					successes++
				default:
					lost++
				}
			}
			t.Logf("%d successes, %d failures, and %d failures whose write is stored", successes, failures, storedFailures)
			if storedFailures > 0 {
				t.Errorf("%d stored writes report a failure", storedFailures)
			}
			if lost > 0 {
				t.Errorf("%d writes report success and are not stored", lost)
			}
			if successes == 0 || failures == 0 {
				t.Error("without both results, this proves nothing")
			}
		})
	}
}

// leavingCaller is a driver connection whose caller leaves at a chosen moment: after a
// statement has run, or while its rows are read.
type leavingCaller struct {
	sqliteDriverConn
	leave context.CancelFunc
	reads *int
}

func (c leavingCaller) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.sqliteDriverConn.ExecContext(ctx, query, args)
	if statementKindOf(query) == statementWrites {
		c.leave()
	}
	return result, err
}

func (c leavingCaller) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.sqliteDriverConn.QueryContext(ctx, query, args)
	return leavingReader{rows, c}, err
}

type leavingReader struct {
	driver.Rows
	caller leavingCaller
}

func (r leavingReader) Next(row []driver.Value) error {
	*r.caller.reads++
	if *r.caller.reads == 3 {
		r.caller.leave()
	}
	return r.Rows.Next(row)
}

// A caller who leaves before the commit gets an error, and nothing is stored. The rows of
// a large write are not read to the end for nobody.
func TestSingleWriteOfACallerWhoLeftIsNotStored(t *testing.T) {
	pool, queue := queuedFile(t, "1000")
	mustExec(t, pool, `INSERT INTO notes (body)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1000) SELECT 'old' FROM n`)
	observer := observe(t, pool)
	for name, write := range map[string]func(context.Context, *queuedConn) error{
		"Exec": func(ctx context.Context, conn *queuedConn) error {
			_, err := conn.ExecContext(ctx, "DELETE FROM notes", nil)
			return err
		},
		"Query": func(ctx context.Context, conn *queuedConn) error {
			_, err := conn.QueryContext(ctx, "DELETE FROM notes RETURNING id", nil)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := pool.Conn(t.Context())
			if err != nil {
				t.Fatalf("Conn: %v", err)
			}
			defer func() { _ = conn.Close() }()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reads := 0
			err = conn.Raw(func(raw any) error {
				queued, ok := raw.(*queuedConn)
				if !ok {
					return fmt.Errorf("connection has type %T", raw)
				}
				real := queued.sqliteDriverConn
				queued.sqliteDriverConn = leavingCaller{real, cancel, &reads}
				defer func() { queued.sqliteDriverConn = real }()
				return write(ctx, queued)
			})
			var left int
			if scanErr := observer.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM notes").Scan(&left); scanErr != nil {
				t.Fatalf("read as the observer: %v", scanErr)
			}
			if !errors.Is(err, context.Canceled) || left != 1000 {
				t.Errorf("the write reports %v, and %d of 1000 notes are left", err, left)
			}
			if reads > 3 {
				t.Errorf("read %d rows, want none after the caller left", reads)
			}
			requireFree(t, queue)
		})
	}
}

// The rows are a list: what the caller does with them changes nothing in the database.
func TestRowsOfAWriteDoNotHoldIt(t *testing.T) {
	pool, observer, queue := twoNotes(t)
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rows, err := conn.QueryContext(ctx, "UPDATE notes SET body = 'first' RETURNING id")
	if err != nil {
		t.Fatalf("first write: %v", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		t.Fatalf("no row: %v", rows.Err())
	}
	requireFree(t, queue)

	// A second write on the same connection fails alone.
	if _, err = conn.ExecContext(t.Context(), "INSERT INTO notes (id, body) SELECT id, 'twice' FROM notes"); err == nil {
		t.Error("two notes with one ID were accepted")
	}
	// So does a transaction, which can begin although a row was not read.
	tx, err := conn.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("BeginTx after a partly read write: %v", err)
	}
	if _, err = tx.ExecContext(t.Context(), "DELETE FROM notes"); err != nil {
		t.Fatalf("write in the transaction: %v", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	cancel()
	var first int
	err = observer.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM notes WHERE body = 'first'").Scan(&first)
	if err != nil || first != 2 {
		t.Errorf("stored %d notes of the first write, %v, want 2", first, err)
	}
	requireFree(t, queue)
}

// The driver may use the memory of a value again for the next row.
func TestRowsOfAWriteKeepTheirValues(t *testing.T) {
	pool, _ := queuedFile(t, "1000")
	rows, err := pool.QueryContext(t.Context(), "INSERT INTO notes (body) VALUES (x'0102'), (NULL), (x'0304'), ('text') RETURNING body, id")
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil || !slices.Equal(columns, []string{"body", "id"}) {
		t.Errorf("columns = %v, %v", columns, err)
	}
	var found []any
	for rows.Next() {
		var body any
		var id int64
		if err := rows.Scan(&body, &id); err != nil {
			t.Fatalf("Scan: %v", err)
		}
		found = append(found, body, id)
	}
	want := []any{[]byte{1, 2}, int64(1), nil, int64(2), []byte{3, 4}, int64(3), "text", int64(4)}
	if rows.Err() != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("rows = %v, %v, want %v", found, rows.Err(), want)
	}
}

// Another program reads and so holds up the commit, until the write gives up.
func TestSingleWriteThatCannotCommitIsAFailure(t *testing.T) {
	pool, other := twoPrograms(t)
	mustExec(t, pool, "INSERT INTO notes (body) VALUES ('old'), ('old')")
	observer := observe(t, pool)
	mustExec(t, other, "BEGIN DEFERRED")
	var id int
	if err := other.QueryRowContext(t.Context(), "SELECT id FROM notes").Scan(&id); err != nil {
		t.Fatalf("read as the other program: %v", err)
	}
	for name, write := range singleWrites() {
		if err := write(t.Context(), pool); !errors.Is(err, core.ErrDatabaseBusy) {
			t.Errorf("%s reports %v, want ErrDatabaseBusy", name, err)
		}
		if changed(t, observer) {
			t.Fatalf("%s reports a failure and is stored", name)
		}
	}
	mustExec(t, other, "ROLLBACK")
	for name, write := range singleWrites() {
		if err := write(t.Context(), pool); err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s after the other program ended: %v", name, err)
		}
	}
}

// A long DELETE ends soon after its deadline. What it had deleted comes back.
func TestLongDeleteStopsAtItsDeadline(t *testing.T) {
	pool, observer, queue := twoNotes(t)
	mustExec(t, pool, "CREATE TABLE gone (id INTEGER)")
	mustExec(t, pool, `CREATE TRIGGER slow AFTER DELETE ON notes WHEN OLD.id = 2 BEGIN
		INSERT INTO gone WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1000000000000) SELECT max(i) FROM n;
	END`)
	for name, write := range singleWrites() {
		if name[:6] != "DELETE" {
			continue
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		started := time.Now()
		err := write(ctx, pool)
		cancel()
		if took := time.Since(started); took > 30*time.Second {
			t.Errorf("%s stopped after %s", name, took)
		}
		if !errors.Is(err, context.DeadlineExceeded) || changed(t, observer) {
			t.Errorf("%s reports %v, and stored is %v", name, err, changed(t, observer))
		}
		requireFree(t, queue)
	}
}

// Queries on a plain pool can report a stored write with RETURNING as failed. So only
// those of a transaction, which a variable tx or conn holds, come straight from sqlite.New.
func TestEachPoolOfQueriesIsASqlitePool(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("find the sources: %v", err)
	}
	found := 0
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") || source == "sqlite_pool.go" {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), source, nil, 0)
		if err != nil {
			t.Fatalf("read a source: %v", err)
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || types.ExprString(call.Fun) != "sqlite.New" {
				return true
			}
			found++
			if argument := types.ExprString(call.Args[0]); argument != "tx" && argument != "conn" {
				t.Errorf("%s calls sqlite.New(%s), want sqliteQueries for a pool", source, argument)
			}
			return true
		})
	}
	if found == 0 {
		t.Error("no source calls sqlite.New, so this proves nothing")
	}
}
