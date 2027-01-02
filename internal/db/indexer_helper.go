package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type indexerHelper struct {
	sqlite   *sqlite.Queries
	postgres *postgres.Queries
}

// NewIndexerHelperStore constructs the store of the helper for bot checks for one engine.
func NewIndexerHelperStore(pool *sql.DB, driver config.Driver) (core.IndexerHelperStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("indexer helper store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return &indexerHelper{sqlite: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return &indexerHelper{postgres: postgres.New(pool)}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *indexerHelper) IndexerHelper(ctx context.Context) (core.IndexerHelper, error) {
	helper, err := s.read(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return core.IndexerHelper{}, core.ErrNotFound
	}
	if err != nil {
		return core.IndexerHelper{}, fmt.Errorf("get indexer helper: %w", err)
	}
	return helper, nil
}

func (s *indexerHelper) read(ctx context.Context) (core.IndexerHelper, error) {
	if s.sqlite == nil {
		row, err := s.postgres.GetIndexerHelper(ctx)
		return core.IndexerHelper{ID: row.ID, Address: row.Address, ChangedAt: core.NormalizeTime(row.ChangedAt)}, err
	}
	row, err := s.sqlite.GetIndexerHelper(ctx)
	if err != nil {
		return core.IndexerHelper{}, err
	}
	changedAt, err := parseSQLiteTime(row.ChangedAt)
	return core.IndexerHelper{ID: row.ID, Address: row.Address, ChangedAt: changedAt}, err
}

func (s *indexerHelper) SaveIndexerHelper(ctx context.Context, helper core.IndexerHelper) error {
	if !core.ValidID(helper.ID) || helper.Address == "" || helper.ChangedAt.IsZero() {
		return core.ErrInvalidArgument
	}
	var err error
	if s.sqlite != nil {
		err = s.sqlite.SaveIndexerHelper(ctx, sqlite.SaveIndexerHelperParams{ID: helper.ID, Address: helper.Address, ChangedAt: formatSQLiteTime(helper.ChangedAt)})
	} else {
		err = s.postgres.SaveIndexerHelper(ctx, postgres.SaveIndexerHelperParams{ID: helper.ID, Address: helper.Address, ChangedAt: core.NormalizeTime(helper.ChangedAt)})
	}
	if err != nil {
		return fmt.Errorf("save indexer helper: %w", err)
	}
	return s.forgetPasses(ctx)
}

// forgetPasses takes away what the helper before has got: a pass belongs to its browser and its
// public address.
func (s *indexerHelper) forgetPasses(ctx context.Context) error {
	if s.postgres != nil {
		return passError("delete", s.postgres.DeleteIndexerPasses(ctx))
	}
	return passError("delete", s.sqlite.DeleteIndexerPasses(ctx))
}

func (s *indexerHelper) DeleteIndexerHelper(ctx context.Context) error {
	var err error
	if s.sqlite != nil {
		err = s.sqlite.DeleteIndexerHelper(ctx)
	} else {
		err = s.postgres.DeleteIndexerHelper(ctx)
	}
	if err != nil {
		return fmt.Errorf("delete indexer helper: %w", err)
	}
	return s.forgetPasses(ctx)
}
