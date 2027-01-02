package db_test

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"os"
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

// restoreDatabase is the address of a database that does not exist yet.
type restoreDatabase func(t *testing.T) config.DatabaseConfig

func TestSQLiteRestore(t *testing.T) {
	t.Parallel()
	runRestoreSuite(t, newSQLiteFile)
}

// An operator keeps a copy of an old database beside it, with a name like ours.
func TestSQLiteRestoreKeepsACopyOfThePerson(t *testing.T) {
	t.Parallel()
	schema, rows := recordsForRestore(t)
	cfg := newSQLiteFile(t)
	file := sqliteTestFile(cfg) + ".bloom_restore_before"
	kept := openSQLiteFile(t, strings.ReplaceAll(file, " ", "%20"), "0")
	backupExec(t, kept, "CREATE TABLE accounts (id TEXT)")
	if err := kept.Close(); err != nil {
		t.Fatal(err)
	}
	if err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the copy is gone: %v", err)
	}
}

// The operator has set no write-ahead log. SQLite then locks a file only during a statement.
func TestSQLiteRestoreWithoutALog(t *testing.T) {
	t.Parallel()
	schema, rows := recordsForRestore(t)
	cfg := newSQLiteFile(t)
	cfg.DSN = strings.Replace(cfg.DSN, "journal_mode(WAL)", "journal_mode(DELETE)", 1)
	testRestoreRemovesOld(t, cfg, schema, rows)
}

// An operator moves only the database away, and leaves its log. SQLite would apply it to
// the new database.
func TestSQLiteRestoreBesideAnOldLog(t *testing.T) {
	t.Parallel()
	cfg := newSQLiteFile(t)
	name, _, _ := strings.Cut(strings.TrimPrefix(cfg.DSN, "file:"), "?")
	if err := os.WriteFile(name+"-wal", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restoreInto(t, cfg).CheckRestore(t.Context()); !errors.Is(err, core.ErrRestoreNotEmpty) {
		t.Errorf("CheckRestore = %v", err)
	}
}

func newSQLiteFile(t *testing.T) config.DatabaseConfig {
	t.Helper()
	return restoreConfig(config.DriverSQLite, "file:"+filepath.Join(t.TempDir(), "my bloom.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(300)")
}

// restoreConfig has one connection, as the smallest installation.
func restoreConfig(driver config.Driver, dsn string) config.DatabaseConfig {
	return config.DatabaseConfig{
		Driver: driver, DSN: dsn, MaxOpenConns: 1, MaxIdleConns: 1, ConnMaxLifetime: time.Minute, ConnMaxIdleTime: time.Minute,
	}
}

var restoredAt = core.Restore{
	ID:              "00000000-0000-4000-8000-0000000000dd",
	BackupCreatedAt: time.Date(2026, 3, 4, 5, 6, 7, 89000, time.UTC),
	RestoredAt:      time.Date(2026, 5, 6, 7, 8, 9, 1000, time.UTC),
}

var otherRestore = core.Restore{ID: "00000000-0000-4000-8000-0000000000ee", BackupCreatedAt: restoredAt.BackupCreatedAt, RestoredAt: restoredAt.RestoredAt}

// runRestoreSuite covers the database side of OP-14 and OP-15.
func runRestoreSuite(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	schema, rows := recordsForRestore(t)
	for name, test := range map[string]func(*testing.T, config.DatabaseConfig, core.BackupSchema, map[string][][]any){
		"exact":                          testRestoreExact,
		"an error leaves nothing":        testRestoreError,
		"another shape than its version": testRestoreShape,
		"a text of SQLite":               testRestoreText,
		"a token stays secret":           testRestoreKeepsTokensSecret,
		"an older schema":                testRestoreOlderSchema,
		"a file of an older version":     testRestoreWithSessions,
		"a database that exists":         testRestoreExisting,
		"another Bloom starts meanwhile": testRestoreAndStart,
		"two at the same time":           testRestorePair,
		"what a killed restore left":     testRestoreRemovesOld,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, newDatabase(t), schema, rows)
		})
	}
}

