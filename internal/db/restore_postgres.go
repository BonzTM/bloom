package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

const (
	postgresDuplicateTable = "42P07"
	postgresUniqueName     = "23505" // The same, when the other transaction was still open.
	postgresNoPrivilege    = "42501"
	// placeLock is the advisory lock of a private schema. It ends with its connection,
	// also when the process is killed.
	placeLock = "hashtextextended($1, 0)"
)

// postgresDestination is a schema without a table of Bloom. Other tables can be there.
type postgresDestination struct {
	cfg    config.DatabaseConfig
	logger *slog.Logger
}

func (d postgresDestination) check(ctx context.Context) (err error) {
	pool, err := Open(ctx, d.cfg, d.logger)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	return schemaIsFree(ctx, pool, "")
}

// schemaIsFree looks into the current schema when the name is empty.
func schemaIsFree(ctx context.Context, from queryer, schema string) error {
	found, err := queryPairs(ctx, from, `SELECT relname, '' FROM pg_class
		WHERE relkind IN ('r', 'v', 'p', 'm', 'f') AND relnamespace = (
			SELECT oid FROM pg_namespace WHERE nspname = COALESCE(NULLIF($1, ''), current_schema()))`, schema)
	if err != nil {
		return fmt.Errorf("look into the database: %w", err)
	}
	for _, name := range found {
		if name[0] == migrationTable || slices.Contains(backupTables, name[0]) || slices.Contains(unsavedTables, name[0]) {
			return fmt.Errorf("%w: it has the table %s", core.ErrRestoreNotEmpty, name[0])
		}
	}
	return nil
}

func (d postgresDestination) open(ctx context.Context, id string) (_ restorePlace, err error) {
	place := &postgresPlace{name: restorePlacePrefix + id}
	parsed, err := pgx.ParseConfig(d.cfg.DSN)
	if err != nil {
		return nil, errors.New("read BLOOM_DB_DSN: it is not valid") // The reason could show a password.
	}
	if place.destination, err = d.prepare(ctx, place.name); err != nil {
		return nil, err
	}
	parsed.RuntimeParams["search_path"] = place.name
	parsed.AfterConnect = func(ctx context.Context, conn *pgconn.PgConn) error { return inSchema(ctx, conn, place.name) }
	cfg := d.cfg
	cfg.DSN = stdlib.RegisterConnConfig(parsed)
	place.registered = cfg.DSN
	cfg.MaxOpenConns = max(cfg.MaxOpenConns, 2) // One holds the lock.
	if place.pool, err = Open(ctx, cfg, d.logger); err == nil {
		place.holder, err = place.pool.Conn(ctx)
	}
	if err == nil {
		_, err = place.holder.ExecContext(ctx, "SELECT pg_advisory_lock("+placeLock+")", place.name)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open the private schema: %w", err), place.discard(ctx), d.dropEmpty(ctx, place.name))
	}
	return place, nil
}

// inSchema refuses a connection that does not use the private schema. A pooler that
// shares connections can ignore the setting, and the records would land in the schema of
// Bloom.
func inSchema(ctx context.Context, conn *pgconn.PgConn, name string) error {
	result := conn.ExecParams(ctx, "SELECT current_schema()", nil, nil, nil, nil).Read()
	if result.Err != nil {
		return fmt.Errorf("read the schema of a new connection: %w", result.Err)
	}
	if len(result.Rows) != 1 || string(result.Rows[0][0]) != name {
		return errors.New("the connection does not keep its settings; a restore needs the address of PostgreSQL itself in BLOOM_DB_DSN, without a pooler")
	}
	return nil
}

// dropEmpty removes a private schema that no connection could use.
func (d postgresDestination) dropEmpty(ctx context.Context, name string) error {
	pool, err := Open(ctx, d.cfg, d.logger)
	if err != nil {
		return err
	}
	_, err = pool.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+quoteIdentifier(name))
	return errors.Join(err, pool.Close())
}

// prepare removes old private schemas, makes a new one, and returns the name of the
// schema that Bloom uses.
func (d postgresDestination) prepare(ctx context.Context, name string) (destination string, err error) {
	cfg := d.cfg
	cfg.MaxOpenConns = max(cfg.MaxOpenConns, 2) // One holds the lock of an old schema.
	pool, err := Open(ctx, cfg, d.logger)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	if err = pool.QueryRowContext(ctx, "SELECT current_schema()").Scan(&destination); err != nil {
		return "", fmt.Errorf("read the schema of BLOOM_DB_DSN: %w", err)
	}
	if err = d.removeOld(ctx, pool); err != nil {
		return "", err
	}
	if _, err = pool.ExecContext(ctx, "CREATE SCHEMA "+quoteIdentifier(name)); hasPostgresCode(err, postgresNoPrivilege) {
		return "", fmt.Errorf("the database user must be allowed to create a schema; "+
			"an administrator can run GRANT CREATE ON DATABASE for it: %w", err)
	}
	if err != nil {
		return "", fmt.Errorf("make the private schema: %w", err)
	}
	return destination, nil
}

