package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// sqliteSideFiles are what SQLite can put beside a database. A log that is left from an
// old database would be applied to a new one with the same name.
var sqliteSideFiles = []string{"-wal", "-shm", "-journal"}

// sqliteDestination is a file that does not exist yet.
type sqliteDestination struct {
	cfg    config.DatabaseConfig
	logger *slog.Logger
}

// sqliteFileName returns the name in a DSN, as SQLite gets it, its path for the operating
// system, and the settings behind it.
func sqliteFileName(dsn string) (name, path, settings string, err error) {
	name, settings, _ = strings.Cut(sqliteDSNFileURI(dsn), "?")
	path = name
	if rest, isURI := strings.CutPrefix(name, "file:"); isURI {
		parsed, parseErr := url.Parse("file:" + rest)
		if parseErr != nil {
			return "", "", "", fmt.Errorf("read the file name in BLOOM_DB_DSN: %w", parseErr)
		}
		if path = parsed.Path; path == "" {
			if path, err = url.PathUnescape(parsed.Opaque); err != nil {
				return "", "", "", fmt.Errorf("read the file name in BLOOM_DB_DSN: %w", err)
			}
		}
	}
	if path == "" || path == ":memory:" || strings.Contains(settings, "mode=memory") {
		return "", "", "", errors.New("a restore needs a file in BLOOM_DB_DSN")
	}
	return name, path, settings, nil
}

// check never opens an existing file, because that alone can change it.
func (d sqliteDestination) check(context.Context) error {
	_, path, _, err := sqliteFileName(d.cfg.DSN)
	if err != nil {
		return err
	}
	return fileIsFree(path)
}

func fileIsFree(path string) error {
	for _, side := range append([]string{""}, sqliteSideFiles...) {
		_, err := os.Lstat(path + side)
		if err == nil {
			return fmt.Errorf("%w: %s exists; move it away", core.ErrRestoreNotEmpty, path+side)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("look for the database file: %w", err)
		}
	}
	return nil
}

func (d sqliteDestination) open(ctx context.Context, id string) (restorePlace, error) {
	name, path, settings, err := sqliteFileName(d.cfg.DSN)
	if err != nil {
		return nil, err
	}
	if err = d.removeOld(ctx, path); err != nil {
		return nil, err
	}
	suffix := "." + restorePlacePrefix + id
	pool, err := Open(ctx, d.privateConfig(name+suffix, settings), d.logger)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("make the new database: %w", err), removeDatabaseFile(path+suffix))
	}
	return &sqlitePlace{pool: pool, file: path + suffix, destination: path, logger: d.logger}, nil
}

// privateConfig keeps one connection, which holds SQLite's own lock on the file until it
// is closed. Another restore can so tell a file in use from one that was left behind.
func (d sqliteDestination) privateConfig(name, settings string) config.DatabaseConfig {
	cfg := d.cfg
	cfg.DSN = name + "?" + strings.TrimPrefix(settings+"&_pragma=locking_mode(EXCLUSIVE)", "&")
	cfg.MaxOpenConns, cfg.MaxIdleConns, cfg.ConnMaxLifetime, cfg.ConnMaxIdleTime = 1, 1, 0, 0
	return cfg
}

// removeOld removes the files of restores that were killed.
func (d sqliteDestination) removeOld(ctx context.Context, path string) error {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("look for unfinished restores: %w", err)
	}
	for _, entry := range entries {
		name, isBeside := strings.CutPrefix(entry.Name(), filepath.Base(path)+".")
		if !isBeside || !restorePlaceName.MatchString(name) {
			continue
		}
		old := filepath.Join(filepath.Dir(path), entry.Name())
		if d.inUse(ctx, old) {
			continue
		}
		if err := removeDatabaseFile(old); err != nil {
			return fmt.Errorf("remove an unfinished restore: %w", err)
		}
		d.logger.InfoContext(ctx, "removed an unfinished restore", "file", old)
	}
	return nil
}

func (d sqliteDestination) inUse(ctx context.Context, file string) bool {
	pool, err := openPool("sqlite", "file:"+(&url.URL{Path: file}).EscapedPath()+"?_pragma=busy_timeout(0)&_pragma=locking_mode(EXCLUSIVE)")
	if err != nil {
		return true
	}
	defer func() { _ = pool.Close() }()                                          // The file is removed, or stays as it is.
	_, err = queryPairs(ctx, pool, "SELECT name, '' FROM sqlite_master LIMIT 1") // A read asks for the lock.
	return errors.Is(err, core.ErrDatabaseBusy)
}

type sqlitePlace struct {
	pool        *sql.DB
	file        string
	destination string
	logger      *slog.Logger
	closed      bool
}

func (p *sqlitePlace) database() *sql.DB { return p.pool }

// publish closes the database, so that all of it is in one file on the disk. A hard link
// then gives it the final name, and fails when somebody has that name.
func (p *sqlitePlace) publish(ctx context.Context) error {
	if err := p.close(); err != nil {
		return err
	}
	if log, err := os.Stat(p.file + "-wal"); err == nil && log.Size() > 0 {
		return errors.New("the new database still has a write-ahead log after it was closed")
	}
	if err := syncFile(p.file); err != nil {
		return err
	}
	if err := fileIsFree(p.destination); err != nil {
		return err
	}
	if err := os.Link(p.file, p.destination); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s exists by now", core.ErrRestoreNotEmpty, p.destination)
		}
		return fmt.Errorf("give the new database its name; the file system must allow hard links: %w", err)
	}
	// The name is there from now on. Without this it could be lost in a power failure.
	if err := syncFile(filepath.Dir(p.destination)); err != nil {
		p.logger.WarnContext(ctx, "the folder of the new database could not be written to the disk at once", "error", err)
	}
	return nil
}

func (p *sqlitePlace) close() error {
	if p.closed {
		return nil
	}
	p.closed = true
	if err := p.pool.Close(); err != nil {
		return fmt.Errorf("close the new database: %w", err)
	}
	return nil
}

func (p *sqlitePlace) discard(context.Context) error {
	return errors.Join(p.close(), removeDatabaseFile(p.file))
}

func syncFile(path string) (err error) {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("write the database to the disk: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err := file.Sync(); err != nil {
		return fmt.Errorf("write the database to the disk: %w", err)
	}
	return nil
}

func removeDatabaseFile(path string) error {
	var errs []error
	for _, side := range append([]string{""}, sqliteSideFiles...) {
		if err := os.Remove(path + side); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