func restoreInto(t *testing.T, cfg config.DatabaseConfig) core.BackupTarget {
	t.Helper()
	target, err := db.NewBackupTarget(cfg, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func openRestored(t *testing.T, cfg config.DatabaseConfig) *sql.DB {
	t.Helper()
	pool, err := db.Open(t.Context(), cfg, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func testRestoreExact(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, rows map[string][][]any) {
	t.Helper()
	target := restoreInto(t, cfg)
	if err := target.CheckRestore(t.Context()); err != nil {
		t.Fatalf("CheckRestore = %v", err)
	}
	nothingLeft(t, cfg)
	if err := target.Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows)); err != nil {
		t.Fatal(err)
	}
	pool := openRestored(t, cfg)
	got := restoredRecords(t, pool, cfg.Driver)
	restores := got["restores"]
	if len(restores) != 1 || !reflect.DeepEqual(restores[0], []any{restoredAt.ID, "2026-03-04T05:06:07.000089Z", "2026-05-06T07:08:09.000001Z"}) {
		t.Errorf("restores = %v", restores)
	}
	delete(got, "restores")
	sameRecords(t, schema, got, rows)
	onlyTheDatabase(t, cfg)
	// Bloom goes on with it, also with the views and a later migration.
	if err := errors.Join(db.Migrate(t.Context(), pool, cfg.Driver), db.MigrateDownAll(t.Context(), pool, cfg.Driver), db.Migrate(t.Context(), pool, cfg.Driver)); err != nil {
		t.Errorf("migrations on the restored database: %v", err)
	}
}

// testRestoreWithSessions: after a step back, an older version knows no table that a backup
// leaves out, so its file has all of them. The restore takes everything but these rows.
func testRestoreWithSessions(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, rows map[string][][]any) {
	t.Helper()
	sessions := core.BackupTable{Name: "indexer_site_sessions", Columns: []core.BackupColumn{
		{Name: "site_id", Kind: core.BackupText}, {Name: "connection", Kind: core.BackupInteger}, {Name: "sealed", Kind: core.BackupBytes}, {Name: "began_at", Kind: core.BackupText},
	}}
	schema.Tables = append(slices.Clone(schema.Tables), sessions)
	rows = maps.Clone(rows)
	rows[sessions.Name] = [][]any{{"site", int64(1), []byte{1, 2}, "2026-03-04T05:06:07.000000Z"}}
	if err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows)); err != nil {
		t.Fatal(err)
	}
	pool := openRestored(t, cfg)
	if count := backupStrings(t, pool, "SELECT CAST(count(*) AS TEXT) FROM indexer_site_sessions"); !slices.Equal(count, []string{"0"}) {
		t.Errorf("%v sessions after the restore", count)
	}
	if count := backupStrings(t, pool, "SELECT CAST(count(*) AS TEXT) FROM accounts"); slices.Equal(count, []string{"0"}) {
		t.Error("control: no account is there")
	}
}

// testRestoreExisting: even the empty tables of a Bloom that nobody uses are in the way.
func testRestoreExisting(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, _ map[string][][]any) {
	t.Helper()
	if err := db.Migrate(t.Context(), openRestored(t, cfg), cfg.Driver); err != nil {
		t.Fatal(err)
	}
	target := restoreInto(t, cfg)
	if err := target.CheckRestore(t.Context()); !errors.Is(err, core.ErrRestoreNotEmpty) {
		t.Errorf("CheckRestore = %v", err)
	}
}

// startBloom does what a start of any version does to a new database.
func startBloom(t *testing.T, cfg config.DatabaseConfig) {
	t.Helper()
	pool := openRestored(t, cfg)
	if err := db.Migrate(t.Context(), pool, cfg.Driver); err != nil {
		t.Fatal(err)
	}
	backupExec(t, pool, "INSERT INTO accounts (id, username, username_key, created_at) VALUES ('mine', 'mine', 'mine', '2026-03-04T05:06:07.000000Z')")
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
}

