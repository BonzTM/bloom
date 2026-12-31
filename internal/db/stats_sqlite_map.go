package db

import (
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

func mapSQLiteMovieTitles(rows []sqlite.StatsMovieTitlesRow, queryErr error) ([]core.StatsTitle, error) {
	if queryErr != nil {
		return nil, statsStoreError("query statistics movie titles", queryErr)
	}
	result := make([]core.StatsTitle, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsTitle(core.StatsTitleMovie, row.MediaServerID, row.TitleKey,
			row.TitleName, row.Plays, row.WatchSeconds, row.UniqueUsers, row.LastWatchedAt)
		if err != nil {
			return nil, statsStoreError("map statistics movie titles", err)
		}
		mapped.ItemID = row.ItemID
		result = append(result, mapped)
	}
	return result, nil
}

func mapSQLiteSeriesTitles(rows []sqlite.StatsSeriesTitlesRow, queryErr error) ([]core.StatsTitle, error) {
	if queryErr != nil {
		return nil, statsStoreError("query statistics series titles", queryErr)
	}
	result := make([]core.StatsTitle, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsTitle(core.StatsTitleSeries, row.MediaServerID, row.TitleKey,
			row.TitleName, row.Plays, row.WatchSeconds, row.UniqueUsers, row.LastWatchedAt)
		if err != nil {
			return nil, statsStoreError("map statistics series titles", err)
		}
		mapped.ItemID = row.ItemID
		result = append(result, mapped)
	}
	return result, nil
}

func mapSQLiteOtherTitles(rows []sqlite.StatsOtherTitlesRow, queryErr error) ([]core.StatsTitle, error) {
	if queryErr != nil {
		return nil, statsStoreError("query statistics other titles", queryErr)
	}
	result := make([]core.StatsTitle, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsTitle(core.StatsTitleOther, row.MediaServerID, row.TitleKey,
			row.TitleName, row.Plays, row.WatchSeconds, row.UniqueUsers, row.LastWatchedAt)
		if err != nil {
			return nil, statsStoreError("map statistics other titles", err)
		}
		result = append(result, mapped)
	}
	return result, nil
}

func mapSQLiteMovieTitlesByUniqueUsers(
	rows []sqlite.StatsMovieTitlesByUniqueUsersRow, queryErr error,
) ([]core.StatsTitle, error) {
	if queryErr != nil {
		return nil, statsStoreError("query statistics movie titles", queryErr)
	}
	result := make([]core.StatsTitle, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsTitle(core.StatsTitleMovie, row.MediaServerID, row.TitleKey,
			row.TitleName, row.Plays, row.WatchSeconds, row.UniqueUsers, row.LastWatchedAt)
		if err != nil {
			return nil, statsStoreError("map statistics movie titles", err)
		}
		mapped.ItemID = row.ItemID
		result = append(result, mapped)
	}
	return result, nil
}

func mapSQLiteSeriesTitlesByUniqueUsers(
	rows []sqlite.StatsSeriesTitlesByUniqueUsersRow, queryErr error,
) ([]core.StatsTitle, error) {
	if queryErr != nil {
		return nil, statsStoreError("query statistics series titles", queryErr)
	}
	result := make([]core.StatsTitle, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsTitle(core.StatsTitleSeries, row.MediaServerID, row.TitleKey,
			row.TitleName, row.Plays, row.WatchSeconds, row.UniqueUsers, row.LastWatchedAt)
		if err != nil {
			return nil, statsStoreError("map statistics series titles", err)
		}
		mapped.ItemID = row.ItemID
		result = append(result, mapped)
	}
	return result, nil
}

func mapSQLiteOtherTitlesByUniqueUsers(
	rows []sqlite.StatsOtherTitlesByUniqueUsersRow, queryErr error,
) ([]core.StatsTitle, error) {
	if queryErr != nil {
		return nil, statsStoreError("query statistics other titles", queryErr)
	}
	result := make([]core.StatsTitle, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsTitle(core.StatsTitleOther, row.MediaServerID, row.TitleKey,
			row.TitleName, row.Plays, row.WatchSeconds, row.UniqueUsers, row.LastWatchedAt)
		if err != nil {
			return nil, statsStoreError("map statistics other titles", err)
		}
		result = append(result, mapped)
	}
	return result, nil
}

func mapStatsTitle(
	kind core.StatsTitleKind, serverID, key string, name any,
	plays int64, watchSeconds any, uniqueUsers int64, lastWatched any,
) (core.StatsTitle, error) {
	mappedName, err := statsValueString(name)
	if err != nil {
		return core.StatsTitle{}, err
	}
	seconds, err := statsValueInt64(watchSeconds)
	if err != nil {
		return core.StatsTitle{}, err
	}
	watched, err := statsValueTime(lastWatched)
	if err != nil {
		return core.StatsTitle{}, err
	}
	return core.StatsTitle{
		Kind: kind, MediaServerID: serverID, Key: key, Name: mappedName,
		Plays: plays, WatchSeconds: seconds, UniqueUsers: uniqueUsers, LastWatchedAt: watched,
	}, nil
}

func mapSQLiteBreakdowns(rows []sqlite.StatsClientsRow) ([]core.StatsBreakdown, error) {
	result := make([]core.StatsBreakdown, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsBreakdown(row.Name, row.Plays, row.WatchSeconds)
		if err != nil {
			return nil, statsStoreError("map statistics clients", err)
		}
		result = append(result, mapped)
	}
	return result, nil
}

func mapSQLiteDeviceBreakdowns(rows []sqlite.StatsDevicesRow) ([]core.StatsBreakdown, error) {
	result := make([]core.StatsBreakdown, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsBreakdown(row.Name, row.Plays, row.WatchSeconds)
		if err != nil {
			return nil, statsStoreError("map statistics devices", err)
		}
		result = append(result, mapped)
	}
	return result, nil
}

func mapSQLiteMethodBreakdowns(rows []sqlite.StatsPlayMethodsRow) ([]core.StatsBreakdown, error) {
	result := make([]core.StatsBreakdown, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsBreakdown(row.Name, row.Plays, row.WatchSeconds)
		if err != nil {
			return nil, statsStoreError("map statistics play methods", err)
		}
		result = append(result, mapped)
	}
	return result, nil
}

func mapStatsBreakdown(name string, plays int64, watchSeconds any) (core.StatsBreakdown, error) {
	seconds, err := statsValueInt64(watchSeconds)
	if err != nil {
		return core.StatsBreakdown{}, err
	}
	return core.StatsBreakdown{Name: name, Plays: plays, WatchSeconds: seconds}, nil
}

func sqliteStatsWatch(row sqlite.StatsUserRecentWatchesRow) (core.PlaybackWatch, error) {
	started, err := parseSQLiteTime(row.StartedAt)
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("started at: %w", err)
	}
	lastSeen, err := parseSQLiteTime(row.LastSeenAt)
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("last seen at: %w", err)
	}
	created, err := parseSQLiteTime(row.CreatedAt)
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("created at: %w", err)
	}
	updated, err := parseSQLiteTime(row.UpdatedAt)
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("updated at: %w", err)
	}
	season, err := sqliteInt32(row.SeasonNumber)
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("season number: %w", err)
	}
	episode, err := sqliteInt32(row.EpisodeNumber)
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("episode number: %w", err)
	}
	ended, err := sqliteOptionalTime(row.EndedAt)
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("ended at: %w", err)
	}
	stream, err := sqliteStream(
		row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec, row.StreamBitrate,
		row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths, row.StreamAudioChannels,
		row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons,
	).domain()
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("stream details: %w", err)
	}
	runtime, err := durationFromNullMilliseconds(row.RuntimeMs)
	if err != nil {
		return core.PlaybackWatch{}, fmt.Errorf("runtime: %w", err)
	}
	return core.PlaybackWatch{
		ID: row.ID, MediaServerID: row.MediaServerID, MediaServerName: row.MediaServerName,
		MediaUserID: row.MediaUserID, Username: row.Username, DeviceID: row.DeviceID,
		DeviceName: row.DeviceName, Client: row.Client, ServerSessionID: row.ServerSessionID,
		ItemID: row.ItemID, ItemName: row.ItemName, ItemType: row.ItemType, SeriesName: row.SeriesName,
		LibraryID: row.LibraryID, LibraryName: row.LibraryName,
		SeasonNumber: season, EpisodeNumber: episode,
		PlayMethod: core.PlayMethod(row.PlayMethod), State: core.WatchState(row.State),
		Stream:    stream,
		StartedAt: started, LastSeenAt: lastSeen, EndedAt: ended,
		ActiveTime:   time.Duration(row.ActiveSeconds) * time.Second,
		LastPosition: time.Duration(row.LastPositionMs) * time.Millisecond, Runtime: runtime,
		Source: core.WatchSource(row.Source), ImportSource: core.ImportSourceFromStored(row.ImportSource.String),
		ImportRecordID: row.ImportRecordID.String, ImportOriginRecordID: row.ImportOriginRecordID.String,
		CreatedAt: created, UpdatedAt: updated,
	}, nil
}

