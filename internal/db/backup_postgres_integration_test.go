//go:build integration

package db_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func TestPostgresBackup(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the backup of a live PostgreSQL")
	}
	cfg := config.DatabaseConfig{
		Driver: config.DriverPostgres, DSN: ownSchema(t, dsn, "backup"), MaxOpenConns: 4, MaxIdleConns: 4,
		ConnMaxLifetime: time.Minute, ConnMaxIdleTime: time.Minute,
	}
	pool, err := db.Open(t.Context(), cfg, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	runBackupSuite(t, pool, config.DriverPostgres)
	source, err := db.NewBackupSource(pool, config.DriverPostgres, discardLogger())
	if err != nil {
		t.Fatal(err)
	}

	t.Run("the same columns as SQLite", func(t *testing.T) {
		other := openSQLiteFile(t, filepath.Join(t.TempDir(), "bloom.db"), "5000")
		if err := db.Migrate(t.Context(), other, config.DriverSQLite); err != nil {
			t.Fatal(err)
		}
		sqlite, err := db.NewBackupSource(other, config.DriverSQLite, discardLogger())
		if err != nil {
			t.Fatal(err)
		}
		sameBackupSchemas(t, backupSchema(t, source), backupSchema(t, sqlite))
	})
	t.Run("no migration rewrites a table meanwhile", func(t *testing.T) {
		err := source.ReadSnapshot(t.Context(), func(core.BackupSnapshot) error {
			_, err := pool.ExecContext(t.Context(), "SET lock_timeout = 200; TRUNCATE sessions; RESET lock_timeout")
			if err == nil || !strings.Contains(err.Error(), "lock timeout") {
				t.Errorf("rewrite during the backup = %v, want a lock timeout", err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

func TestPostgresRestore(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the restore into a live PostgreSQL")
	}
	// Each test has its own database, because the private schemas are for the whole one.
	runRestoreSuite(t, func(t *testing.T) config.DatabaseConfig {
		t.Helper()
		return restoreConfig(config.DriverPostgres, ownDatabase(t, dsn))
	})
}

func TestPostgresRestoreNeedsARight(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the restore into a live PostgreSQL")
	}
	schema, rows := recordsForRestore(t)
	owner := ownDatabase(t, dsn)
	admin := openRestored(t, restoreConfig(config.DriverPostgres, owner))
	user := "bloom_user_" + strings.ReplaceAll(mustID(t), "-", "")
	backupExec(t, admin, "CREATE ROLE "+user+" LOGIN PASSWORD 'test'")
	backupExec(t, admin, "GRANT CREATE ON SCHEMA public TO "+user)
	backupExec(t, admin, "CREATE TABLE of_another_app (id TEXT)") // Not in the way.
	parsed, err := url.Parse(owner)
	if err != nil {
		t.Fatal(err)
	}
	database := strings.TrimPrefix(parsed.Path, "/")
	t.Cleanup(func() {
		for _, statement := range []string{"DROP OWNED BY " + user, "DROP ROLE " + user} {
			if _, err := admin.Exec(statement); err != nil { //nolint:noctx // The context of the test has ended here.
				t.Error(err)
			}
		}
	})
	parsed.User = url.UserPassword(user, "test")
	cfg := restoreConfig(config.DriverPostgres, parsed.String())
	err = restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows))
	if err == nil || !strings.Contains(err.Error(), "GRANT CREATE ON DATABASE") {
		t.Errorf("without the right, Restore = %v", err)
	}
	backupExec(t, admin, "GRANT CREATE ON DATABASE "+database+" TO "+user)
	if err = restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows)); err != nil {
		t.Errorf("with the right, Restore = %v", err)
	}
}

// An operator has a schema with a name like ours.
func TestPostgresRestoreKeepsASchemaOfThePerson(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the restore into a live PostgreSQL")
	}
	schema, rows := recordsForRestore(t)
	cfg := restoreConfig(config.DriverPostgres, ownDatabase(t, dsn))
	pool := openRestored(t, cfg)
	backupExec(t, pool, "CREATE SCHEMA bloom_restore_test")
	backupExec(t, pool, "CREATE TABLE bloom_restore_test.accounts (id TEXT)")
	if err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows)); err != nil {
		t.Fatal(err)
	}
	if left := backupStrings(t, pool, "SELECT tablename FROM pg_tables WHERE schemaname = 'bloom_restore_test'"); len(left) != 1 {
		t.Errorf("the schema of the person has the tables %q", left)
	}
}

// BLOOM_DB_DSN goes to a pooler that shares connections, and that ignores the settings of
// a session. The records would land in the schema of Bloom.
func TestPostgresRestoreRefusesAPooler(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the restore into a live PostgreSQL")
	}
	schema, rows := recordsForRestore(t)
	direct := ownDatabase(t, dsn)
	err := restoreInto(t, restoreConfig(config.DriverPostgres, throughPooler(t, direct))).
		Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows))
	if err == nil || !strings.Contains(err.Error(), "without a pooler") {
		t.Errorf("Restore = %v", err)
	}
	nothingLeft(t, restoreConfig(config.DriverPostgres, direct))
}