func onlyMine(t *testing.T, cfg config.DatabaseConfig) {
	t.Helper()
	accounts := restoredRecords(t, openRestored(t, cfg), cfg.Driver)["accounts"]
	if len(accounts) != 1 || accounts[0][0] != "mine" {
		t.Errorf("the other installation has the accounts %v", accounts)
	}
}

func testRestoreAndStart(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, rows map[string][][]any) {
	t.Helper()
	for index, end := range []error{nil, errors.New("the file is cut")} {
		if index > 0 {
			cfg = withoutDatabase(t, cfg)
		}
		err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, func(add core.AddRecord) error {
			startBloom(t, cfg)
			return errors.Join(loadRecords(t.Context(), schema, rows)(add), end)
		})
		want := end
		if want == nil {
			want = core.ErrRestoreNotEmpty
		}
		if !errors.Is(err, want) {
			t.Errorf("Restore = %v, want %v", err, want)
		}
		onlyMine(t, cfg)
		onlyTheDatabase(t, cfg)
	}
}

func testRestorePair(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, rows map[string][][]any) {
	t.Helper()
	err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, func(add core.AddRecord) error {
		// The second one begins, and ends, in the middle of the first one.
		if err := restoreInto(t, cfg).Restore(t.Context(), schema, otherRestore, loadRecords(t.Context(), schema, rows)); err != nil {
			t.Errorf("the second restore: %v", err)
		}
		return loadRecords(t.Context(), schema, rows)(add)
	})
	if !errors.Is(err, core.ErrRestoreNotEmpty) {
		t.Errorf("the first restore = %v", err)
	}
	got := restoredRecords(t, openRestored(t, cfg), cfg.Driver)
	if len(got["restores"]) != 1 || got["restores"][0][0] != otherRestore.ID {
		t.Errorf("restores = %v, want only the second", got["restores"])
	}
	delete(got, "restores")
	sameRecords(t, schema, got, rows)
	onlyTheDatabase(t, cfg)
}

// testRestoreRemovesOld: a killed restore leaves its private place. The next one removes
// it, but not the one of a restore that still runs.
func testRestoreRemovesOld(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, rows map[string][][]any) {
	t.Helper()
	leavePlace(t, cfg)
	err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, func(core.AddRecord) error {
		if places := privatePlaces(t, cfg); len(places) != 1 {
			t.Errorf("during the restore, there are the private places %q, want only its own", places)
		}
		failed := errors.New("no")
		if err := restoreInto(t, cfg).Restore(t.Context(), schema, otherRestore, func(core.AddRecord) error { return failed }); !errors.Is(err, failed) {
			t.Errorf("the other restore = %v", err)
		}
		if places := privatePlaces(t, cfg); len(places) != 1 {
			t.Errorf("the other restore left %q, and must leave the one that is in use", places)
		}
		return failed
	})
	if err == nil {
		t.Error("the restore did not fail")
	}
	nothingLeft(t, cfg)
}

const leftPlace = "bloom_restore_00000000000040008000000000000000"

func leavePlace(t *testing.T, cfg config.DatabaseConfig) {
	t.Helper()
	if cfg.Driver == config.DriverPostgres {
		pool := openRestored(t, cfg)
		backupExec(t, pool, "CREATE SCHEMA "+leftPlace)
		backupExec(t, pool, "CREATE TABLE "+leftPlace+".accounts (id TEXT)")
		return
	}
	file := sqliteTestFile(cfg) + "." + leftPlace
	left := openSQLiteFile(t, strings.ReplaceAll(file, " ", "%20"), "0")
	backupExec(t, left, "CREATE TABLE accounts (id TEXT)")
	content, err := os.ReadFile(file + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if err := left.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file+"-wal", content, 0o600); err != nil { // As a kill leaves it.
		t.Fatal(err)
	}
}

