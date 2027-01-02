package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// The limits of one statement. SQLite takes at most 32,766 parameters.
const (
	restoreBatchValues = 30_000
	restoreBatchBytes  = 4 << 20
)

// recordLoader adds records in statements with many of them. Each statement is a
// transaction of its own, because nobody else sees the place where they go.
type recordLoader struct {
	pool    *sql.DB
	driver  config.Driver
	columns string

	table core.BackupTable
	types []string
	// added counts the records of each table.
	added map[string]int64
	batch []any
	bytes int
}

func (l *recordLoader) add(ctx context.Context, table core.BackupTable, values []any) error {
	if table.Name != l.table.Name {
		if err := l.begin(ctx, table); err != nil {
			return err
		}
	}
	if len(l.batch)+len(values) > restoreBatchValues || l.bytes > restoreBatchBytes {
		if err := l.flush(ctx); err != nil {
			return err
		}
	}
	l.added[table.Name]++
	for index, value := range values {
		stored, err := l.storedValue(index, value)
		if err != nil {
			return fmt.Errorf("table %s, column %s, %s: %w", table.Name, table.Columns[index].Name, l.recordName(values), err)
		}
		switch typed := stored.(type) {
		case string:
			l.bytes += len(typed)
		case []byte:
			l.bytes += len(typed)
		}
		l.batch = append(l.batch, stored)
	}
	return nil
}

// recordName names a record for a person. Only an ID can be in a message: the first
// column of a session is its token.
func (l *recordLoader) recordName(values []any) string {
	if l.table.Columns[0].Name == "id" {
		return fmt.Sprintf("record %d with the id %q", l.added[l.table.Name], fmt.Sprint(values[0]))
	}
	return fmt.Sprintf("record %d", l.added[l.table.Name])
}

// begin ends the statement of the table before, and reads the types of this one.
func (l *recordLoader) begin(ctx context.Context, table core.BackupTable) error {
	if err := l.flush(ctx); err != nil {
		return err
	}
	pairs, err := queryPairs(ctx, l.pool, l.columns, table.Name)
	if err != nil {
		return fmt.Errorf("read the columns of %s: %w", table.Name, err)
	}
	types := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		types[pair[0]] = pair[1]
	}
	l.table, l.types = table, make([]string, 0, len(table.Columns))
	for _, column := range table.Columns {
		l.types = append(l.types, types[column.Name])
	}
	return nil
}

func (l *recordLoader) flush(ctx context.Context) error {
	if len(l.batch) == 0 {
		return nil
	}
	if _, err := l.pool.ExecContext(ctx, l.statement(), l.batch...); err != nil {
		return fmt.Errorf("add records to %s: %w", l.table.Name, err)
	}
	clear(l.batch)
	l.batch, l.bytes = l.batch[:0], 0
	return nil
}

func (l *recordLoader) statement() string {
	var sql strings.Builder
	sql.WriteString("INSERT INTO " + quoteIdentifier(l.table.Name) + " (")
	for index, column := range l.table.Columns {
		if index > 0 {
			sql.WriteString(", ")
		}
		sql.WriteString(quoteIdentifier(column.Name))
	}
	sql.WriteString(") VALUES ")
	for index := range l.batch {
		switch {
		case index == 0:
			sql.WriteString("(")
		case index%len(l.types) == 0:
			sql.WriteString("), (")
		default:
			sql.WriteString(", ")
		}
		if l.driver == config.DriverPostgres {
			_, _ = fmt.Fprintf(&sql, "$%d", index+1) // A builder returns no error.
		} else {
			sql.WriteString("?")
		}
	}
	sql.WriteString(")")
	return sql.String()
}

// storedValue is the opposite of backupValue.
func (l *recordLoader) storedValue(index int, value any) (any, error) {
	switch typed := value.(type) {
	case string:
		if sqliteSessionExpiry(l.driver, l.table.Name, l.table.Columns[index].Name) {
			at, err := restoredTime(typed)
			return at.UnixMicro(), err
		}
		if l.types[index] == "timestamp with time zone" {
			return restoredTime(typed)
		}
		if l.driver == config.DriverPostgres && (strings.ContainsRune(typed, 0) || !utf8.ValidString(typed)) {
			return nil, core.ErrRestoreText
		}
	case int64:
		if l.types[index] == "boolean" {
			if typed != 0 && typed != 1 {
				return nil, fmt.Errorf("%w: %d is no truth value", core.ErrRestoreDamaged, typed)
			}
			return typed == 1, nil
		}
	}
	return value, nil
}

// restoredTime reads a time as a backup has it. The error does not repeat the text: a
// damaged file can have anything there.
func restoredTime(text string) (time.Time, error) {
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: this is no time", core.ErrRestoreDamaged)
	}
	return at, nil
}
