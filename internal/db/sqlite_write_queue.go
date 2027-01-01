package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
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
	if err := ctx.Err(); err != nil {
		return err
	}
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
		return nil, err
	}
	conn, ok := opened.(sqliteDriverConn)
	if !ok {
		return nil, errors.Join(fmt.Errorf("SQLite connection has type %T", opened), opened.Close())
	}
	limit, err := busyTimeout(ctx, conn)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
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

	hasTurn bool
	inTx    bool
	reading bool // The rows of a write are open, and SQLite keeps the lock for them.
}

// Unwrap returns the connection of the driver, as the driver asks wrappers to do.
func (c *queuedConn) Unwrap() driver.Conn { return c.sqliteDriverConn }

// start waits for a turn when the statement needs one.
func (c *queuedConn) start(ctx context.Context, kind statementKind) error {
	if c.hasTurn || kind == statementReads || kind == statementEnds {
		return nil
	}
	if err := c.queue.enter(ctx, c.limit); err != nil {
		return err
	}
	c.hasTurn = true
	return nil
}

// finish follows the transaction, and gives the turn back when none is open. After
// a failed end the transaction counts as open, until IsValid and Close end it.
func (c *queuedConn) finish(kind statementKind, err error) error {
	waited := c.hasTurn && !c.inTx
	if err == nil && (kind == statementBegins || kind == statementEnds) {
		c.inTx = kind == statementBegins
	}
	c.release()
	return lockError(err, waited)
}

func (c *queuedConn) release() {
	if c.hasTurn && !c.inTx && !c.reading {
		c.hasTurn = false
		c.queue.leave()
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
) (rows driver.Rows, err error) {
	if err = c.start(ctx, kind); err != nil {
		return nil, err
	}
	defer func() { err = c.finish(kind, err) }()
	rows, err = run()
	if err == nil && c.hasTurn && !c.inTx {
		c.reading = true
		rows = &turnRows{Rows: rows, conn: c}
	}
	return rows, err
}

// turnRows keeps the turn of a write until its rows are closed.
type turnRows struct {
	driver.Rows
	conn *queuedConn
}

// Close ends the write and gives the turn back.
func (r *turnRows) Close() error {
	err := r.Rows.Close()
	r.conn.reading = false
	r.conn.release()
	return err
}

// BeginTx starts a transaction. One that is not read-only takes the write lock
// at once, so it waits for its turn first.
func (c *queuedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (tx driver.Tx, err error) {
	if !opts.ReadOnly {
		if err = c.start(ctx, statementBegins); err != nil {
			return nil, err
		}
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
	t.conn.inTx = false
	t.conn.release()
	return lockError(err, false)
}

func (t *queuedTx) Rollback() error { return t.conn.finish(statementEnds, t.tx.Rollback()) }

// PrepareContext prepares a statement whose writes wait for their turn.
func (c *queuedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	prepared, err := c.sqliteDriverConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, lockError(err, false)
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

// IsValid keeps a connection out of the pool when its transaction is still open,
// for example after a panic. The pool then closes it, which frees the lock.
func (c *queuedConn) IsValid() bool {
	return !c.hasTurn && !c.inTx && c.sqliteDriverConn.IsValid()
}

// Close closes the connection, which ends its transaction, and gives the turn back.
func (c *queuedConn) Close() error {
	err := c.sqliteDriverConn.Close()
	c.inTx, c.reading = false, false
	c.release()
	return err
}

// lockError marks an error that only says that the database was locked for too
// long. A write that had its turn and ran out of time waited for the lock of
// another program, because no other write of Bloom can hold it.
func lockError(err error, waited bool) error {
	var failure *sqlitelib.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &failure) && failure.Code()&0xff == sqlite3.SQLITE_BUSY:
		return fmt.Errorf("%w: another program kept the database file locked: %w", core.ErrDatabaseBusy, err)
	case waited && errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: the write lock was not free in time: %w", core.ErrDatabaseBusy, err)
	default:
		return err
	}
}

// poolError marks a deadline that ended before SQLite answered. Writes that wait
// keep their connections, so a long lock also lets others wait for a connection,
// which the queue cannot see. Errors of PostgreSQL stay as they are.
func poolError(pool *sql.DB, err error) error {
	if _, ok := pool.Driver().(*sqlitelib.Driver); !ok {
		return err
	}
	return sqliteDeadlineError(err)
}

func sqliteDeadlineError(err error) error {
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, core.ErrDatabaseBusy) {
		return err
	}
	return fmt.Errorf("%w: no connection was free, or the statement did not end, in time: %w", core.ErrDatabaseBusy, err)
}
