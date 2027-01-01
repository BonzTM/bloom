// Package records compares every record of a database at two moments, without any
// knowledge of Bloom's tables. A check names the differences that it expects.
package records

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // The "pgx" driver.
	_ "modernc.org/sqlite"             // The "sqlite" driver.
)

// Row has the value of each column as an SQL literal, so NULL differs from 'NULL'.
type Row map[string]string

// Table has the rows of one table by their primary key.
type Table struct {
	Columns []string
	Key     []string // The columns of the primary key.
	Rows    map[string]Row
}

// Snapshot is every table of a database.
type Snapshot map[string]Table

// dialect has the questions that the two databases answer differently.
type dialect struct {
	driver, tables, columns, key, literal string
	// unchecked lets one connection write rows in any order, and checked ends that.
	unchecked, checked string
}

var dialects = map[string]dialect{
	"sqlite": {
		driver:  "sqlite",
		tables:  `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`,
		columns: `SELECT name FROM pragma_table_info($1) ORDER BY cid`,
		key:     `SELECT name FROM pragma_table_info($1) WHERE pk > 0 ORDER BY pk`,
		literal: `quote(%s)`, unchecked: `PRAGMA foreign_keys = OFF`, checked: `PRAGMA foreign_keys = ON`,
	},
	"postgres": {
		driver: "pgx",
		tables: `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`,
		columns: `SELECT column_name FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = $1 ORDER BY ordinal_position`,
		key: `SELECT a.attname FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
			WHERE i.indisprimary AND i.indrelid = ('public.' || quote_ident($1))::regclass ORDER BY a.attnum`,
		literal: `quote_nullable(%s::text)`, unchecked: `SET session_replication_role = replica`, checked: `RESET session_replication_role`,
	},
}

// Database is an open database that is read or changed more than once. It remembers
// the columns of each table, so the schema must stay the same.
type Database struct {
	dialect dialect
	pool    *sql.DB
	known   Snapshot
}

// Open opens a "sqlite" or "postgres" database.
func Open(engine, dsn string) (*Database, error) {
	d, ok := dialects[engine]
	if !ok {
		return nil, fmt.Errorf("unknown database %q", engine)
	}
	pool, err := sql.Open(d.driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	return &Database{dialect: d, pool: pool}, nil
}

// Close closes the database.
func (b *Database) Close() error { return b.pool.Close() }

// Read takes one snapshot of a "sqlite" or "postgres" database.
func Read(ctx context.Context, engine, dsn string) (_ Snapshot, err error) {
	database, err := Open(engine, dsn)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, database.Close()) }()
	return database.Read(ctx)
}

// Read takes a snapshot in one transaction.
func (b *Database) Read(ctx context.Context) (_ Snapshot, err error) {
	tx, err := b.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin the snapshot: %w", err)
	}
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	if b.known == nil {
		if b.known, err = b.dialect.catalog(ctx, tx); err != nil {
			return nil, err
		}
	}
	snapshot := make(Snapshot, len(b.known))
	for name, empty := range b.known {
		if snapshot[name], err = b.dialect.read(ctx, tx, name, empty); err != nil {
			return nil, fmt.Errorf("table %s: %w", name, err)
		}
	}
	return snapshot, nil
}

// Exec changes the database while Bloom is stopped, or in a record that Bloom does
// not write at that moment. Only a check that cannot wait for the clock needs it.
func Exec(ctx context.Context, engine, dsn, statement string) (_ int64, err error) {
	d, ok := dialects[engine]
	if !ok {
		return 0, fmt.Errorf("unknown database %q", engine)
	}
	pool, err := sql.Open(d.driver, dsn)
	if err != nil {
		return 0, fmt.Errorf("open the database: %w", err)
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	result, err := pool.ExecContext(ctx, statement)
	if err != nil {
		return 0, fmt.Errorf("change the database: %w", err)
	}
	return result.RowsAffected()
}

// Undo takes differences back, so that the database has the records of the earlier
// snapshot again, also while Bloom runs. It is the exact opposite of what Compare
// found, and touches no other row.
func (b *Database) Undo(ctx context.Context, before Snapshot, found []Difference) (err error) {
	statements, err := undoStatements(before, found)
	if err != nil || len(statements) == 0 {
		return err
	}
	connection, err := b.pool.Conn(ctx) // The settings below belong to one connection.
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { err = errors.Join(err, connection.Close()) }()
	if _, err = connection.ExecContext(ctx, b.dialect.unchecked); err != nil {
		return fmt.Errorf("turn the reference checks off: %w", err)
	}
	defer func() {
		_, resetErr := connection.ExecContext(ctx, b.dialect.checked)
		err = errors.Join(err, resetErr)
	}()
	tx, err := connection.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	for _, statement := range statements {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return errors.Join(fmt.Errorf("undo a change: %w", err), tx.Rollback())
		}
	}
	return tx.Commit()
}

