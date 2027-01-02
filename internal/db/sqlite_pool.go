package db

import (
	"context"
	"database/sql"
	"sync/atomic"
	"time"

	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// sqliteQueries returns the queries on a pool. Use it for each pool, and sqlite.New
// only for a transaction, which decides with its commit whether a write is stored.
func sqliteQueries(pool *sql.DB) *sqlite.Queries { return sqlite.New(sqlitePool{pool}) }

// sqlitePool is a pool whose single writes with RETURNING never report a stored write
// as failed. Exec does not need that: database/sql returns its result as it is.
type sqlitePool struct{ *sql.DB }

// ExecContext runs a statement without rows.
func (p sqlitePool) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return p.DB.ExecContext(inTime(ctx), query, args...)
}

// QueryContext runs a query that can return many rows.
func (p sqlitePool) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return p.DB.QueryContext(untilStored(ctx, query), query, args...)
}

// QueryRowContext runs a query that returns at most one row.
func (p sqlitePool) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return p.DB.QueryRowContext(untilStored(ctx, query), query, args...)
}

// untilStored returns a context for one statement. For a write, it ends with the time of
// the caller only until the write is stored. The wait for a connection, the turn and the
// statement keep their limit, and the finished rows stay readable.
func untilStored(ctx context.Context, query string) context.Context {
	ctx = inTime(ctx)
	if statementKindOf(query) == statementReads {
		return ctx
	}
	return &storedContext{Context: ctx}
}

// storedContext stops to end when the write is stored. database/sql asks for Done when
// the driver has returned the rows, and watches a context without one not at all.
type storedContext struct {
	context.Context
	stored atomic.Bool
}

// markStored records that the commit of a single write has succeeded.
func markStored(ctx context.Context, err error) {
	if single, ok := ctx.(*storedContext); ok && err == nil {
		single.stored.Store(true)
	}
}

func (c *storedContext) Deadline() (time.Time, bool) {
	if c.stored.Load() {
		return time.Time{}, false
	}
	return c.Context.Deadline()
}

func (c *storedContext) Done() <-chan struct{} {
	if c.stored.Load() {
		return nil
	}
	return c.Context.Done()
}

func (c *storedContext) Err() error {
	if c.stored.Load() {
		return nil
	}
	return c.Context.Err()
}
