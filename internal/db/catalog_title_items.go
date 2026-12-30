package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// NewCatalogTitleStore returns the engine's catalog title resolver.
func NewCatalogTitleStore(pool *sql.DB, driver config.Driver) (core.CatalogTitleItems, error) {
	if pool == nil {
		return nil, fmt.Errorf("catalog title store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLiteCatalogStore(pool), nil
	case config.DriverPostgres:
		return newPostgresCatalogStore(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *sqliteCatalogStore) ListCatalogTitleItemIDs(ctx context.Context, query core.CatalogTitleQuery) ([]string, error) {
	if !query.Valid() {
		return nil, core.ErrInvalidArgument
	}
	ids, err := s.q.ListCatalogTitleItemIDs(ctx, sqlite.ListCatalogTitleItemIDsParams{
		MediaServerID: query.MediaServerID, ItemType: query.ItemType(),
		TmdbID: sql.NullInt64{Int64: query.TMDBID, Valid: true}, RowLimit: int64(query.Limit),
	})
	if err != nil {
		return nil, catalogStoreError("list catalog title items", err)
	}
	return ids, nil
}

func (s *postgresCatalogStore) ListCatalogTitleItemIDs(ctx context.Context, query core.CatalogTitleQuery) ([]string, error) {
	if !query.Valid() {
		return nil, core.ErrInvalidArgument
	}
	ids, err := s.q.ListCatalogTitleItemIDs(ctx, postgres.ListCatalogTitleItemIDsParams{
		MediaServerID: query.MediaServerID, ItemType: query.ItemType(),
		TmdbID: sql.NullInt64{Int64: query.TMDBID, Valid: true}, RowLimit: int64(query.Limit),
	})
	if err != nil {
		return nil, catalogStoreError("list catalog title items", err)
	}
	return ids, nil
}

func (s *sqliteCatalogStore) ListTitleCopies(
	ctx context.Context, kind core.MediaKind, tmdbID int64, limit int,
) ([]core.TitleCopy, error) {
	if !kind.Valid() || tmdbID < 1 || limit < 1 || limit > core.MaxTitleCopies {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListTitleCopies(ctx, sqlite.ListTitleCopiesParams{
		ItemType: core.CatalogItemType(kind), TmdbID: sql.NullInt64{Int64: tmdbID, Valid: true}, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, catalogStoreError("list title copies", err)
	}
	copies := make([]core.TitleCopy, 0, len(rows))
	for _, row := range rows {
		copies = append(copies, core.TitleCopy{ItemID: row.ItemID, Server: core.MediaServer{
			ID: row.MediaServerID, Kind: core.MediaServerKind(row.Kind), Name: row.Name,
			BaseURL: row.BaseUrl, PublicURL: row.PublicUrl,
		}})
	}
	return copies, nil
}

func (s *postgresCatalogStore) ListTitleCopies(
	ctx context.Context, kind core.MediaKind, tmdbID int64, limit int,
) ([]core.TitleCopy, error) {
	if !kind.Valid() || tmdbID < 1 || limit < 1 || limit > core.MaxTitleCopies {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListTitleCopies(ctx, postgres.ListTitleCopiesParams{
		ItemType: core.CatalogItemType(kind), TmdbID: sql.NullInt64{Int64: tmdbID, Valid: true}, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, catalogStoreError("list title copies", err)
	}
	copies := make([]core.TitleCopy, 0, len(rows))
	for _, row := range rows {
		copies = append(copies, core.TitleCopy{ItemID: row.ItemID, Server: core.MediaServer{
			ID: row.MediaServerID, Kind: core.MediaServerKind(row.Kind), Name: row.Name,
			BaseURL: row.BaseUrl, PublicURL: row.PublicUrl,
		}})
	}
	return copies, nil
}
