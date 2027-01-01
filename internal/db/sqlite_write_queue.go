package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"

	sqlitelib "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/BonzTM/bloom/internal/core"
)

// SQLite has one writer at a time and no queue for it. A connection that finds
// the lock taken sleeps and tries again, after a while only every 100 ms, so a
// writer that comes later often gets the lock first. Under constant writes one
// writer can lose until its time is over.
//
// The types in this file therefore sit between database/sql and the driver,
// where no write can go around them. Each write waits for its turn in the order
// of arrival before it asks SQLite for the lock, and keeps the turn until SQLite
// has released the lock. Reads and read-only transactions never wait here.

// writeQueue hands out one turn to write. A full channel serves blocked senders
// in the order of arrival, and a sender that gives up leaves at once.
type writeQueue chan struct{}

func newWriteQueue() writeQueue { return make(writeQueue, 1) }

// enter waits for a turn, at most for the limit.
func (q writeQueue) enter(ctx context.Context, limit time.Duration) error {
	select {
	case q <- struct{}{}:
		return nil
	default:
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case q <- struct{}{}:
		return nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return ctx.Err()
		}
		return fmt.Errorf("%w: other writes of Bloom did not end in time: %w", core.ErrDatabaseBusy, ctx.Err())
	case <-timer.C:
		return fmt.Errorf("%w: other writes of Bloom did not end within %s", core.ErrDatabaseBusy, limit)
	}
}

func (q writeQueue) leave() { <-q }

// queuedConnector opens connections that share one write queue.
type queuedConnector struct {
	driver.Connector
	queue writeQueue
}

func newQueuedConnector(dsn string) (driver.Connector, error) {
	connector, err := sqlitelib.NewConnector(dsn)
	if err != nil {
		return nil, fmt.Errorf("read the SQLite address: %w", err)
	}
	return &queuedConnector{Connector: connector, queue: newWriteQueue()}, nil
}

// Connect opens a connection whose writes stand in the queue.
func (c *queuedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	opened, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, busyError(err)
	}
	conn, ok := opened.(sqliteDriverConn)
	if !ok {
		return nil, errors.Join(fmt.Errorf("SQLite connection has type %T", opened), opened.Close())
	}
	limit, err := busyTimeout(ctx, conn)
	if err != nil {
		return nil, busyError(errors.Join(err, conn.Close()))
	}
	return &queuedConn{sqliteDriverConn: conn, queue: c.queue, limit: limit}, nil
}

// busyTimeout reads how long the operator lets a write wait for the lock.
func busyTimeout(ctx context.Context, conn driver.QueryerContext) (time.Duration, error) {
	rows, err := conn.QueryContext(ctx, "PRAGMA busy_timeout", nil)
	if err != nil {
		return 0, fmt.Errorf("read SQLite busy timeout: %w", err)
	}
	value := make([]driver.Value, 1)
	if err := errors.Join(rows.Next(value), rows.Close()); err != nil {
		return 0, fmt.Errorf("read SQLite busy timeout: %w", err)
	}
	milliseconds, ok := value[0].(int64)
	if !ok {
		return 0, fmt.Errorf("SQLite busy timeout has type %T", value[0])
	}
	return time.Duration(milliseconds) * time.Millisecond, nil
}

// sqliteDriverConn lists what database/sql uses of a driver connection. A
// wrapper that hides one of them loses cancellation or validation.
type sqliteDriverConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

// queuedConn is one connection. database/sql never uses it from two goroutines
// at once, so its fields need no lock.
type queuedConn struct {
	sqliteDriverConn
	queue writeQueue
	limit time.Duration

	hasTurn    bool
	inTx       bool
	openWrites int  // SQLite keeps the lock while the rows of a write are open.
	unchecked  bool // A statement may have opened a transaction.
	broken     bool // Nobody knows whether a transaction is open.
}

// Unwrap returns the connection of the driver, as the driver asks wrappers to do.
func (c *queuedConn) Unwrap() driver.Conn { return c.sqliteDriverConn }

