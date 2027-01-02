package db

import (
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// backupDialect has the questions about the schema that the two databases answer
// differently. Each answer is a list of pairs: a table and nothing, a column of the
// table $1 and its type, or a table and one that it refers to.
type backupDialect struct {
	tables, columns, references string
	kinds                       map[string]core.BackupKind
}

var sqliteBackup = backupDialect{
	tables:  `SELECT name, '' FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`,
	columns: `SELECT name, CASE WHEN hidden > 0 THEN 'generated ' || type ELSE type END FROM pragma_table_xinfo($1) ORDER BY cid`,
	references: `SELECT DISTINCT m.name, f."table" FROM sqlite_master m, pragma_foreign_key_list(m.name) f
		WHERE m.type = 'table'`,
	kinds: map[string]core.BackupKind{
		"TEXT":    core.BackupText,
		"INTEGER": core.BackupInteger,
		"REAL":    core.BackupReal,
		"BLOB":    core.BackupBytes,
	},
}

// A column whose values the database makes up has no kind, because a restore would
// also need the state of its generator. Bloom has none (core.NewID).
var postgresBackup = backupDialect{
	tables: `SELECT table_name, '' FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' ORDER BY table_name`,
	columns: `SELECT column_name, CASE
			WHEN is_identity = 'YES' OR is_generated = 'ALWAYS' OR column_default LIKE 'nextval(%' THEN 'generated ' || data_type
			ELSE data_type END
		FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`,
	references: `SELECT DISTINCT child.relname, parent.relname FROM pg_constraint c
		JOIN pg_class child ON child.oid = c.conrelid
		JOIN pg_class parent ON parent.oid = c.confrelid
		WHERE c.contype = 'f' AND c.connamespace = current_schema()::regnamespace`,
	kinds: map[string]core.BackupKind{
		"text":                     core.BackupText,
		"timestamp with time zone": core.BackupText,
		"boolean":                  core.BackupInteger,
		"integer":                  core.BackupInteger,
		"bigint":                   core.BackupInteger,
		"double precision":         core.BackupReal,
		"bytea":                    core.BackupBytes,
	},
}

func backupDialectOf(driver config.Driver) (backupDialect, error) {
	switch driver {
	case config.DriverSQLite:
		return sqliteBackup, nil
	case config.DriverPostgres:
		return postgresBackup, nil
	default:
		return backupDialect{}, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// sqliteSessionExpiry is the one time that SQLite keeps as a number, in
// microseconds (sessionStore.expiryValue). PostgreSQL keeps a time.
func sqliteSessionExpiry(driver config.Driver, table, column string) bool {
	return driver == config.DriverSQLite && table == "sessions" && column == "expiry"
}

// backupValue turns what a driver returns into the value of a backup.
func backupValue(kind core.BackupKind, value any) (any, error) {
	var found core.BackupKind
	switch typed := value.(type) {
	case nil:
		return value, nil
	case string:
		found = core.BackupText
	case time.Time:
		found, value = core.BackupText, typed.UTC().Format(sqliteTimeLayout)
	case int64:
		found = core.BackupInteger
	case bool:
		found, value = core.BackupInteger, int64(0)
		if typed {
			value = int64(1)
		}
	case float64:
		found = core.BackupReal
	case []byte:
		found = core.BackupBytes
		if typed == nil { // An empty value, which must not become NULL. NULL is the first case.
			value = []byte{}
		}
	}
	if found != kind {
		return nil, fmt.Errorf("a %T in a column for %s", value, kind)
	}
	return value, nil
}
