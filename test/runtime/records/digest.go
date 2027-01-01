package records

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Digest is how many records a table has, and a sum of them that does not depend on
// their order. It is the same for a backup and for both databases, and it needs no
// memory for the records.
type Digest struct {
	Records int64
	Sum     [sha256.Size]byte
}

// add takes a record. Each value is "null", or a letter for its kind and its text.
func (d *Digest) add(row Row) {
	hash := sha256.New()
	for _, column := range slices.Sorted(maps.Keys(row)) {
		_, _ = fmt.Fprintf(hash, "%s %d ", column, len(row[column])) // A hash returns no error.
		_, _ = io.WriteString(hash, row[column])                     //nolint:errcheck // See above.
	}
	for index, value := range hash.Sum(nil) {
		d.Sum[index] ^= value
	}
	d.Records++
}

// The databases write their values themselves, so that no code of Bloom is in the proof.
const sqliteLiteral = `CASE typeof(%[1]s) WHEN 'null' THEN 'null' WHEN 'blob' THEN 'b' || hex(%[1]s)
	WHEN 'text' THEN 't' || %[1]s WHEN 'integer' THEN 'n' || %[1]s ELSE 'r' || printf('%%!.17g', %[1]s) END`

// SQLite keeps this time as microseconds.
const sqliteExpiry = `'t' || strftime('%Y-%m-%dT%H:%M:%S', expiry / 1000000, 'unixepoch') || printf('.%06dZ', expiry % 1000000)`

var postgresLiterals = map[string]string{
	"bytea":                    `'b' || upper(encode(%s, 'hex'))`,
	"text":                     `'t' || %s`,
	"timestamp with time zone": `'t' || to_char(%s AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`,
	"boolean":                  `'n' || %s::int`,
	"integer":                  `'n' || %s`,
	"bigint":                   `'n' || %s`,
	"double precision":         `'r' || %s`,
}

// Digests reads every table of a database in one transaction, except the version
// of the schema. With columns, it reads only these columns of these tables.
func Digests(ctx context.Context, engine, dsn string, only map[string][]string) (_ map[string]Digest, err error) {
	d, ok := dialects[engine]
	if !ok {
		return nil, fmt.Errorf("unknown database %q", engine)
	}
	pool, err := sql.Open(d.driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin the snapshot: %w", err)
	}
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	names, err := list(ctx, tx, d.tables)
	if err != nil {
		return nil, err
	}
	digests := make(map[string]Digest)
	for _, name := range names {
		columns := only[name]
		if name == "goose_db_version" || (only != nil && columns == nil) {
			continue
		}
		if digests[name], err = d.digest(ctx, tx, engine, name, columns); err != nil {
			return nil, fmt.Errorf("table %s: %w", name, err)
		}
	}
	return digests, nil
}

func (d dialect) digest(ctx context.Context, tx *sql.Tx, engine, name string, columns []string) (digest Digest, err error) {
	if columns == nil {
		if columns, err = list(ctx, tx, d.columns, name); err != nil {
			return digest, err
		}
	}
	literals := make([]string, 0, len(columns))
	for _, column := range columns {
		literal, literalErr := literalOf(ctx, tx, engine, name, column)
		if literalErr != nil {
			return digest, literalErr
		}
		literals = append(literals, literal)
	}
	//nolint:gosec // The names come from the catalog of the same database, and they are quoted.
	rows, err := tx.QueryContext(ctx, "SELECT "+strings.Join(literals, ", ")+" FROM "+quoteName(name))
	if err != nil {
		return digest, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		row, scanErr := scan(rows, columns)
		if scanErr != nil {
			return digest, scanErr
		}
		for column, value := range row {
			if real, isReal := strings.CutPrefix(value, "r"); isReal {
				if row[column], err = realLiteral(real); err != nil {
					return digest, err
				}
			}
		}
		digest.add(row)
	}
	return digest, rows.Err()
}

func literalOf(ctx context.Context, tx *sql.Tx, engine, table, column string) (string, error) {
	name := quoteName(column)
	if engine == "sqlite" {
		if table == "sessions" && column == "expiry" {
			return sqliteExpiry, nil
		}
		return fmt.Sprintf(sqliteLiteral, name), nil
	}
	types, err := list(ctx, tx, `SELECT data_type FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, table, column)
	if err != nil {
		return "", err
	}
	literal, known := postgresLiterals[strings.Join(types, " ")]
	if !known {
		return "", fmt.Errorf("column %s has the unknown type %q", column, types)
	}
	return "COALESCE(" + fmt.Sprintf(literal, name) + ", 'null')", nil
}

// realLiteral writes equal numbers in one way, because each database has its own.
func realLiteral(text string) (string, error) {
	value, err := strconv.ParseFloat(text, 64)
	return "r" + strconv.FormatFloat(value, 'g', -1, 64), err
}
