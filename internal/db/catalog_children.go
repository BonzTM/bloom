package db

import (
	"context"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// firstCatalogChild sorts before every child, so a first page starts at the top.
var firstCatalogChild = core.CatalogChildPosition{Number: -1 << 31}

func catalogChildAfter(value *core.CatalogChildPosition) core.CatalogChildPosition {
	if value == nil {
		return firstCatalogChild
	}
	return *value
}

func (s *sqliteCatalogStore) ListCatalogChildren(
	ctx context.Context, query core.CatalogChildQuery,
) ([]core.CatalogItemStats, error) {
	if !query.Valid() {
		return nil, core.ErrInvalidArgument
	}
	after := catalogChildAfter(query.After)
	params := sqlite.ListSeriesSeasonsParams{
		MediaServerID: query.MediaServerID, ParentItemID: query.ParentID, Archived: boolToInt64(query.Archived),
		AfterNumber: after.Number, AfterItemID: after.ItemID, PageSize: int64(query.Limit),
	}
	var rows []sqlite.LibraryItem
	var err error
	if query.ParentType == core.CatalogTypeSeries {
		rows, err = s.q.ListSeriesSeasons(ctx, params)
	} else {
		rows, err = s.q.ListSeasonEpisodes(ctx, sqlite.ListSeasonEpisodesParams(params))
	}
	if err != nil {
		return nil, catalogStoreError("list catalog children", err)
	}
	return sqliteStaleItems(rows)
}

func (s *postgresCatalogStore) ListCatalogChildren(
	ctx context.Context, query core.CatalogChildQuery,
) ([]core.CatalogItemStats, error) {
	if !query.Valid() {
		return nil, core.ErrInvalidArgument
	}
	after := catalogChildAfter(query.After)
	params := postgres.ListSeriesSeasonsParams{
		MediaServerID: query.MediaServerID, ParentItemID: query.ParentID, Archived: query.Archived,
		AfterNumber: after.Number, AfterItemID: after.ItemID, PageSize: int64(query.Limit),
	}
	var rows []postgres.LibraryItem
	var err error
	if query.ParentType == core.CatalogTypeSeries {
		rows, err = s.q.ListSeriesSeasons(ctx, params)
	} else {
		rows, err = s.q.ListSeasonEpisodes(ctx, postgres.ListSeasonEpisodesParams(params))
	}
	if err != nil {
		return nil, catalogStoreError("list catalog children", err)
	}
	return postgresStaleItems(rows)
}