// undoStatements removes what is new before it writes the rest, because both can
// have the same unique value.
func undoStatements(before Snapshot, found []Difference) ([]string, error) {
	var removals, rest []string
	for _, d := range found {
		name, where := quoteName(d.Table), func(row Row) string {
			parts := make([]string, 0, len(before[d.Table].Key))
			for _, column := range before[d.Table].Key {
				parts = append(parts, quoteName(column)+" = "+row[column])
			}
			return " WHERE " + strings.Join(parts, " AND ")
		}
		switch d.What {
		case NewRow:
			removals = append(removals, "DELETE FROM "+name+where(d.After))
		case LostRow:
			columns, values := make([]string, 0, len(d.Before)), make([]string, 0, len(d.Before))
			for _, column := range before[d.Table].Columns {
				columns, values = append(columns, quoteName(column)), append(values, d.Before[column])
			}
			rest = append(rest, "INSERT INTO "+name+" ("+strings.Join(columns, ", ")+") VALUES ("+strings.Join(values, ", ")+")")
		case Changed:
			rest = append(rest, "UPDATE "+name+" SET "+quoteName(d.Column)+" = "+d.Before[d.Column]+where(d.Before))
		default:
			return nil, fmt.Errorf("cannot undo: %s", d)
		}
	}
	return append(removals, rest...), nil
}