func mapSQLiteMusicTitles(rows []sqlite.StatsMusicTitlesRow, queryErr error) ([]core.StatsTitle, error) {
	if queryErr != nil {
		return nil, statsStoreError("query statistics music titles", queryErr)
	}
	result := make([]core.StatsTitle, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsTitle(core.StatsTitleMusic, row.MediaServerID, row.TitleKey,
			row.TitleName, row.Plays, row.WatchSeconds, row.UniqueUsers, row.LastWatchedAt)
		if err != nil {
			return nil, statsStoreError("map statistics music titles", err)
		}
		mapped.ItemID = row.ItemID
		result = append(result, mapped)
	}
	return result, nil
}

func mapSQLiteMusicTitlesByUniqueUsers(
	rows []sqlite.StatsMusicTitlesByUniqueUsersRow, queryErr error,
) ([]core.StatsTitle, error) {
	if queryErr != nil {
		return nil, statsStoreError("query statistics music titles", queryErr)
	}
	result := make([]core.StatsTitle, 0, len(rows))
	for _, row := range rows {
		mapped, err := mapStatsTitle(core.StatsTitleMusic, row.MediaServerID, row.TitleKey,
			row.TitleName, row.Plays, row.WatchSeconds, row.UniqueUsers, row.LastWatchedAt)
		if err != nil {
			return nil, statsStoreError("map statistics music titles", err)
		}
		mapped.ItemID = row.ItemID
		result = append(result, mapped)
	}
	return result, nil
}