func sqliteTestFile(cfg config.DatabaseConfig) string {
	name, _, _ := strings.Cut(strings.TrimPrefix(cfg.DSN, "file:"), "?")
	return name
}

func privatePlaces(t *testing.T, cfg config.DatabaseConfig) (places []string) {
	t.Helper()
	if cfg.Driver == config.DriverPostgres {
		rows, err := openRestored(t, cfg).QueryContext(t.Context(), "SELECT nspname FROM pg_namespace WHERE nspname LIKE 'bloom_restore_%'")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			places = append(places, name)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return places
	}
	for _, name := range filesBeside(t, cfg) {
		if strings.Contains(name, "bloom_restore_") && !slices.ContainsFunc([]string{"-wal", "-shm", "-journal"}, func(side string) bool { return strings.HasSuffix(name, side) }) {
			places = append(places, name)
		}
	}
	return places
}

func filesBeside(t *testing.T, cfg config.DatabaseConfig) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(sqliteTestFile(cfg)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// nothingLeft: the destination is as it was, and nothing of the restore is beside it.
func nothingLeft(t *testing.T, cfg config.DatabaseConfig) {
	t.Helper()
	if places := privatePlaces(t, cfg); len(places) > 0 {
		t.Errorf("the restore left %q", places)
	}
	if cfg.Driver == config.DriverSQLite {
		if files := filesBeside(t, cfg); len(files) > 0 {
			t.Errorf("the folder has %q", files)
		}
		return
	}
	var left int
	err := openRestored(t, cfg).QueryRowContext(t.Context(), "SELECT count(*) FROM pg_class WHERE relnamespace = current_schema()::regnamespace").Scan(&left)
	if err != nil || left != 0 {
		t.Errorf("%d objects are in the destination, %v", left, err)
	}
}

func onlyTheDatabase(t *testing.T, cfg config.DatabaseConfig) {
	t.Helper()
	if places := privatePlaces(t, cfg); len(places) > 0 {
		t.Errorf("the restore left %q", places)
	}
}

// recordsForRestore fills a SQLite database as an installation would and reads it.
func recordsForRestore(t *testing.T) (core.BackupSchema, map[string][][]any) {
	t.Helper()
	pool := openSQLiteFile(t, filepath.Join(t.TempDir(), "source.db"), "5000")
	if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatal(err)
	}
	backupExec(t, pool, "DELETE FROM role_permissions WHERE permission = 'users.read'")
	backupExec(t, pool, "INSERT INTO accounts (id, username, username_key, created_at, disabled) VALUES ('a', 'Zoë', 'zoë', '2026-03-04T05:06:07.000089Z', 1)")
	backupExec(t, pool, "INSERT INTO account_roles (account_id, role_id) SELECT 'a', id FROM roles")
	backupExec(t, pool, "INSERT INTO sessions (token, data, expiry) VALUES ('empty', $1, 1772600767000089), ('bytes', $2, 1772600767000089)", []byte{}, []byte{0, 255})
	for range 3 { // More bytes than one statement may have.
		backupExec(t, pool, `INSERT INTO import_uploads (id, chunk_index, bytes, created_at)
			SELECT 'part', (SELECT count(*) FROM import_uploads), $1, '2026-03-04T05:06:07.000000Z'`, make([]byte, 1<<20))
	}
	source, err := db.NewBackupSource(pool, config.DriverSQLite, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	return backupSchema(t, source), allRecords(t, source)
}

func allRecords(t *testing.T, source core.BackupSource) map[string][][]any {
	t.Helper()
	found := make(map[string][][]any)
	err := source.ReadSnapshot(t.Context(), func(snapshot core.BackupSnapshot) error {
		for _, table := range snapshot.Schema().Tables {
			err := snapshot.ReadRecords(t.Context(), table, func(values []any) error {
				found[table.Name] = append(found[table.Name], slices.Clone(values))
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func restoredRecords(t *testing.T, pool *sql.DB, driver config.Driver) map[string][][]any {
	t.Helper()
	return allRecords(t, backupSourceOf(t, pool, driver))
}

func backupSourceOf(t *testing.T, pool *sql.DB, driver config.Driver) core.BackupSource {
	t.Helper()
	source, err := db.NewBackupSource(pool, driver, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func loadRecords(ctx context.Context, schema core.BackupSchema, rows map[string][][]any) func(core.AddRecord) error {
	return func(add core.AddRecord) error {
		for _, table := range schema.Tables {
			for _, values := range rows[table.Name] {
				if err := add(ctx, table, slices.Clone(values)); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func testRestoreError(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, rows map[string][][]any) {
	t.Helper()
	failed := errors.New("the file is cut")
	err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, func(add core.AddRecord) error {
		if err := loadRecords(t.Context(), schema, rows)(add); err != nil {
			return err
		}
		if err := restoreInto(t, cfg).CheckRestore(t.Context()); err != nil {
			t.Errorf("the destination changed before the end: %v", err)
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("Restore = %v, want the reason", err)
	}
	nothingLeft(t, cfg)
	ctx, interrupt := context.WithCancel(t.Context())
	err = restoreInto(t, cfg).Restore(ctx, schema, restoredAt, func(core.AddRecord) error {
		interrupt()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("the interrupted restore = %v", err)
	}
	nothingLeft(t, cfg)
}

func testRestoreShape(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, _ map[string][][]any) {
	t.Helper()
	change := func(edit func([]core.BackupTable) []core.BackupTable) core.BackupSchema {
		changed := core.BackupSchema{Version: schema.Version}
		for _, table := range schema.Tables {
			changed.Tables = append(changed.Tables, core.BackupTable{Name: table.Name, Columns: slices.Clone(table.Columns)})
		}
		changed.Tables = edit(changed.Tables)
		return changed
	}
	for name, wrong := range map[string]core.BackupSchema{
		"a table too few": change(func(tables []core.BackupTable) []core.BackupTable { return tables[1:] }),
		"a table too many": change(func(tables []core.BackupTable) []core.BackupTable {
			return append(tables, core.BackupTable{Name: "more"})
		}),
		"another kind": change(func(tables []core.BackupTable) []core.BackupTable {
			tables[0].Columns[0].Kind = core.BackupInteger
			return tables
		}),
	} {
		err := restoreInto(t, cfg).Restore(t.Context(), wrong, restoredAt, func(core.AddRecord) error { return errors.New("it must not load") })
		if !errors.Is(err, core.ErrRestoreDamaged) {
			t.Errorf("%s: Restore = %v", name, err)
		}
	}
	nothingLeft(t, cfg)
}

func testRestoreText(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, rows map[string][][]any) {
	t.Helper()
	accounts := tableOf(t, schema, "accounts")
	column := slices.IndexFunc(accounts.Columns, func(column core.BackupColumn) bool { return column.Name == "username" })
	for _, text := range []string{"zero \x00 byte", "not UTF-8 \xff"} {
		changed := maps.Clone(rows)
		account := slices.Clone(rows["accounts"][0])
		account[column] = text
		changed["accounts"] = [][]any{account}
		err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, changed))
		if cfg.Driver == config.DriverPostgres {
			if !errors.Is(err, core.ErrRestoreText) || !strings.Contains(err.Error(), `table accounts, column username, record 1 with the id "a"`) {
				t.Errorf("%q: Restore = %v, want the place", text, err)
			}
			nothingLeft(t, cfg)
			continue
		}
		if err != nil {
			t.Fatalf("%q: Restore = %v", text, err)
		}
		if got := restoredRecords(t, openRestored(t, cfg), cfg.Driver)["accounts"][0][column]; got != text {
			t.Errorf("username = %q, want %q", got, text)
		}
		cfg = newSQLiteFile(t)
	}
}

// The first column of a session is its token, which signs somebody in.
func testRestoreKeepsTokensSecret(t *testing.T, cfg config.DatabaseConfig, schema core.BackupSchema, _ map[string][][]any) {
	t.Helper()
	err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, func(add core.AddRecord) error {
		values := make([]any, len(tableOf(t, schema, "sessions").Columns))
		for index, column := range tableOf(t, schema, "sessions").Columns {
			values[index] = map[string]any{"token": "secret-token", "expiry": "no time"}[column.Name]
		}
		return add(t.Context(), tableOf(t, schema, "sessions"), values)
	})
	if !errors.Is(err, core.ErrRestoreDamaged) || strings.Contains(err.Error(), "secret-token") || !strings.Contains(err.Error(), "table sessions, column expiry, record 1:") {
		t.Errorf("%s: Restore = %v, want the place without the token", cfg.Driver, err)
	}
}

// testRestoreOlderSchema: the upgrade is a part of the restore.
func testRestoreOlderSchema(t *testing.T, cfg config.DatabaseConfig, _ core.BackupSchema, _ map[string][][]any) {
	t.Helper()
	old := openSQLiteFile(t, filepath.Join(t.TempDir(), "old.db"), "5000")
	if err := errors.Join(db.Migrate(t.Context(), old, config.DriverSQLite), db.MigrateDownTo(t.Context(), old, config.DriverSQLite, 47)); err != nil {
		t.Fatal(err)
	}
	backupExec(t, old, "INSERT INTO accounts (id, username, username_key, created_at) VALUES ('old', 'old', 'old', '2026-03-04T05:06:07.000000Z')")
	source := backupSourceOf(t, old, config.DriverSQLite)
	schema, rows := backupSchema(t, source), allRecords(t, source)
	if schema.Version != 47 {
		t.Fatalf("the older backup has the schema %d", schema.Version)
	}
	if err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows)); err != nil {
		t.Fatal(err)
	}
	restored := backupSourceOf(t, openRestored(t, cfg), cfg.Driver)
	got := allRecords(t, restored)
	if len(got["restores"]) != 1 {
		t.Errorf("restores = %v, want one", got["restores"])
	}
	now := backupSchema(t, restored)
	for _, table := range schema.Tables {
		got[table.Name] = onlyColumns(t, got[table.Name], tableOf(t, now, table.Name), table)
	}
	sameRecords(t, schema, got, rows)
}

// onlyColumns returns the records as the older table has them. A later migration can have
// added a column.
func onlyColumns(t *testing.T, records [][]any, table, older core.BackupTable) [][]any {
	t.Helper()
	found := make([][]any, len(records))
	for _, column := range older.Columns {
		at := slices.IndexFunc(table.Columns, func(other core.BackupColumn) bool { return other.Name == column.Name })
		if at < 0 {
			t.Fatalf("%s has no column %s any more", table.Name, column.Name)
		}
		for i, record := range records {
			found[i] = append(found[i], record[at])
		}
	}
	return found
}

// withoutDatabase returns a place for another try.
func withoutDatabase(t *testing.T, cfg config.DatabaseConfig) config.DatabaseConfig {
	t.Helper()
	if cfg.Driver == config.DriverSQLite {
		return newSQLiteFile(t)
	}
	if err := db.MigrateDownAll(t.Context(), openRestored(t, cfg), cfg.Driver); err != nil {
		t.Fatal(err)
	}
	backupExec(t, openRestored(t, cfg), "DROP TABLE goose_db_version")
	return cfg
}

func sameRecords(t *testing.T, schema core.BackupSchema, got, want map[string][][]any) {
	t.Helper()
	for _, table := range schema.Tables {
		if len(got[table.Name]) != len(want[table.Name]) {
			t.Errorf("%s has %d records, want %d", table.Name, len(got[table.Name]), len(want[table.Name]))
			continue
		}
		for _, record := range want[table.Name] {
			if !slices.ContainsFunc(got[table.Name], func(found []any) bool { return reflect.DeepEqual(found, record) }) {
				t.Errorf("%s misses a record of the backup", table.Name)
			}
		}
	}
}