// start waits for a turn when the statement needs one. A caller that comes after its
// deadline gets only that error, because the database is not the cause.
func (c *queuedConn) start(ctx context.Context, kind statementKind) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.hasTurn || kind == statementReads || kind == statementEnds {
		return nil
	}
	if err := c.queue.enter(ctx, c.limit); err != nil {
		return err
	}
	c.hasTurn = true
	return nil
}

// finish follows the transaction, and gives the turn back when nothing that took
// it is open. After a failed end the transaction counts as open, until IsValid and
// Close end it.
func (c *queuedConn) finish(kind statementKind, err error) error {
	switch {
	case err == nil && kind == statementBegins:
		c.inTx = true
	case err == nil && kind == statementEnds:
		c.inTx, c.unchecked = false, false
	case kind == statementBegins || kind == statementUnknown:
		c.unchecked = true
	}
	err = c.endLeftTransaction(err)
	c.release()
	return busyError(err)
}

func (c *queuedConn) release() {
	if c.hasTurn && !c.inTx && c.openWrites == 0 && !c.broken {
		c.hasTurn = false
		c.queue.leave()
	}
}

var errTransactionLeftOpen = errors.New("the statement left a transaction open, which was rolled back; use BeginTx")

// endLeftTransaction rolls back what a statement opened without being known to do
// so. SQLite refuses a ROLLBACK when no transaction is open, which is the usual case.
func (c *queuedConn) endLeftTransaction(err error) error {
	if !c.unchecked || c.inTx || c.openWrites > 0 {
		return err
	}
	c.unchecked = false
	_, rollbackErr := c.sqliteDriverConn.ExecContext(context.Background(), "ROLLBACK", nil)
	var failure *sqlitelib.Error
	switch {
	case rollbackErr == nil && err == nil:
		return errTransactionLeftOpen
	case rollbackErr == nil:
		return err
	case errors.As(rollbackErr, &failure) && strings.Contains(failure.Error(), "no transaction is active"):
		return err
	default:
		c.broken = true
		return errors.Join(err, fmt.Errorf("look for an open transaction: %w", rollbackErr))
	}
}

// ExecContext runs a statement in its turn.
func (c *queuedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return execInTurn(ctx, c, statementKindOf(query), func() (driver.Result, error) {
		return c.sqliteDriverConn.ExecContext(ctx, query, args)
	})
}

// QueryContext runs a query, and a write with RETURNING in its turn.
func (c *queuedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return queryInTurn(ctx, c, statementKindOf(query), func() (driver.Rows, error) {
		return c.sqliteDriverConn.QueryContext(ctx, query, args)
	})
}

func execInTurn(
	ctx context.Context, c *queuedConn, kind statementKind, run func() (driver.Result, error),
) (result driver.Result, err error) {
	if err = c.start(ctx, kind); err != nil {
		return nil, err
	}
	defer func() { err = c.finish(kind, err) }()
	return run()
}

func queryInTurn(
	ctx context.Context, c *queuedConn, kind statementKind, run func() (driver.Rows, error),
) (driver.Rows, error) {
	if err := c.start(ctx, kind); err != nil {
		return nil, err
	}
	keepsTurn := kind != statementReads && !c.inTx
	if keepsTurn {
		c.openWrites++
	}
	rows := &queuedRows{conn: c, kind: kind, keepsTurn: keepsTurn}
	inner, err := run()
	if err != nil {
		rows.endTurn()
		return nil, c.finish(kind, err)
	}
	rows.Rows = inner
	return rows, nil
}

// queuedRows are the rows of one statement. Those of a write keep its turn until
// they are closed, because SQLite keeps the lock for them. Bloom does not ask for
// column types, so the methods for them are not passed on.
type queuedRows struct {
	driver.Rows
	conn      *queuedConn
	kind      statementKind
	keepsTurn bool
	closed    bool
}

func (r *queuedRows) endTurn() {
	if r.keepsTurn {
		r.keepsTurn = false
		r.conn.openWrites--
	}
}

// Next reads a row. The last one of a write commits it, which can wait for a lock.
func (r *queuedRows) Next(row []driver.Value) error { return busyError(r.Rows.Next(row)) }

// Close ends the statement, and the turn that it took.
func (r *queuedRows) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	err := r.Rows.Close()
	r.endTurn()
	return r.conn.finish(r.kind, err)
}

