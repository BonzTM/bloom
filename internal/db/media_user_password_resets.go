package db

import (
	"database/sql"
	"fmt"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// MediaUserPasswordResetStore is the complete password-reset persistence boundary.
type MediaUserPasswordResetStore interface {
	core.MediaUserPasswordResetReader
	core.MediaUserPasswordResetWriter
}

// NewMediaUserPasswordResetStore returns password-reset persistence for one engine.
func NewMediaUserPasswordResetStore(pool *sql.DB, driver config.Driver) (MediaUserPasswordResetStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("media user password reset store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLitePasswordResets(pool), nil
	case config.DriverPostgres:
		return newPostgresPasswordResets(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}
