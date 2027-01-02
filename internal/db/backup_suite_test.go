package db_test

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

//nolint:tparallel // The parts share one database.
func TestSQLiteBackup(t *testing.T) {
	t.Parallel()
	pool := openSQLiteFile(t, filepath.Join(t.TempDir(), "bloom.db"), "5000")
	runBackupSuite(t, pool, config.DriverSQLite)
}

// runBackupSuite covers the reading side of OP-11 on an empty database.
func runBackupSuite(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := t.Context()
	source, err := db.NewBackupSource(pool, driver, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	if err := source.ReadSnapshot(ctx, nothing); err == nil || !strings.Contains(err.Error(), "no tables of Bloom") {
		t.Fatalf("backup without a schema = %v", err)
	}
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatal(err)
	}
	t.Run("every table and its parents first", func(t *testing.T) { testBackupSchema(t, pool, driver, source) })
	t.Run("exact values", func(t *testing.T) { testBackupValues(t, pool, driver, source) })
	t.Run("one moment, and writers do not wait", func(t *testing.T) { testBackupMoment(t, pool, source) })
	t.Run("unknown table", func(t *testing.T) { testBackupUnknownTable(t, pool, source) })
	t.Run("type without a kind", func(t *testing.T) { testBackupUnknownType(t, pool, driver, source) })
}

func nothing(core.BackupSnapshot) error { return nil }

// testBackupSchema fails when a migration adds a table that the list of the backup
// does not have. Decide there how a restore brings it back.
func testBackupSchema(t *testing.T, pool *sql.DB, driver config.Driver, source core.BackupSource) {
	t.Helper()
	schema := backupSchema(t, source)
	position := make(map[string]int)
	for index, table := range schema.Tables {
		position[table.Name] = index
	}
	tables := "SELECT name FROM sqlite_master WHERE type = 'table'"
	if driver == config.DriverPostgres {
		tables = "SELECT tablename FROM pg_tables WHERE schemaname = current_schema()"
	}
	for _, name := range backupStrings(t, pool, tables) {
		_, found := position[name]
		// A session at a site is a credential that Bloom soon has anew, so no file has it.
		if left := strings.HasPrefix(name, "sqlite_") || name == "goose_db_version" || name == "indexer_site_sessions" || name == "indexer_site_passes"; found == left {
			t.Errorf("table %s in the backup = %t", name, found)
		}
	}
	for child, parent := range map[string]string{
		"account_roles": "roles", "invite_redemptions": "invites", "import_uploads": "imports", "watch_segments": "watches",
	} {
		if position[child] <= position[parent] {
			t.Errorf("%s comes before %s, which it refers to", child, parent)
		}
	}
	if schema.Version < 60 {
		t.Errorf("schema version = %d", schema.Version)
	}
}

func testBackupValues(t *testing.T, pool *sql.DB, driver config.Driver, source core.BackupSource) {
	t.Helper()
	at := time.Date(2026, 3, 4, 5, 6, 7, 89000, time.UTC)
	var created, expiry, disabled any = at, at, true
	if driver == config.DriverSQLite {
		created, expiry, disabled = "2026-03-04T05:06:07.000089Z", at.UnixMicro(), 1
	}
	backupExec(t, pool, "INSERT INTO accounts (id, username, username_key, created_at, disabled) VALUES ('a', 'Zoë \u2028 <b>', 'a', $1, $2)", created, disabled)
	backupExec(t, pool, "INSERT INTO sessions (token, data, expiry) VALUES ('empty', $1, $2), ('bytes', $3, $2)", []byte{}, expiry, []byte{0, 255})
	account := onlyRecord(t, source, "accounts", "id", "a")
	want := map[string]any{
		"username": "Zoë \u2028 <b>", "created_at": "2026-03-04T05:06:07.000089Z", "disabled": int64(1), "password_hash": nil,
	}
	for column, value := range want {
		if account[column] != value {
			t.Errorf("accounts.%s = %#v, want %#v", column, account[column], value)
		}
	}
	for token, value := range map[string][]byte{"empty": {}, "bytes": {0, 255}} {
		session := onlyRecord(t, source, "sessions", "token", token)
		if got := session["data"]; !reflect.DeepEqual(got, value) {
			t.Errorf("data of the session %s = %#v, want %#v", token, got, value)
		}
		if session["expiry"] != "2026-03-04T05:06:07.000089Z" {
			t.Errorf("expiry = %#v", session["expiry"])
		}
	}
}

