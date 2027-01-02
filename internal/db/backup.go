package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// migrationTable holds the version of the schema. A restore builds the schema
// itself, so the version is in the backup and the table is not.
const migrationTable = "goose_db_version"

// backupTables are the tables whose records are in a backup. A backup of a schema
// that has another one fails. Who adds a table decides here how it is restored: an
// ordinary one needs only its name.
var backupTables = []string{
	"account_contacts", "account_email_confirmations", "account_identities",
	"account_media_match_blocks", "account_media_users", "account_notification_preferences",
	"account_request_quotas", "account_roles", "account_username_migration_backup", "accounts", "api_keys",
	"backup_files", "backup_schedule", "blocked_releases",
	"calendar_dates", "calendar_reader", "calendar_titles",
	"alert_channels", "alert_watch", "alerts",
	"connection_health", "definition_sets", "definition_source", "definitions", "deleted_watches",
	"download_clients", "download_managers", "downloads", "import_uploads", "imports",
	"indexer_helper", "indexer_site_definitions", "indexer_site_logins", "indexer_site_uses", "indexer_sites",
	"invite_libraries", "invite_provisioning_failures", "invite_redemptions", "invites",
	"library_episode_files", "library_item_genres", "library_items", "library_syncs",
	"library_title_records", "library_title_stays", "media_server_exclusions", "media_servers",
	"media_user_expiries", "media_user_locks", "media_user_password_resets", "metadata_providers",
	"module_switches", "notification_channel_subscriptions", "notification_channels", "notification_event_recipients",
	"notification_events", "notification_messages", "notification_outbox",
	"playback_notification_emissions", "problem_report_comments", "problem_reports",
	"release_results", "release_search_sites", "release_searches",
	"request_profile_tags", "request_profiles", "request_seasons", "requests", "restores", "role_permissions",
	"role_request_quotas", "roles", "sessions", "title_availability_subscriptions",
	"title_subscription_kinds", "trail_steps", "watch_positions", "watch_segments", "watches",
}

// unsavedTables are in no backup, and empty after a restore: what they have is soon made anew.
// A session at a site is a credential that a file of last month should not have.
var unsavedTables = []string{"indexer_site_sessions", "indexer_site_passes"}

// backupLockWait bounds the wait for a migration that runs at the same time.
const backupLockWait = 30 * time.Second

var errNotBloom = errors.New("the database has no tables of Bloom; check BLOOM_DB_DRIVER and BLOOM_DB_DSN")

type backupSource struct {
	pool    *sql.DB
	driver  config.Driver
	dialect backupDialect
	latest  int64
	logger  *slog.Logger
}

// NewBackupSource returns the reader of every record of one moment.
func NewBackupSource(pool *sql.DB, driver config.Driver, logger *slog.Logger) (core.BackupSource, error) {
	return newBackupSource(pool, driver, logger)
}

func newBackupSource(pool *sql.DB, driver config.Driver, logger *slog.Logger) (*backupSource, error) {
	if pool == nil || logger == nil {
		return nil, errors.New("backup source: a database pool and a logger are required")
	}
	dialect, err := backupDialectOf(driver)
	if err != nil {
		return nil, err
	}
	provider, err := newProvider(driver, pool)
	if err != nil {
		return nil, err
	}
	migrations := provider.ListSources()
	return &backupSource{
		pool: pool, driver: driver, dialect: dialect, logger: logger,
		latest: migrations[len(migrations)-1].Version,
	}, nil
}

// ReadSnapshot reads in one transaction that never writes. PostgreSQL and SQLite with
// its write-ahead log let others write meanwhile, and the transaction does not see it.
func (s *backupSource) ReadSnapshot(ctx context.Context, read func(core.BackupSnapshot) error) (err error) {
	locked, err := s.prepare(ctx)
	if err != nil {
		return err
	}
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin the snapshot: %w", err)
	}
	defer func() {
		if endErr := tx.Rollback(); endErr != nil && !errors.Is(endErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("end the snapshot: %w", endErr))
		}
	}()
	if s.driver == config.DriverPostgres {
		if err = lockBackupTables(ctx, tx, locked); err != nil {
			return err
		}
	}
	schema, err := s.readSchema(ctx, tx, locked)
	if err != nil {
		return err
	}
	return read(&backupSnapshot{tx: tx, driver: s.driver, schema: schema})
}

