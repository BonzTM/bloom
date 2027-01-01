package db

import (
	"database/sql"
	"fmt"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// NewMediaUserLockStore returns shared media-user locks for one engine.
func NewMediaUserLockStore(pool *sql.DB, driver config.Driver) (core.MediaUserLockStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("media user lock store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSqliteUserLocks(pool), nil
	case config.DriverPostgres:
		return newPostgresUserLocks(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}