// BeginTx starts a transaction. One that is not read-only takes the write lock
// at once, so it waits for its turn first.
func (c *queuedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (tx driver.Tx, err error) {
	kind := statementBegins
	if opts.ReadOnly {
		kind = statementReads
	}
	if err = c.start(ctx, kind); err != nil {
		return nil, err
	}
	defer func() { err = c.finish(statementBegins, err) }()
	tx, err = c.sqliteDriverConn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &queuedTx{tx: tx, conn: c}, nil
}

// Begin implements driver.Conn. database/sql calls BeginTx instead.
func (c *queuedConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

type queuedTx struct {
	tx   driver.Tx
	conn *queuedConn
}

// Commit ends the transaction. The driver rolls it back when the commit fails.
func (t *queuedTx) Commit() error {
	err := t.tx.Commit()
	t.conn.inTx, t.conn.unchecked = false, err != nil
	err = t.conn.endLeftTransaction(err)
	t.conn.release()
	return busyError(err)
}

func (t *queuedTx) Rollback() error { return t.conn.finish(statementEnds, t.tx.Rollback()) }

// PrepareContext prepares a statement whose writes wait for their turn.
func (c *queuedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	prepared, err := c.sqliteDriverConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, busyError(err)
	}
	stmt, ok := prepared.(sqliteDriverStmt)
	if !ok {
		return nil, errors.Join(fmt.Errorf("SQLite statement has type %T", prepared), prepared.Close())
	}
	return &queuedStmt{sqliteDriverStmt: stmt, conn: c, kind: statementKindOf(query)}, nil
}

// Prepare implements driver.Conn. database/sql calls PrepareContext instead.
func (c *queuedConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

type sqliteDriverStmt interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

type queuedStmt struct {
	sqliteDriverStmt
	conn *queuedConn
	kind statementKind
}

// ExecContext runs the prepared statement in its turn.
func (s *queuedStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return execInTurn(ctx, s.conn, s.kind, func() (driver.Result, error) { return s.sqliteDriverStmt.ExecContext(ctx, args) })
}

// QueryContext runs the prepared query, and a write with RETURNING in its turn.
func (s *queuedStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return queryInTurn(ctx, s.conn, s.kind, func() (driver.Rows, error) { return s.sqliteDriverStmt.QueryContext(ctx, args) })
}

// Ping asks SQLite for an answer.
func (c *queuedConn) Ping(ctx context.Context) error { return busyError(c.sqliteDriverConn.Ping(ctx)) }

// IsValid keeps a connection out of the pool when its transaction is still open,
// for example after a panic. The pool then closes it, which frees the lock.
func (c *queuedConn) IsValid() bool {
	return !c.hasTurn && !c.inTx && !c.broken && c.sqliteDriverConn.IsValid()
}

// Close closes the connection, which ends its transaction, and gives the turn back.
func (c *queuedConn) Close() error {
	err := c.sqliteDriverConn.Close()
	c.inTx, c.openWrites, c.broken = false, 0, false
	c.release()
	return err
}

// busyError is the one place that decides whether an error of SQLite is temporary.
// Every error of the driver passes here. SQLITE_BUSY says that a lock was in the way.
// A deadline says only that the time was over: the statement may have waited for a
// lock, or have been slow.
func busyError(err error) error {
	var failure *sqlitelib.Error
	switch {
	case err == nil || errors.Is(err, core.ErrDatabaseBusy):
		return err
	case errors.As(err, &failure) && failure.Code()&0xff == sqlite3.SQLITE_BUSY:
		return fmt.Errorf("%w: another connection kept the database file locked: %w", core.ErrDatabaseBusy, err)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: it did not finish in time: %w", core.ErrDatabaseBusy, err)
	default:
		return err
	}
}

// poolError marks a deadline that ended before the driver saw the statement, which
// happens when no connection was free. Writes that wait keep their connections, so
// a long lock leads to this too. Errors of PostgreSQL stay as they are.
func poolError(pool *sql.DB, err error) error {
	if _, ok := pool.Driver().(*sqlitelib.Driver); !ok {
		return err
	}
	return busyError(err)
}