// prepare returns the tables as they are before the snapshot.
func (s *backupSource) prepare(ctx context.Context) ([]string, error) {
	migrated, err := migrationVersionTableExists(ctx, s.pool, s.driver)
	if err != nil {
		return nil, err
	}
	if !migrated {
		return nil, errNotBloom
	}
	if s.driver == config.DriverSQLite {
		if err := s.warnAboutWaitingWrites(ctx); err != nil {
			return nil, err
		}
	}
	return s.listTables(ctx, s.pool)
}

func (s *backupSource) warnAboutWaitingWrites(ctx context.Context) error {
	var mode string
	if err := s.pool.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return fmt.Errorf("read the journal mode: %w", err)
	}
	if !strings.EqualFold(mode, "wal") {
		s.logger.WarnContext(ctx, "SQLite has no write-ahead log, so nothing can be written during the backup; "+
			"add _pragma=journal_mode(WAL) to BLOOM_DB_DSN", "journal_mode", mode)
	}
	return nil
}

// lockBackupTables keeps a migration from rewriting a table that the snapshot has not
// read yet. PostgreSQL would then show it as empty. The snapshot begins with the first
// query after the locks. They do not stop anyone from reading or writing records.
func lockBackupTables(ctx context.Context, tx *sql.Tx, tables []string) error {
	quoted := make([]string, 0, len(tables))
	for _, table := range tables {
		quoted = append(quoted, quoteIdentifier(table))
	}
	wait := fmt.Sprintf("SET LOCAL lock_timeout = %d", backupLockWait.Milliseconds())
	if _, err := tx.ExecContext(ctx, wait); err != nil {
		return fmt.Errorf("limit the wait for the tables: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "LOCK TABLE "+strings.Join(quoted, ", ")+" IN ACCESS SHARE MODE"); err != nil {
		return fmt.Errorf("lock the tables against a migration: %w", err)
	}
	return nil
}

func (s *backupSource) readSchema(ctx context.Context, tx *sql.Tx, locked []string) (core.BackupSchema, error) {
	schema := core.BackupSchema{}
	err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(version_id), 0) FROM "+migrationTable+" WHERE is_applied = TRUE").Scan(&schema.Version)
	if err != nil {
		return schema, fmt.Errorf("read the version of the schema: %w", err)
	}
	if schema.Version == 0 {
		return schema, errNotBloom
	}
	names, err := s.listTables(ctx, tx)
	if err != nil {
		return schema, err
	}
	if !slices.Equal(names, locked) {
		return schema, errors.New("the tables changed while the backup began; try again")
	}
	names = slices.DeleteFunc(names, func(name string) bool { return name == migrationTable || slices.Contains(unsavedTables, name) })
	if schema.Version == s.latest {
		if err = checkBackupTables(names); err != nil {
			return schema, err
		}
	}
	references, err := queryPairs(ctx, tx, s.dialect.references)
	if err != nil {
		return schema, fmt.Errorf("read the references: %w", err)
	}
	if names, err = parentsFirst(names, references); err != nil {
		return schema, err
	}
	for _, name := range names {
		table, err := s.readTable(ctx, tx, name)
		if err != nil {
			return schema, err
		}
		schema.Tables = append(schema.Tables, table)
	}
	return schema, nil
}

// checkBackupTables compares the tables of this version with the list. The tables of
// another version are all in the backup, and that version knows them.
func checkBackupTables(names []string) error {
	var errs []error
	for _, name := range names {
		if !slices.Contains(backupTables, name) {
			errs = append(errs, fmt.Errorf("table %q is not one that Bloom can restore", name))
		}
	}
	for _, name := range backupTables {
		if !slices.Contains(names, name) {
			errs = append(errs, fmt.Errorf("table %q is missing in the database", name))
		}
	}
	return errors.Join(errs...)
}