// WaitUnused returns when no other connection to the database is open. PostgreSQL
// can end the last transaction of a process shortly after the process.
func WaitUnused(ctx context.Context, engine, dsn string) (err error) {
	if engine != "postgres" {
		return nil // SQLite has no server that could go on.
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	for {
		var others int
		err := pool.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND backend_type = 'client backend' AND pid <> pg_backend_pid()`).Scan(&others)
		if err != nil {
			return fmt.Errorf("count the connections: %w", err)
		}
		if others == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%d connections are still open: %w", others, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// catalog returns each table without its rows.
func (d dialect) catalog(ctx context.Context, tx *sql.Tx) (Snapshot, error) {
	names, err := list(ctx, tx, d.tables)
	if err != nil {
		return nil, err
	}
	tables := make(Snapshot, len(names))
	for _, name := range names {
		columns, err := list(ctx, tx, d.columns, name)
		if err != nil {
			return nil, err
		}
		key, err := list(ctx, tx, d.key, name)
		if err != nil {
			return nil, err
		}
		if len(key) == 0 {
			return nil, fmt.Errorf("table %s has no primary key, so its rows cannot be compared", name)
		}
		tables[name] = Table{Columns: columns, Key: key}
	}
	return tables, nil
}

func (d dialect) read(ctx context.Context, tx *sql.Tx, name string, empty Table) (Table, error) {
	columns := empty.Columns
	literals := make([]string, 0, len(columns))
	for _, column := range columns {
		literals = append(literals, fmt.Sprintf(d.literal, quoteName(column)))
	}
	//nolint:gosec // The names come from the catalog of the same database, and they are quoted.
	rows, err := tx.QueryContext(ctx, "SELECT "+strings.Join(literals, ", ")+" FROM "+quoteName(name))
	if err != nil {
		return Table{}, err
	}
	defer func() { _ = rows.Close() }()
	table := Table{Columns: columns, Key: empty.Key, Rows: map[string]Row{}}
	for rows.Next() {
		row, scanErr := scan(rows, columns)
		if scanErr != nil {
			return Table{}, scanErr
		}
		table.Rows[identity(row, empty.Key)] = row
	}
	return table, rows.Err()
}

func scan(rows *sql.Rows, columns []string) (Row, error) {
	values, targets := make([]string, len(columns)), make([]any, len(columns))
	for index := range values {
		targets[index] = &values[index]
	}
	if err := rows.Scan(targets...); err != nil {
		return nil, err
	}
	row := make(Row, len(columns))
	for index, column := range columns {
		row[column] = values[index]
	}
	return row, nil
}

func identity(row Row, key []string) string {
	parts := make([]string, 0, len(key))
	for _, column := range key {
		parts = append(parts, column+"="+row[column])
	}
	return strings.Join(parts, " ")
}

func quoteName(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func list(ctx context.Context, tx *sql.Tx, query string, arguments ...any) (_ []string, err error) {
	rows, err := tx.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// Difference is one thing that the later snapshot does not have as the earlier
// one had it. Column is empty for a whole row, and Key for a whole table or column.
type Difference struct {
	Table, Key, Column string
	What               string
	Before, After      Row
}

// What a Difference can be.
const (
	LostTable  = "table is gone"
	LostColumn = "column is gone"
	LostRow    = "row is gone"
	NewRow     = "row is new"
	Changed    = "value changed"
)

func (d Difference) String() string {
	text := d.Table
	if d.Column != "" {
		text += "." + d.Column
	}
	text += ": " + d.What
	if d.Key != "" {
		text += " [" + d.Key + "]"
	}
	if d.What == Changed {
		text += ": " + d.Before[d.Column] + " -> " + d.After[d.Column]
	}
	return text
}

// Compare returns each difference in what the earlier snapshot has. Tables and
// columns that only the later one has are no difference: an older binary ignores them.
func Compare(before, after Snapshot) []Difference {
	var found []Difference
	for name, old := range before {
		current, ok := after[name]
		if !ok {
			found = append(found, Difference{Table: name, What: LostTable})
			continue
		}
		found = append(found, compareTable(name, old, current)...)
	}
	slices.SortFunc(found, func(a, b Difference) int { return cmp.Compare(a.String(), b.String()) })
	return found
}

func compareTable(name string, before, after Table) []Difference {
	var found []Difference
	var shared []string
	for _, column := range before.Columns {
		if slices.Contains(after.Columns, column) {
			shared = append(shared, column)
		} else {
			found = append(found, Difference{Table: name, Column: column, What: LostColumn})
		}
	}
	for key, row := range before.Rows {
		current, ok := after.Rows[key]
		if !ok {
			found = append(found, Difference{Table: name, Key: key, What: LostRow, Before: row})
			continue
		}
		for _, column := range shared {
			if row[column] != current[column] {
				found = append(found, Difference{Table: name, Key: key, Column: column, What: Changed, Before: row, After: current})
			}
		}
	}
	for key := range maps.Keys(after.Rows) {
		if _, ok := before.Rows[key]; !ok {
			found = append(found, Difference{Table: name, Key: key, What: NewRow, After: after.Rows[key]})
		}
	}
	return found
}

// Expected is a difference that somebody makes on purpose. An empty column means
// each column. Only, when it is set, must accept the rows too. Times, when it is
// set, is how many rows it must cover, no more and no less.
type Expected struct {
	Table   string
	Columns []string
	What    string
	Reason  string
	Only    func(before, after Row) bool
	Times   int
}

func (e Expected) covers(d Difference) bool {
	return e.Table == d.Table && e.What == d.What &&
		(len(e.Columns) == 0 || slices.Contains(e.Columns, d.Column)) && (e.Only == nil || e.Only(d.Before, d.After))
}

// WrongCounts returns the reasons of the expectations that did not cover as many
// rows as they must.
func WrongCounts(found []Difference, expected []Expected) []string {
	var wrong []string
	for _, e := range expected {
		rows := map[string]bool{}
		for _, d := range found {
			if e.covers(d) {
				rows[d.Key] = true
			}
		}
		if e.Times > 0 && len(rows) != e.Times {
			wrong = append(wrong, fmt.Sprintf("%s (%s, %s): %d rows, want %d", e.Reason, e.Table, e.What, len(rows), e.Times))
		}
	}
	return wrong
}

// Unexpected returns the differences that no expectation covers.
func Unexpected(found []Difference, expected []Expected) []Difference {
	return slices.DeleteFunc(slices.Clone(found), func(d Difference) bool {
		return slices.ContainsFunc(expected, func(e Expected) bool { return e.covers(d) })
	})
}
