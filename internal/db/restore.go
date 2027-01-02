package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// restorePlacePrefix begins the name of each private place, after the name of the file
// in SQLite. An operator can find what a killed restore left behind with it.
const restorePlacePrefix = "bloom_restore_"

// restorePlaceName is the whole generated name. A person can give something else a name
// that begins like it, and no restore may remove that.
var restorePlaceName = regexp.MustCompile("^" + restorePlacePrefix + "[0-9a-f]{32}$")

// restoreCleanupLimit bounds the work that removes the private place.
const restoreCleanupLimit = 2 * time.Minute

// LatestSchemaVersion is the newest schema that this version of Bloom knows.
func LatestSchemaVersion() (int64, error) {
	entries, err := migrationsFS.ReadDir("migrations/" + string(config.DriverSQLite))
	if err != nil {
		return 0, fmt.Errorf("list the migrations: %w", err)
	}
	var latest int64
	for _, entry := range entries {
		var version int64
		if _, err := fmt.Sscanf(entry.Name(), "%d_", &version); err != nil {
			return 0, fmt.Errorf("read the version of %s: %w", entry.Name(), err)
		}
		latest = max(latest, version)
	}
	return latest, nil
}

// restorePlace is where a restore builds the database. Nobody else uses it, and the
// destination stays as it is until publish.
type restorePlace interface {
	database() *sql.DB
	// publish gives the finished database its final name, in one step. It fails with
	// core.ErrRestoreNotEmpty when there is a database by now.
	publish(ctx context.Context) error
	// discard removes what publish has not moved.
	discard(ctx context.Context) error
}

// restoreDestination is one kind of database.
type restoreDestination interface {
	check(ctx context.Context) error
	// open makes a private place. It first removes the ones of killed restores.
	open(ctx context.Context, id string) (restorePlace, error)
}

type restoreTarget struct {
	destination restoreDestination
	driver      config.Driver
	logger      *slog.Logger
}

// NewBackupTarget returns the configured database as the destination of a restore.
func NewBackupTarget(cfg config.DatabaseConfig, logger *slog.Logger) (core.BackupTarget, error) {
	if logger == nil {
		return nil, ErrDatabaseLoggerRequired
	}
	target := &restoreTarget{driver: cfg.Driver, logger: logger}
	switch cfg.Driver {
	case config.DriverSQLite:
		target.destination = sqliteDestination{cfg: cfg, logger: logger}
	case config.DriverPostgres:
		target.destination = postgresDestination{cfg: cfg, logger: logger}
	default:
		return nil, fmt.Errorf("unsupported database driver %q", cfg.Driver)
	}
	return target, nil
}

func (r *restoreTarget) CheckRestore(ctx context.Context) error { return r.destination.check(ctx) }

func (r *restoreTarget) Restore(
	ctx context.Context, schema core.BackupSchema, restore core.Restore, load func(core.AddRecord) error,
) (err error) {
	schema, load = withoutUnsaved(schema, load)
	place, err := r.destination.open(ctx, strings.ReplaceAll(restore.ID, "-", ""))
	if err != nil {
		return err
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreCleanupLimit)
		defer cancel()
		err = errors.Join(err, place.discard(closing))
	}()
	if err := r.build(ctx, place.database(), schema, restore, load); err != nil {
		return err
	}
	return place.publish(ctx)
}

// withoutUnsaved leaves out the tables that no backup of this version has. After a step back,
// an older version does not know them as such, and writes them into its file.
func withoutUnsaved(schema core.BackupSchema, load func(core.AddRecord) error) (core.BackupSchema, func(core.AddRecord) error) {
	schema.Tables = slices.DeleteFunc(slices.Clone(schema.Tables), func(table core.BackupTable) bool {
		return slices.Contains(unsavedTables, table.Name)
	})
	return schema, func(add core.AddRecord) error {
		return load(func(ctx context.Context, table core.BackupTable, values []any) error {
			if slices.Contains(unsavedTables, table.Name) {
				return nil
			}
			return add(ctx, table, values)
		})
	}
}