// removeOld removes the private schemas of restores that were killed. One in use has a
// lock.
func (d postgresDestination) removeOld(ctx context.Context, pool *sql.DB) error {
	old, err := queryPairs(ctx, pool, `SELECT nspname, '' FROM pg_namespace
		WHERE starts_with(nspname, $1) AND pg_has_role(nspowner, 'USAGE')`, restorePlacePrefix)
	if err != nil {
		return fmt.Errorf("look for unfinished restores: %w", err)
	}
	for _, schema := range old {
		if !restorePlaceName.MatchString(schema[0]) {
			continue
		}
		if err := d.removeUnused(ctx, pool, schema[0]); err != nil {
			return fmt.Errorf("remove the unfinished restore %s: %w", schema[0], err)
		}
	}
	return nil
}

func (d postgresDestination) removeUnused(ctx context.Context, pool *sql.DB, schema string) error {
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // After a commit there is nothing to roll back.
	var unused bool
	if err := tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock("+placeLock+")", schema).Scan(&unused); err != nil || !unused {
		return err
	}
	if err := dropPrivateSchema(ctx, pool, schema); err != nil {
		return err
	}
	d.logger.InfoContext(ctx, "removed an unfinished restore", "schema", schema)
	return tx.Commit()
}

// dropPrivateSchema drops one table at a time. All of them in one statement need more than
// a thousand locks, and a small server does not have so many.
func dropPrivateSchema(ctx context.Context, pool *sql.DB, schema string) error {
	tables, err := queryPairs(ctx, pool, "SELECT tablename, '' FROM pg_tables WHERE schemaname = $1", schema)
	if err != nil {
		return err
	}
	for _, table := range tables {
		name := quoteIdentifier(schema) + "." + quoteIdentifier(table[0])
		if _, err = pool.ExecContext(ctx, "DROP TABLE IF EXISTS "+name+" CASCADE"); err != nil {
			return err
		}
	}
	_, err = pool.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+quoteIdentifier(schema)+" CASCADE")
	return err
}

type postgresPlace struct {
	pool              *sql.DB
	holder            *sql.Conn
	name, destination string
	registered        string
	published         bool
}

func (p *postgresPlace) database() *sql.DB { return p.pool }

// publish moves every table and view in one transaction. Indexes, constraints and
// sequences go with their table. The table with the version of the schema goes first,
// because each Bloom makes it first. So when two come at the same time, the unique name
// lets only one of them through.
func (p *postgresPlace) publish(ctx context.Context) error {
	tx, err := p.pool.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("publish the restored database: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // After a commit there is nothing to roll back.
	if _, err = tx.ExecContext(ctx, fmt.Sprintf("SET LOCAL lock_timeout = %d", backupLockWait.Milliseconds())); err == nil {
		err = p.moveAll(ctx, tx)
	}
	if err == nil {
		err = tx.Commit()
	}
	if hasPostgresCode(err, postgresDuplicateTable) || hasPostgresCode(err, postgresUniqueName) {
		return fmt.Errorf("%w: another Bloom has made its tables by now", core.ErrRestoreNotEmpty)
	}
	if err != nil {
		return fmt.Errorf("publish the restored database: %w", err)
	}
	p.published = true
	return nil
}

func (p *postgresPlace) moveAll(ctx context.Context, tx *sql.Tx) error {
	if err := schemaIsFree(ctx, tx, p.destination); err != nil {
		return err
	}
	objects, err := queryPairs(ctx, tx, `SELECT relname, CASE relkind WHEN 'v' THEN 'VIEW' ELSE 'TABLE' END FROM pg_class
		WHERE relkind IN ('r', 'v') AND relnamespace = $1::regnamespace ORDER BY relname <> $2, relkind, relname`, p.name, migrationTable)
	if err != nil {
		return fmt.Errorf("list the restored tables: %w", err)
	}
	for _, object := range objects {
		//nolint:gosec // The names come from the catalog of the same database, and they are quoted.
		statement := "ALTER " + object[1] + " " + quoteIdentifier(p.name) + "." + quoteIdentifier(object[0]) +
			" SET SCHEMA " + quoteIdentifier(p.destination)
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("move %s: %w", object[0], err)
		}
	}
	// Without CASCADE, this fails when something was not moved.
	_, err = tx.ExecContext(ctx, "DROP SCHEMA "+quoteIdentifier(p.name))
	return err
}

func (p *postgresPlace) discard(ctx context.Context) error {
	var errs []error
	if p.pool != nil && !p.published {
		errs = append(errs, dropPrivateSchema(ctx, p.pool, p.name))
	}
	if p.holder != nil {
		errs = append(errs, p.holder.Close())
	}
	if p.pool != nil {
		errs = append(errs, p.pool.Close())
	}
	stdlib.UnregisterConnConfig(p.registered)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("remove the private schema %s: %w", p.name, err)
	}
	return nil
}

func hasPostgresCode(err error, code string) bool {
	failure, ok := errors.AsType[*pgconn.PgError](err)
	return ok && failure.Code == code
}