// throughPooler returns the address of a proxy that drops search_path from the first
// message of each connection, as PgBouncer does with ignore_startup_parameters.
func throughPooler(t *testing.T, dsn string) string {
	t.Helper()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	server := parsed.Host
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return // The test has ended.
			}
			go proxyWithoutSearchPath(client, server)
		}
	}()
	parsed.Host = listener.Addr().String()
	query := parsed.Query()
	query.Set("sslmode", "disable")
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func proxyWithoutSearchPath(client net.Conn, address string) {
	defer func() { _ = client.Close() }()
	var size uint32
	if binary.Read(client, binary.BigEndian, &size) != nil || size < 8 || size > 10_000 {
		return
	}
	first := make([]byte, size-4)
	if _, err := io.ReadFull(client, first); err != nil {
		return
	}
	fields := strings.Split(string(first[4:]), "\x00")
	kept := string(first[:4])
	for i := 0; i+1 < len(fields) && fields[i] != ""; i += 2 {
		if fields[i] != "search_path" {
			kept += fields[i] + "\x00" + fields[i+1] + "\x00"
		}
	}
	kept += "\x00"
	server, err := (&net.Dialer{}).Dial("tcp", address)
	if err != nil {
		return
	}
	defer func() { _ = server.Close() }()
	if _, err = server.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(kept)+4)), kept...)); err != nil {
		return
	}
	go func() {
		_, _ = io.Copy(server, client)
		_ = server.Close()
	}()
	_, _ = io.Copy(client, server)
}

// An operator can keep Bloom in a schema of its own, with any name.
func TestPostgresRestoreIntoANamedSchema(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the restore into a live PostgreSQL")
	}
	schema, rows := recordsForRestore(t)
	own := ownDatabase(t, dsn)
	admin := openRestored(t, restoreConfig(config.DriverPostgres, own))
	backupExec(t, admin, `CREATE SCHEMA "Media-Stack"`)
	parsed, err := url.Parse(own)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("search_path", `"Media-Stack"`)
	parsed.RawQuery = query.Encode()
	cfg := restoreConfig(config.DriverPostgres, parsed.String())
	if err = restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows)); err != nil {
		t.Fatal(err)
	}
	if found := backupStrings(t, admin, "SELECT schemaname FROM pg_tables WHERE tablename = 'restores'"); len(found) != 1 || found[0] != "Media-Stack" {
		t.Errorf("the records are in %q", found)
	}
	if err = restoreInto(t, cfg).CheckRestore(t.Context()); !errors.Is(err, core.ErrRestoreNotEmpty) {
		t.Errorf("CheckRestore of a used schema = %v", err)
	}
}

func ownDatabase(t *testing.T, dsn string) string {
	t.Helper()
	admin, err := db.Open(t.Context(), config.DatabaseConfig{Driver: config.DriverPostgres, DSN: dsn, MaxOpenConns: 1}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	name := "bloom_test_" + strings.ReplaceAll(mustID(t), "-", "")
	backupExec(t, admin, "CREATE DATABASE "+name)
	t.Cleanup(func() {
		// The context of the test has ended here.
		if _, err := admin.Exec("DROP DATABASE " + name + " WITH (FORCE)"); err != nil { //nolint:noctx // See above.
			t.Errorf("drop the database: %v", err)
		}
		_ = admin.Close()
	})
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + name
	return parsed.String()
}

// ownSchema returns the address of a new schema, because other packages use the same
// database at the same time.
func ownSchema(t *testing.T, dsn, name string) string {
	t.Helper()
	admin, err := db.Open(t.Context(), config.DatabaseConfig{Driver: config.DriverPostgres, DSN: dsn, MaxOpenConns: 1}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("bloom_%s_%d", name, os.Getpid())
	backupExec(t, admin, "CREATE SCHEMA "+schema)
	t.Cleanup(func() {
		// The context of the test has ended here.
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil { //nolint:noctx // See above.
			t.Errorf("drop the schema: %v", err)
		}
		_ = admin.Close()
	})
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// sameBackupSchemas keeps a file of one database readable for the other one.
func sameBackupSchemas(t *testing.T, one, other core.BackupSchema) {
	t.Helper()
	describe := func(schema core.BackupSchema) []string {
		var columns []string
		for _, table := range schema.Tables {
			for _, column := range table.Columns {
				columns = append(columns, fmt.Sprintf("%s.%s %s", table.Name, column.Name, column.Kind))
			}
		}
		slices.Sort(columns)
		return columns
	}
	a, b := describe(one), describe(other)
	for _, column := range a {
		if !slices.Contains(b, column) {
			t.Errorf("only one database has %s", column)
		}
	}
	if len(a) != len(b) || one.Version != other.Version {
		t.Errorf("%d and %d columns, versions %d and %d", len(a), len(b), one.Version, other.Version)
	}
}

func TestPostgresBackupSchedule(t *testing.T) {
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping the schedule of a live PostgreSQL")
	}
	runBackupScheduleSuite(t, func(t *testing.T) config.DatabaseConfig {
		t.Helper()
		return restoreConfig(config.DriverPostgres, ownDatabase(t, dsn))
	})
}