// parentsFirst puts each table after the ones that it refers to: it takes the tables
// whose parents are all placed, until none is left.
func parentsFirst(names []string, references [][2]string) ([]string, error) {
	ordered := make([]string, 0, len(names))
	waiting := slices.Clone(names)
	for len(waiting) > 0 {
		before := len(ordered)
		waiting = slices.DeleteFunc(waiting, func(name string) bool {
			for _, pair := range references {
				if pair[0] == name && !slices.Contains(ordered, pair[1]) {
					return false
				}
			}
			ordered = append(ordered, name)
			return true
		})
		if len(ordered) == before {
			return nil, fmt.Errorf("the tables %q refer to each other, so no order can restore them", waiting)
		}
	}
	return ordered, nil
}

func (s *backupSource) readTable(ctx context.Context, tx *sql.Tx, name string) (core.BackupTable, error) {
	table := core.BackupTable{Name: name}
	columns, err := queryPairs(ctx, tx, s.dialect.columns, name)
	if err != nil {
		return table, fmt.Errorf("read the columns of %s: %w", name, err)
	}
	for _, column := range columns {
		kind, known := s.dialect.kinds[column[1]]
		if !known {
			return table, fmt.Errorf("column %s.%s has the type %q, which a backup cannot hold", name, column[0], column[1])
		}
		if sqliteSessionExpiry(s.driver, name, column[0]) {
			kind = core.BackupText
		}
		table.Columns = append(table.Columns, core.BackupColumn{Name: column[0], Kind: kind})
	}
	return table, nil
}

type backupSnapshot struct {
	tx     *sql.Tx
	driver config.Driver
	schema core.BackupSchema
}

func (s *backupSnapshot) Schema() core.BackupSchema { return s.schema }

func (s *backupSnapshot) ReadRecords(ctx context.Context, table core.BackupTable, add func([]any) error) (err error) {
	columns := make([]string, 0, len(table.Columns))
	for _, column := range table.Columns {
		columns = append(columns, quoteIdentifier(column.Name))
	}
	//nolint:gosec // The names come from the catalog of the same database, and they are quoted.
	rows, err := s.tx.QueryContext(ctx, "SELECT "+strings.Join(columns, ", ")+" FROM "+quoteIdentifier(table.Name))
	if err != nil {
		return fmt.Errorf("read %s: %w", table.Name, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values, targets := make([]any, len(columns)), make([]any, len(columns))
	for index := range values {
		targets[index] = &values[index]
	}
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return fmt.Errorf("read a record of %s: %w", table.Name, err)
		}
		if err := s.convert(table, values); err != nil {
			return err
		}
		if err := add(values); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *backupSnapshot) convert(table core.BackupTable, values []any) error {
	for index, column := range table.Columns {
		value := values[index]
		if number, ok := value.(int64); ok && sqliteSessionExpiry(s.driver, table.Name, column.Name) {
			value = time.UnixMicro(number)
		}
		converted, err := backupValue(column.Kind, value)
		if err != nil {
			return fmt.Errorf("column %s.%s: %w", table.Name, column.Name, err)
		}
		values[index] = converted
	}
	return nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, arguments ...any) (*sql.Rows, error)
}

func (s *backupSource) listTables(ctx context.Context, from queryer) ([]string, error) {
	pairs, err := queryPairs(ctx, from, s.dialect.tables)
	if err != nil {
		return nil, fmt.Errorf("list the tables: %w", err)
	}
	names := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		names = append(names, pair[0])
	}
	return names, nil
}

func queryPairs(ctx context.Context, from queryer, query string, arguments ...any) (pairs [][2]string, err error) {
	rows, err := from.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var pair [2]string
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			return nil, err
		}
		pairs = append(pairs, pair)
	}
	return pairs, rows.Err()
}

func quoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