// testBackupMoment writes into two tables after the snapshot began. The one that is
// read later must not show it, and the write must not wait for the end of the backup.
func testBackupMoment(t *testing.T, pool *sql.DB, source core.BackupSource) {
	t.Helper()
	count := func(snapshot core.BackupSnapshot) (records int) {
		err := snapshot.ReadRecords(t.Context(), tableOf(t, snapshot.Schema(), "account_username_migration_backup"), func([]any) error {
			records++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return records
	}
	err := source.ReadSnapshot(t.Context(), func(snapshot core.BackupSnapshot) error {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		if _, err := pool.ExecContext(ctx, "INSERT INTO account_username_migration_backup VALUES ('later', 'later')"); err != nil {
			t.Errorf("write during a backup: %v", err)
		}
		if got := count(snapshot); got != 0 {
			t.Errorf("the backup has %d records from after its begin", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = source.ReadSnapshot(t.Context(), func(snapshot core.BackupSnapshot) error {
		if got := count(snapshot); got != 1 {
			t.Errorf("the next backup has %d records, want 1", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func testBackupUnknownTable(t *testing.T, pool *sql.DB, source core.BackupSource) {
	t.Helper()
	backupExec(t, pool, "CREATE TABLE later_feature (id TEXT PRIMARY KEY)")
	err := source.ReadSnapshot(t.Context(), nothing)
	if err == nil || !strings.Contains(err.Error(), `"later_feature"`) {
		t.Fatalf("backup with an unknown table = %v, want its name", err)
	}
	// After one step back, a newer schema is complete in the backup, for the newer version.
	backupExec(t, pool, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, TRUE)")
	schema := backupSchema(t, source)
	if schema.Version != 99999 {
		t.Errorf("version = %d, want the one of the database", schema.Version)
	}
	tableOf(t, schema, "later_feature")
	backupExec(t, pool, "DELETE FROM goose_db_version WHERE version_id = 99999")
	backupExec(t, pool, "DROP TABLE later_feature")
	backupExec(t, pool, "ALTER TABLE connection_health RENAME TO lost")
	if err := source.ReadSnapshot(t.Context(), nothing); err == nil || !strings.Contains(err.Error(), `"connection_health" is missing`) {
		t.Errorf("backup without a table = %v, want its name", err)
	}
	backupExec(t, pool, "ALTER TABLE lost RENAME TO connection_health")
}

func testBackupUnknownType(t *testing.T, pool *sql.DB, driver config.Driver, source core.BackupSource) {
	t.Helper()
	backupExec(t, pool, "ALTER TABLE metadata_providers ADD COLUMN price NUMERIC")
	err := source.ReadSnapshot(t.Context(), nothing)
	if err == nil || !strings.Contains(err.Error(), "metadata_providers.price") {
		t.Fatalf("backup of an unknown type = %v, want the column", err)
	}
	backupExec(t, pool, "ALTER TABLE metadata_providers DROP COLUMN price")
	generated := "BIGINT GENERATED ALWAYS AS IDENTITY"
	if driver == config.DriverSQLite {
		generated = "INTEGER GENERATED ALWAYS AS (length(kind)) VIRTUAL"
	}
	backupExec(t, pool, "ALTER TABLE metadata_providers ADD COLUMN number "+generated)
	err = source.ReadSnapshot(t.Context(), nothing)
	if err == nil || !strings.Contains(err.Error(), "metadata_providers.number") {
		t.Errorf("backup of a generated column = %v, want its name", err)
	}
	backupExec(t, pool, "ALTER TABLE metadata_providers DROP COLUMN number")
}

func TestBackupWarnsWithoutWriteAheadLog(t *testing.T) {
	t.Parallel()
	for mode, want := range map[string]bool{"WAL": false, "DELETE": true} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			cfg := config.DatabaseConfig{
				Driver: config.DriverSQLite, MaxOpenConns: 1, MaxIdleConns: 1,
				DSN: "file:" + filepath.Join(t.TempDir(), "bloom.db") + "?_pragma=journal_mode(" + mode + ")",
			}
			pool, err := db.Open(t.Context(), cfg, discardLogger())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pool.Close() })
			if err = db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
				t.Fatal(err)
			}
			var log strings.Builder
			source, err := db.NewBackupSource(pool, config.DriverSQLite, slog.New(slog.NewTextHandler(&log, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if err := source.ReadSnapshot(t.Context(), nothing); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(log.String(), "nothing can be written during the backup"); got != want {
				t.Errorf("warned = %t, want %t: %s", got, want, log.String())
			}
		})
	}
}

func backupSchema(t *testing.T, source core.BackupSource) (schema core.BackupSchema) {
	t.Helper()
	err := source.ReadSnapshot(t.Context(), func(snapshot core.BackupSnapshot) error {
		schema = snapshot.Schema()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

func tableOf(t *testing.T, schema core.BackupSchema, name string) core.BackupTable {
	t.Helper()
	index := slices.IndexFunc(schema.Tables, func(table core.BackupTable) bool { return table.Name == name })
	if index < 0 {
		t.Fatalf("the backup has no table %s", name)
	}
	return schema.Tables[index]
}

func onlyRecord(t *testing.T, source core.BackupSource, table, key, value string) map[string]any {
	t.Helper()
	var found []map[string]any
	err := source.ReadSnapshot(t.Context(), func(snapshot core.BackupSnapshot) error {
		shape := tableOf(t, snapshot.Schema(), table)
		return snapshot.ReadRecords(t.Context(), shape, func(values []any) error {
			record := make(map[string]any)
			for index, column := range shape.Columns {
				record[column.Name] = values[index]
			}
			if record[key] == value {
				found = append(found, record)
			}
			return nil
		})
	})
	if err != nil || len(found) != 1 {
		t.Fatalf("%s %s=%s: %d records, %v", table, key, value, len(found), err)
	}
	return found[0]
}

func backupExec(t *testing.T, pool *sql.DB, statement string, arguments ...any) {
	t.Helper()
	if _, err := pool.ExecContext(t.Context(), statement, arguments...); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func backupStrings(t *testing.T, pool *sql.DB, query string) (values []string) {
	t.Helper()
	rows, err := pool.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil || len(values) == 0 {
		t.Fatalf("%s: %d values, %v", query, len(values), err)
	}
	return values
}
