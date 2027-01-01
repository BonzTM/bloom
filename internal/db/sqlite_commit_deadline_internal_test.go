package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"testing"
)

// slowDisk ends the time of the caller while a commit writes to the disk. SQLite
// cannot stop then, and the driver reports the end of the time for a stored commit.
type slowDisk struct {
	driver.Connector
	timeIsOver context.CancelFunc
}

func (d slowDisk) Connect(ctx context.Context) (driver.Conn, error) {
	opened, err := d.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	conn, ok := opened.(sqliteDriverConn)
	if !ok {
		return nil, errors.Join(fmt.Errorf("connection has type %T", opened), opened.Close())
	}
	return slowDiskConn{conn, d.timeIsOver}, nil
}

type slowDiskConn struct {
	sqliteDriverConn
	timeIsOver context.CancelFunc
}

func (c slowDiskConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.sqliteDriverConn.ExecContext(context.WithoutCancel(ctx), query, args)
	if query == "COMMIT" {
		c.timeIsOver()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return result, err
}

// A caller that hears of a failure tries again, and the audit stream records one. So
// a stored transaction must never look like a failed one.
func TestStoredCommitIsNotAFailure(t *testing.T) {
	pool, queue := queuedFile(t, "200")
	var path string
	if err := pool.QueryRowContext(t.Context(), "SELECT file FROM pragma_database_list").Scan(&path); err != nil {
		t.Fatalf("find the file: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	connector, err := newQueuedConnector("file:" + path + "?_pragma=busy_timeout(200)")
	if err != nil {
		t.Fatalf("newQueuedConnector: %v", err)
	}
	slow, ok := connector.(*queuedConnector)
	if !ok {
		t.Fatalf("connector has type %T", connector)
	}
	slow.Connector, slow.queue = slowDisk{slow.Connector, cancel}, queue
	slowPool := sql.OpenDB(slow)
	t.Cleanup(func() { _ = slowPool.Close() })

	err = withSQLiteWriteTransaction(ctx, slowPool, func(conn *sql.Conn) error {
		return insertNote(ctx, conn)
	})
	requireRows(t, pool, 1)
	requireFree(t, queue)
	if err != nil {
		t.Fatalf("a stored transaction reports %v", err)
	}

	// The control: when the time is over before the commit, nothing is stored.
	ctx, cancel = context.WithCancel(t.Context())
	err = withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
		defer cancel()
		return insertNote(ctx, conn)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a transaction that ran out of time reports %v, want context.Canceled", err)
	}
	requireRows(t, pool, 1)
	requireFree(t, queue)
}

func insertNote(ctx context.Context, conn *sql.Conn) error {
	_, err := conn.ExecContext(ctx, "INSERT INTO notes (body) VALUES ('a')")
	return err
}