// build makes the complete database: the schema of the backup, its records, the upgrade
// to this version, and the record of the restore.
func (r *restoreTarget) build(
	ctx context.Context, pool *sql.DB, schema core.BackupSchema, restore core.Restore, load func(core.AddRecord) error,
) error {
	source, err := r.buildSchema(ctx, pool, schema)
	if err != nil {
		return err
	}
	r.logger.InfoContext(ctx, "adding the records", "schema_version", schema.Version)
	loader := &recordLoader{pool: pool, driver: r.driver, columns: source.dialect.columns, added: map[string]int64{}}
	if err := load(loader.add); err != nil {
		return err
	}
	if err := loader.flush(ctx); err != nil {
		return err
	}
	if err := compareCounts(ctx, pool, schema, loader.added); err != nil {
		return err
	}
	r.logger.InfoContext(ctx, "records restored", "schema_version", schema.Version)
	if err := MigrateWithLogger(ctx, pool, r.driver, r.logger); err != nil {
		return err
	}
	return recordRestore(ctx, pool, r.driver, restore)
}

// buildSchema makes the tables of the version of the backup, compares them with the ones
// in the file, and takes out what the migrations put into them.
func (r *restoreTarget) buildSchema(ctx context.Context, pool *sql.DB, schema core.BackupSchema) (*backupSource, error) {
	source, err := newBackupSource(pool, r.driver, slog.New(slog.DiscardHandler)) // Its warnings are about a backup.
	if err != nil {
		return nil, err
	}
	provider, err := newProvider(r.driver, pool)
	if err != nil {
		return nil, err
	}
	if _, err = provider.UpTo(ctx, schema.Version); err != nil {
		return nil, fmt.Errorf("build the schema of the backup: %w", err)
	}
	err = source.ReadSnapshot(ctx, func(snapshot core.BackupSnapshot) error { return sameSchema(snapshot.Schema(), schema) })
	if err != nil {
		return nil, err
	}
	for _, table := range slices.Backward(schema.Tables) {
		statement := "DELETE FROM " + quoteIdentifier(table.Name) //nolint:gosec // sameSchema compared the names, and they are quoted.
		if _, err := pool.ExecContext(ctx, statement); err != nil {
			return nil, fmt.Errorf("clear %s: %w", table.Name, err)
		}
	}
	return source, nil
}

// compareCounts reads back what the statements added.
func compareCounts(ctx context.Context, pool *sql.DB, schema core.BackupSchema, added map[string]int64) error {
	for _, table := range schema.Tables {
		var found int64
		statement := "SELECT count(*) FROM " + quoteIdentifier(table.Name)
		if err := pool.QueryRowContext(ctx, statement).Scan(&found); err != nil {
			return fmt.Errorf("count the records of %s: %w", table.Name, err)
		}
		if found != added[table.Name] {
			return fmt.Errorf("table %s has %d records, and the backup %d", table.Name, found, added[table.Name])
		}
	}
	return nil
}

func recordRestore(ctx context.Context, pool *sql.DB, driver config.Driver, restore core.Restore) error {
	var created, restored any = core.NormalizeTime(restore.BackupCreatedAt), core.NormalizeTime(restore.RestoredAt)
	if driver == config.DriverSQLite {
		created, restored = formatSQLiteTime(restore.BackupCreatedAt), formatSQLiteTime(restore.RestoredAt)
	}
	_, err := pool.ExecContext(ctx, "INSERT INTO restores (id, backup_created_at, restored_at) VALUES ($1, $2, $3)", restore.ID, created, restored)
	if err != nil {
		return fmt.Errorf("record the restore: %w", err)
	}
	return nil
}

// sameSchema compares the tables of the file with the ones of its version. The
// columns can have another order, because the databases add some differently.
func sameSchema(built, file core.BackupSchema) error {
	kinds := func(schema core.BackupSchema) map[string]core.BackupKind {
		found := make(map[string]core.BackupKind)
		for _, table := range schema.Tables {
			found[table.Name] = ""
			for _, column := range table.Columns {
				found[table.Name+"."+column.Name] = column.Kind
			}
		}
		return found
	}
	want, got := kinds(built), kinds(file)
	for name, kind := range want {
		if found, ok := got[name]; !ok || found != kind {
			return fmt.Errorf("%w: %s is %q and must be %q", core.ErrRestoreDamaged, name, found, kind)
		}
	}
	if len(want) != len(got) {
		return fmt.Errorf("%w: it has tables or columns that its version does not have", core.ErrRestoreDamaged)
	}
	return nil
}
