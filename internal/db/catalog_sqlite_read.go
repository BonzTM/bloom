package db

import (
	"context"
	"database/sql"
	"errors"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

func (s *sqliteCatalogStore) ResolveImportLibrary(
	ctx context.Context, serverID, itemID string,
) (string, bool, error) {
	if !core.ValidID(serverID) || !core.ValidCatalogID(itemID) {
		return "", false, core.ErrInvalidArgument
	}
	libraryID, err := s.q.GetCatalogItemLibrary(ctx, sqlite.GetCatalogItemLibraryParams{
		MediaServerID: serverID, ItemID: itemID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, catalogStoreError("resolve import library", err)
	}
	return libraryID, true, nil
}

func (s *sqliteCatalogStore) ListCatalogLibraries(
	ctx context.Context, serverID string, window core.CatalogWindow,
) ([]core.CatalogLibrarySummary, error) {
	if !core.ValidID(serverID) || !window.Valid() {
		return nil, core.ErrInvalidArgument
	}
	start, end := catalogWindowTimes(window)
	rows, err := s.q.CatalogLibraryTypeRows(ctx, sqlite.CatalogLibraryTypeRowsParams{
		MediaServerID: serverID, WindowEnabled: boolToInt64(window.Enabled),
		WindowStart: formatSQLiteTime(start), WindowEnd: formatSQLiteTime(end),
	})
	if err != nil {
		return nil, catalogStoreError("list catalog libraries", err)
	}
	mapped := make([]catalogLibraryRow, 0, len(rows))
	for _, row := range rows {
		plays, playsErr := catalogInt64(row.Plays)
		seconds, secondsErr := catalogInt64(row.WatchSeconds)
		if playsErr != nil || secondsErr != nil {
			return nil, errors.Join(playsErr, secondsErr)
		}
		mapped = append(mapped, catalogLibraryRow{row.LibraryID, row.ItemType, row.ItemCount, plays, seconds})
	}
	activity, err := s.q.CatalogLibraryActivityRows(ctx, sqlite.CatalogLibraryActivityRowsParams{
		MediaServerID: serverID, WindowEnabled: boolToInt64(window.Enabled), WindowStart: formatSQLiteTime(start), WindowEnd: formatSQLiteTime(end),
	})
	if err != nil {
		return nil, catalogStoreError("list catalog library activity", err)
	}
	seen := make(map[string]catalogLibraryActivity, len(activity))
	for _, row := range activity {
		seen[row.LibraryID] = catalogLibraryActivity{uniqueUsers: row.UniqueUsers, lastPlayedAt: row.LastPlayedAt}
	}
	return catalogLibraries(mapped, seen)
}

func (s *sqliteCatalogStore) ListCatalogItems(
	ctx context.Context, query core.CatalogItemQuery,
) ([]core.CatalogItemStats, error) {
	if !query.Valid() {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.listCatalogItemRows(ctx, query)
	if err != nil {
		return nil, catalogStoreError("list catalog items", err)
	}
	result := make([]core.CatalogItemStats, 0, len(rows))
	for _, row := range rows {
		stats, statsErr := sqliteCatalogStats(row)
		if statsErr != nil {
			return nil, statsErr
		}
		stats.PagePosition = catalogPagePosition(query.Sort, stats)
		if query.Window.Enabled {
			stats, statsErr = s.sqliteCatalogWindowStats(ctx, stats, query.Window)
			if statsErr != nil {
				return nil, statsErr
			}
		}
		result = append(result, stats)
	}
	return result, nil
}

func (s *sqliteCatalogStore) sqliteCatalogWindowStats(
	ctx context.Context, item core.CatalogItemStats, window core.CatalogWindow,
) (core.CatalogItemStats, error) {
	row, err := s.q.CatalogItemWindowSummary(ctx, sqlite.CatalogItemWindowSummaryParams{
		ServerKey: item.Item.MediaServerID, CatalogKey: item.Item.ItemID,
		WindowStart: formatSQLiteTime(window.Start), WindowEnd: formatSQLiteTime(window.End),
	})
	if err != nil {
		return core.CatalogItemStats{}, catalogStoreError("summarize catalog item window", err)
	}
	seconds, secondsErr := catalogInt64(row.WatchSeconds)
	windowed, statsErr := catalogItemStats(
		item.Item, row.Plays, seconds, row.UniqueUsers, row.FirstPlayedAt, row.LastPlayedAt,
	)
	if secondsErr != nil || statsErr != nil {
		return core.CatalogItemStats{}, errors.Join(secondsErr, statsErr)
	}
	windowed.PagePosition = item.PagePosition
	return windowed, nil
}

func (s *sqliteCatalogStore) listCatalogItemRows(
	ctx context.Context, query core.CatalogItemQuery,
) ([]sqlite.LibraryItem, error) {
	switch query.Sort {
	case core.CatalogSortName:
		return s.listSQLiteCatalogName(ctx, query)
	case core.CatalogSortDateAdded:
		return s.listSQLiteCatalogDate(ctx, query, false)
	case core.CatalogSortPremiereDate:
		return s.listSQLiteCatalogDate(ctx, query, true)
	case core.CatalogSortPlays:
		return s.listSQLiteCatalogNumber(ctx, query, false)
	case core.CatalogSortWatchTime:
		return s.listSQLiteCatalogNumber(ctx, query, true)
	case core.CatalogSortLastPlayed:
		return s.listSQLiteCatalogLastPlayed(ctx, query)
	default:
		return nil, core.ErrInvalidArgument
	}
}

func (s *sqliteCatalogStore) GetCatalogItem(
	ctx context.Context, serverID, itemID string,
) (core.CatalogItemDetail, error) {
	if !core.ValidID(serverID) || !core.ValidCatalogID(itemID) {
		return core.CatalogItemDetail{}, core.ErrInvalidArgument
	}
	row, err := s.q.GetCatalogItem(ctx, sqlite.GetCatalogItemParams{MediaServerID: serverID, ItemID: itemID})
	if err != nil {
		return core.CatalogItemDetail{}, catalogStoreError("get catalog item", importNotFound(err))
	}
	item, err := sqliteCatalogItem(row)
	if err != nil {
		return core.CatalogItemDetail{}, err
	}
	stats, err := s.sqliteItemPlaySummary(ctx, item)
	if err != nil {
		return core.CatalogItemDetail{}, err
	}
	children, err := s.q.CatalogChildSummary(ctx, sqlite.CatalogChildSummaryParams{MediaServerID: serverID, ItemID: itemID})
	if err != nil {
		return core.CatalogItemDetail{}, catalogStoreError("summarize catalog children", err)
	}
	result := core.CatalogItemDetail{Item: stats, Children: make([]core.CatalogChildSummary, 0, len(children))}
	for _, child := range children {
		result.Children = append(result.Children, core.CatalogChildSummary{ItemType: child.ItemType, Items: child.ItemCount})
	}
	return result, nil
}

func (s *sqliteCatalogStore) sqliteItemPlaySummary(
	ctx context.Context, item core.LibraryItem,
) (core.CatalogItemStats, error) {
	row, err := s.q.CatalogItemPlaySummary(ctx, sqlite.CatalogItemPlaySummaryParams{
		ServerKey: item.MediaServerID, CatalogKey: item.ItemID,
	})
	if err != nil {
		return core.CatalogItemStats{}, catalogStoreError("summarize catalog item", err)
	}
	seconds, err := catalogInt64(row.WatchSeconds)
	if err != nil {
		return core.CatalogItemStats{}, err
	}
	return catalogItemStats(item, row.Plays, seconds, row.UniqueUsers, row.FirstPlayedAt, row.LastPlayedAt)
}

func (s *sqliteCatalogStore) ListCatalogHistory(
	ctx context.Context, query core.CatalogHistoryQuery,
) ([]core.PlaybackWatch, error) {
	if !query.Valid() {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListCatalogItemHistory(ctx, sqlite.ListCatalogItemHistoryParams{
		ServerKey: query.MediaServerID, CatalogKey: query.ItemID,
		AfterStartedAt: sqliteHistoryAfterTime(query.After),
		AfterID:        catalogHistoryAfterID(query.After), PageSize: int64(query.Limit),
	})
	if err != nil {
		return nil, catalogStoreError("list catalog history", err)
	}
	result := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := sqliteCatalogWatch(row)
		if mapErr != nil {
			return nil, catalogStoreError("map catalog history", mapErr)
		}
		result = append(result, watch)
	}
	return result, nil
}

func (s *sqliteCatalogStore) ListRecentCatalogItems(
	ctx context.Context, serverID, libraryID string, limit int,
) ([]core.CatalogItemStats, error) {
	if !core.ValidID(serverID) || !core.ValidLibraryID(libraryID) || limit < 1 || limit > core.MaxCatalogReadPageSize {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListRecentCatalogItems(ctx, sqlite.ListRecentCatalogItemsParams{
		MediaServerID: serverID, LibraryID: libraryID, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, catalogStoreError("list recent catalog items", err)
	}
	result := make([]core.CatalogItemStats, 0, len(rows))
	for _, row := range rows {
		stats, mapErr := sqliteCatalogStats(row)
		if mapErr != nil {
			return nil, mapErr
		}
		result = append(result, stats)
	}
	return result, nil
}

func (s *sqliteCatalogStore) ListCatalogGenres(
	ctx context.Context, serverID, libraryID string, window core.CatalogWindow,
) ([]core.CatalogGenreSummary, error) {
	if !core.ValidID(serverID) || !core.ValidLibraryID(libraryID) || !window.Valid() {
		return nil, core.ErrInvalidArgument
	}
	start, end := catalogWindowTimes(window)
	rows, err := s.q.ListCatalogGenreRows(ctx, sqlite.ListCatalogGenreRowsParams{
		MediaServerID: serverID, LibraryID: libraryID, WindowEnabled: boolToInt64(window.Enabled),
		WindowStart: formatSQLiteTime(start), WindowEnd: formatSQLiteTime(end),
	})
	if err != nil {
		return nil, catalogStoreError("list catalog genres", err)
	}
	if len(rows) > maxCatalogGenreSummaries {
		return nil, errors.New("catalog genre summary bound exceeded")
	}
	result := make([]core.CatalogGenreSummary, 0, len(rows))
	for _, row := range rows {
		seconds, mapErr := catalogInt64(row.WatchSeconds)
		if mapErr != nil {
			return nil, mapErr
		}
		result = append(result, core.CatalogGenreSummary{
			Genre: row.Genre, Items: row.ItemCount, Plays: row.Plays, WatchSeconds: seconds,
		})
	}
	return result, nil
}

func (s *sqliteCatalogStore) ListStaleCatalogItems(
	ctx context.Context, query core.CatalogStaleQuery,
) ([]core.CatalogItemStats, error) {
	if !query.Valid() {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListStaleCatalogItems(ctx, sqlite.ListStaleCatalogItemsParams{
		MediaServerID: query.MediaServerID, LibraryID: query.LibraryID, TitlesOnly: boolToInt64(query.TitlesOnly),
		StaleBefore: sqliteNullableTime(&query.Before), AfterNull: staleAfterNull(query.After),
		AfterName: staleAfterName(query.After), AfterItemID: staleAfterItemID(query.After),
		AfterTime: sqliteNullableTime(queryStaleTime(query.After)), PageSize: int64(query.Limit),
	})
	if err != nil {
		return nil, catalogStoreError("list stale catalog items", err)
	}
	return sqliteStaleItems(rows)
}

func (s *sqliteCatalogStore) ListCatalogImportItems(
	ctx context.Context, serverID, afterID string, limit int,
) ([]core.CatalogImportItem, error) {
	if !core.ValidID(serverID) || (afterID != "" && !core.ValidCatalogID(afterID)) ||
		limit < 1 || limit > core.CatalogUserDataBatchSize {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListCatalogImportItems(ctx, sqlite.ListCatalogImportItemsParams{
		MediaServerID: serverID, AfterItemID: afterID, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, catalogStoreError("list catalog import items", err)
	}
	result := make([]core.CatalogImportItem, 0, len(rows))
	for _, row := range rows {
		item, mapErr := catalogImportItem(row.ItemID, row.Name, row.ItemType, row.SeriesID, row.SeriesName,
			row.LibraryID, row.SeasonNumber, row.IndexNumber, row.RuntimeMs)
		if mapErr != nil {
			return nil, mapErr
		}
		result = append(result, item)
	}
	return result, nil
}

func sqliteCatalogItem(row sqlite.LibraryItem) (core.LibraryItem, error) {
	season, seasonErr := catalogInt32(row.SeasonNumber)
	index, indexErr := catalogInt32(row.IndexNumber)
	year, yearErr := catalogInt32(row.ProductionYear)
	runtime, runtimeErr := catalogRuntime(row.RuntimeMs)
	premiere, premiereErr := sqliteOptionalTime(row.PremiereDate)
	created, createdErr := sqliteOptionalTime(row.DateCreated)
	first, firstErr := parseSQLiteTime(row.FirstSeenAt)
	last, lastErr := parseSQLiteTime(row.LastSeenAt)
	updated, updatedErr := parseSQLiteTime(row.UpdatedAt)
	err := errors.Join(seasonErr, indexErr, yearErr, runtimeErr, premiereErr, createdErr, firstErr, lastErr, updatedErr)
	if err != nil {
		return core.LibraryItem{}, err
	}
	return (storedCatalogItem{
		mediaServerID: row.MediaServerID, itemID: row.ItemID, libraryID: row.LibraryID,
		parentID: row.ParentID, itemType: row.ItemType, name: row.Name,
		seriesID: row.SeriesID, seriesName: row.SeriesName, seasonID: row.SeasonID,
		seasonNumber: season, indexNumber: index, productionYear: year, runtime: runtime,
		premiereDate: premiere, dateCreated: created, communityRating: catalogFloat(row.CommunityRating),
		genres: row.Genres, primaryImageTag: row.PrimaryImageTag, tmdbID: row.TmdbID, archived: row.Archived != 0,
		firstSeenAt: first, lastSeenAt: last, updatedAt: updated,
	}).domain()
}

func sqliteCatalogStats(row sqlite.LibraryItem) (core.CatalogItemStats, error) {
	item, itemErr := sqliteCatalogItem(row)
	stats, statsErr := catalogItemStats(
		item, row.Plays, row.WatchSeconds, row.UniqueUsers, row.FirstPlayedAt, row.LastPlayedAt,
	)
	return stats, errors.Join(itemErr, statsErr)
}

func sqliteStaleItems(rows []sqlite.LibraryItem) ([]core.CatalogItemStats, error) {
	result := make([]core.CatalogItemStats, 0, len(rows))
	for _, row := range rows {
		stats, err := sqliteCatalogStats(row)
		if err != nil {
			return nil, err
		}
		result = append(result, stats)
	}
	return result, nil
}

func sqliteCatalogWatch(row sqlite.ListCatalogItemHistoryRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber, row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec, row.StreamBitrate,
			row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths, row.StreamAudioChannels,
			row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}
