package db

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// NewAccountMediaUserStores returns account-to-media-user persistence for one engine.
func NewAccountMediaUserStores(
	pool *sql.DB, driver config.Driver,
) (core.AccountMediaUserReader, core.AccountMediaUserMatcher, error) {
	if pool == nil {
		return nil, nil, fmt.Errorf("account media user stores: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		adapter := newSQLiteAccountMediaUsers(pool)
		return adapter, adapter, nil
	case config.DriverPostgres:
		adapter := newPostgresAccountMediaUsers(pool)
		return adapter, adapter, nil
	default:
		return nil, nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// NewMediaServerAccountLinkReader returns the per-server account-link read for one engine.
func NewMediaServerAccountLinkReader(pool *sql.DB, driver config.Driver) (core.MediaServerAccountLinkReader, error) {
	reader, _, err := NewAccountMediaUserStores(pool, driver)
	if err != nil {
		return nil, err
	}
	links, ok := reader.(core.MediaServerAccountLinkReader)
	if !ok {
		return nil, errors.New("media server account links are unavailable")
	}
	return links, nil
}

func validateAccountMediaUserQuery(accountID, mediaServerID string) error {
	if !core.ValidID(accountID) || !core.ValidID(mediaServerID) {
		return core.ErrInvalidArgument
	}
	return nil
}

func validateAccountMediaUserList(accountID string, limit int) error {
	if !core.ValidID(accountID) || limit < 1 || limit > core.MaxAccountMediaUsers {
		return core.ErrInvalidArgument
	}
	return nil
}
