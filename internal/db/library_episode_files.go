package db

import (
	"context"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// sqliteSyncEpisodeFile keeps the episode-file row in step with its catalog item.
func sqliteSyncEpisodeFile(ctx context.Context, q *sqlite.Queries, item core.LibraryItem) error {
	if item.ItemType != "Episode" {
		return nil
	}
	season, first, last, ok := item.EpisodeFile()
	if !ok {
		return catalogStoreError("delete episode file", q.DeleteLibraryEpisodeFile(ctx, sqlite.DeleteLibraryEpisodeFileParams{
			MediaServerID: item.MediaServerID, ItemID: item.ItemID,
		}))
	}
	return catalogStoreError("upsert episode file", q.UpsertLibraryEpisodeFile(ctx, sqlite.UpsertLibraryEpisodeFileParams{
		MediaServerID: item.MediaServerID, ItemID: item.ItemID, SeriesID: item.SeriesID,
		SeasonNumber: int64(season), FirstEpisode: int64(first), LastEpisode: int64(last),
	}))
}

// postgresSyncEpisodeFile keeps the episode-file row in step with its catalog item.
func postgresSyncEpisodeFile(ctx context.Context, q *postgres.Queries, item core.LibraryItem) error {
	if item.ItemType != "Episode" {
		return nil
	}
	season, first, last, ok := item.EpisodeFile()
	if !ok {
		return catalogStoreError("delete episode file", q.DeleteLibraryEpisodeFile(ctx, postgres.DeleteLibraryEpisodeFileParams{
			MediaServerID: item.MediaServerID, ItemID: item.ItemID,
		}))
	}
	return catalogStoreError("upsert episode file", q.UpsertLibraryEpisodeFile(ctx, postgres.UpsertLibraryEpisodeFileParams{
		MediaServerID: item.MediaServerID, ItemID: item.ItemID, SeriesID: item.SeriesID,
		SeasonNumber: season, FirstEpisode: first, LastEpisode: last,
	}))
}
