package db

import (
	"bytes"
	"context"
	"database/sql/driver"
	"errors"
	"io"
)

// writeInTurn runs one statement in its turn. A single write, outside a transaction,
// gets a transaction of its own. Otherwise it would commit by itself under the deadline
// of the caller: SQLite cannot stop a commit that is already writing to the disk, and
// the driver then reports the deadline for a write that is stored. So the statement ends
// with the time of the caller, and the commit does not. It waits only for the disk, and
// for a lock of another program at most the busy timeout. finish rolls back a failure.
func writeInTurn[T any](ctx context.Context, c *queuedConn, kind statementKind, run func() (T, error)) (T, error) {
	return inTurn(ctx, c, kind, func() (result T, err error) {
		single := kind == statementWrites && !c.inTx
		if single {
			_, err = c.sqliteDriverConn.ExecContext(ctx, "BEGIN IMMEDIATE", nil)
		}
		if err == nil {
			result, err = run()
		}
		if single && err == nil {
			err = ctx.Err() // Store nothing for a caller who left.
		}
		if single && err == nil {
			_, err = c.sqliteDriverConn.ExecContext(context.Background(), "COMMIT", nil)
		}
		if err != nil {
			c.unchecked = c.unchecked || single
			return *new(T), err
		}
		return result, nil
	})
}

// queryInTurn runs a query. One that writes ends before the caller gets its rows, which
// are then a list in memory. So rows never belong to an open write, and a caller that
// gets a row without an error knows that the write is stored. Each of Bloom's writes with
// RETURNING changes at most one row; one that changes many would need a limit.
//
// One case is left, and it cannot be excluded here: the time of the caller ends during
// the commit, or after it and before Scan has read the list. database/sql can then close
// the list, and the caller hears of the deadline although the write is stored. With short
// deadlines on purpose, that was 18 of 60,000 writes. Success for a write that is not
// stored cannot happen.
func queryInTurn(
	ctx context.Context, c *queuedConn, kind statementKind, run func() (driver.Rows, error),
) (driver.Rows, error) {
	if kind != statementReads {
		return writeInTurn(ctx, c, kind, func() (driver.Rows, error) { return readAll(ctx, run) })
	}
	return inTurn(ctx, c, kind, func() (driver.Rows, error) {
		rows, err := run()
		if err != nil {
			return nil, err
		}
		return readRows{rows}, nil
	})
}

// readRows are the rows of a statement that reads. Bloom does not ask for column types,
// so the methods for them are not passed on.
type readRows struct{ driver.Rows }

// Next reads a row, which can find the database busy.
func (r readRows) Next(row []driver.Value) error { return busyError(r.Rows.Next(row)) }

// Close ends the statement.
func (r readRows) Close() error { return busyError(r.Rows.Close()) }

// rowList has the rows of a statement that has ended.
type rowList struct {
	columns []string
	rows    [][]driver.Value
}

// readAll runs a statement to its end and closes it. It stops when the caller leaves.
func readAll(ctx context.Context, run func() (driver.Rows, error)) (driver.Rows, error) {
	rows, err := run()
	if err != nil {
		return nil, err
	}
	list := &rowList{columns: rows.Columns()}
	for err == nil {
		row := make([]driver.Value, len(list.columns))
		if err = rows.Next(row); err == nil {
			list.rows = append(list.rows, cloneBytes(row))
			err = ctx.Err()
		}
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if err = errors.Join(err, rows.Close()); err != nil {
		return nil, err
	}
	return list, nil
}

// cloneBytes copies what the driver may use again for the next row.
func cloneBytes(row []driver.Value) []driver.Value {
	for i, value := range row {
		if value, ok := value.([]byte); ok {
			row[i] = bytes.Clone(value)
		}
	}
	return row
}

func (l *rowList) Columns() []string { return l.columns }

func (l *rowList) Close() error { return nil }

func (l *rowList) Next(row []driver.Value) error {
	if len(l.rows) == 0 {
		return io.EOF
	}
	copy(row, l.rows[0])
	l.rows = l.rows[1:]
	return nil
}
