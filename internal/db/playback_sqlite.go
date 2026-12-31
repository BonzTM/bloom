package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqlitePlaybackStore struct {
	pool         *sql.DB
	q            *sqlite.Queries
	resumeWindow time.Duration
}

var (
	_ core.PlaybackStore        = (*sqlitePlaybackStore)(nil)
	_ core.PlaybackLibraryStore = (*sqlitePlaybackStore)(nil)
	_ core.ActivityStore        = (*sqlitePlaybackStore)(nil)
)

func newSQLitePlaybackStore(pool *sql.DB, resumeWindow time.Duration) *sqlitePlaybackStore {
	return &sqlitePlaybackStore{pool: pool, q: sqlite.New(pool), resumeWindow: resumeWindow}
}

func (s *sqlitePlaybackStore) LoadOpenWatches(
	ctx context.Context,
	mediaServerID string,
) ([]core.PlaybackWatch, error) {
	if !core.ValidID(mediaServerID) {
		return nil, fmt.Errorf("load open playback watches: %w", core.ErrInvalidArgument)
	}
	rows, err := s.q.ListOpenPlaybackWatches(ctx, mediaServerID)
	if err != nil {
		return nil, playbackStoreError("load open playback watches", err)
	}
	watches := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := sqliteOpenWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map open playback watch", mapErr)
		}
		watches = append(watches, watch)
	}
	return watches, nil
}

func (s *sqlitePlaybackStore) ListUnresolvedWatchItemIDs(
	ctx context.Context, mediaServerID, afterItemID string, limit int,
) ([]string, error) {
	if !core.ValidID(mediaServerID) || limit < 1 || limit > core.MaxPlaybackLibraryBackfillItems {
		return nil, fmt.Errorf("list unresolved watch items: %w", core.ErrInvalidArgument)
	}
	items, err := s.q.ListUnresolvedWatchItemIDs(ctx, sqlite.ListUnresolvedWatchItemIDsParams{
		MediaServerID: mediaServerID, AfterItemID: afterItemID, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, playbackStoreError("list unresolved watch items", err)
	}
	return items, nil
}

func (s *sqlitePlaybackStore) BackfillWatchLibrary(
	ctx context.Context, mediaServerID, itemID string, library core.Library,
) error {
	if !core.ValidID(mediaServerID) || !core.ValidLibraryID(itemID) || !library.Valid() {
		return fmt.Errorf("backfill watch library: %w", core.ErrInvalidArgument)
	}
	_, err := s.q.BackfillWatchLibrary(ctx, sqlite.BackfillWatchLibraryParams{
		MediaServerID: mediaServerID, ItemID: itemID, LibraryID: library.ID, LibraryName: library.Name,
	})
	if err != nil {
		return playbackStoreError("backfill watch library", err)
	}
	return nil
}

func (s *sqlitePlaybackStore) SaveWatches(
	ctx context.Context,
	mutations []core.PlaybackMutation,
) error {
	if err := validatePlaybackMutations(mutations); err != nil {
		return fmt.Errorf("save playback watches: %w", err)
	}
	err := withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
		queries := sqlite.New(conn)
		for _, mutation := range mutations {
			if saveErr := s.saveSQLiteMutation(ctx, queries, mutation); saveErr != nil {
				return saveErr
			}
		}
		return refreshCatalogRollups(ctx, sqliteCatalogRollups{queries}, playbackRollupKeys(mutations))
	})
	if err != nil {
		return playbackStoreError("save playback transaction", err)
	}
	return nil
}

func (s *sqlitePlaybackStore) saveSQLiteMutation(
	ctx context.Context,
	queries *sqlite.Queries,
	mutation core.PlaybackMutation,
) error {
	params, err := sqliteWatchParams(mutation.Watch)
	if err != nil {
		return playbackStoreError("encode playback watch", err)
	}
	existed, err := queries.PlaybackWatchExists(ctx, mutation.Watch.ID)
	if err != nil {
		return playbackStoreError("check playback watch", err)
	}
	if err := queries.UpsertPlaybackWatch(ctx, params); err != nil {
		return playbackStoreError("upsert playback watch", err)
	}
	if err := s.deleteSQLiteImportDuplicates(ctx, queries, mutation.Watch); err != nil {
		return err
	}
	if mutation.SegmentEnd != nil {
		params := sqlite.CloseOpenWatchSegmentParams{
			WatchID: mutation.Watch.ID, EndedAt: sqliteNullableTime(mutation.SegmentEnd),
		}
		if _, err := queries.CloseOpenWatchSegment(ctx, params); err != nil {
			return playbackStoreError("close playback segment", err)
		}
	}
	if mutation.SegmentStart != nil {
		params := sqlite.CreateWatchSegmentParams{
			WatchID: mutation.Watch.ID, StartedAt: formatSQLiteTime(*mutation.SegmentStart),
			Source: string(mutation.SegmentSource),
		}
		if err := queries.CreateWatchSegment(ctx, params); err != nil {
			return playbackStoreError("create playback segment", err)
		}
	}
	if err := saveSQLitePosition(ctx, queries, mutation.Position); err != nil {
		return err
	}
	return createSQLitePlaybackNotification(ctx, queries, mutation.Watch, !existed)
}

func createSQLitePlaybackNotification(
	ctx context.Context, queries *sqlite.Queries, watch core.PlaybackWatch, inserted bool,
) error {
	if !inserted || watch.Source == core.WatchSourceImport {
		return nil
	}
	event, payload, err := playbackSessionStartedEvent(watch)
	if err != nil {
		return err
	}
	rows, err := queries.CreatePlaybackNotificationEmission(ctx, sqlite.CreatePlaybackNotificationEmissionParams{
		WatchID: event.WatchID, EmittedAt: formatSQLiteTime(event.At),
	})
	if err != nil {
		return playbackStoreError("insert playback notification marker", err)
	}
	if rows == 0 {
		return nil
	}
	id, err := core.NewID()
	if err != nil {
		return fmt.Errorf("create playback notification id: %w", err)
	}
	rows, err = queries.CreatePlaybackNotificationEvent(ctx, sqlite.CreatePlaybackNotificationEventParams{
		ID: id, WatchID: event.WatchID, Title: event.ItemName, SourcePayloadJson: payload,
		OccurredAt: formatSQLiteTime(event.At), CreatedAt: formatSQLiteTime(event.At),
	})
	if err != nil {
		return playbackStoreError("insert playback notification", err)
	}
	if rows == 0 {
		return nil
	}
	if err := queries.AddPlaybackNotificationRecipients(ctx, sqlite.AddPlaybackNotificationRecipientsParams{
		Matching: 1,
		EventID:  id, MediaServerID: event.MediaServerID, MediaUserID: event.MediaUserID,
	}); err != nil {
		return playbackStoreError("address playback notification", err)
	}
	return nil
}

func (s *sqlitePlaybackStore) deleteSQLiteImportDuplicates(
	ctx context.Context, queries *sqlite.Queries, watch core.PlaybackWatch,
) error {
	if watch.Source == core.WatchSourceImport {
		return nil
	}
	if err := queries.DeleteJellyfinUserDataDuplicate(ctx, sqlite.DeleteJellyfinUserDataDuplicateParams{
		MediaServerID: watch.MediaServerID, MediaUserID: watch.MediaUserID, ItemID: watch.ItemID,
	}); err != nil {
		return playbackStoreError("delete Jellyfin user-data duplicate", err)
	}
	err := queries.DeleteOverlappingImportedWatches(ctx, sqlite.DeleteOverlappingImportedWatchesParams{
		MediaServerID: watch.MediaServerID, MediaUserID: watch.MediaUserID, ItemID: watch.ItemID,
		StartAfter:  formatSQLiteTime(watch.StartedAt.Add(-s.resumeWindow)),
		StartBefore: formatSQLiteTime(watch.StartedAt.Add(s.resumeWindow)),
	})
	if err != nil {
		return playbackStoreError("delete overlapping imported watches", err)
	}
	return nil
}

func saveSQLitePosition(
	ctx context.Context,
	queries *sqlite.Queries,
	position *core.PlaybackPosition,
) error {
	if position == nil {
		return nil
	}
	stream, err := encodeStreamDetails(position.Stream)
	if err != nil {
		return playbackStoreError("encode playback position", err)
	}
	params := sqlite.UpsertWatchPositionParams{
		WatchID: position.WatchID, ObservedAt: formatSQLiteTime(position.ObservedAt),
		PositionMs: durationMilliseconds(position.Position), Paused: boolToInt64(position.Paused),
		PlayMethod: string(position.PlayMethod), Source: string(position.Source),
		StreamContainer: stream.container, StreamVideoCodec: stream.videoCodec,
		StreamAudioCodec: stream.audioCodec, StreamBitrate: stream.bitrate,
		StreamWidth: stream.width, StreamHeight: stream.height,
		StreamFramerateHundredths: stream.framerate, StreamAudioChannels: stream.audioChannels,
		StreamIsVideoDirect: sqliteNullBool(stream.videoDirect),
		StreamIsAudioDirect: sqliteNullBool(stream.audioDirect), StreamTranscodeReasons: stream.reasons,
		IsTransition: boolToInt64(position.IsTransition),
	}
	if err := queries.UpsertWatchPosition(ctx, params); err != nil {
		return playbackStoreError("upsert playback position", err)
	}
	if err := queries.TrimWatchPositions(ctx, position.WatchID); err != nil {
		return playbackStoreError("trim playback positions", err)
	}
	return nil
}

func (s *sqlitePlaybackStore) ListWatchPositions(
	ctx context.Context, watchID string,
) ([]core.PlaybackPosition, error) {
	if !core.ValidID(watchID) {
		return nil, fmt.Errorf("list watch positions: %w", core.ErrInvalidArgument)
	}
	if _, err := s.q.GetPlaybackWatchID(ctx, watchID); errors.Is(err, sql.ErrNoRows) {
		return nil, core.ErrNotFound
	} else if err != nil {
		return nil, playbackStoreError("find playback watch", err)
	}
	rows, err := s.q.ListWatchPositions(ctx, watchID)
	if err != nil {
		return nil, playbackStoreError("list watch positions", err)
	}
	positions := make([]core.PlaybackPosition, 0, len(rows))
	for _, row := range rows {
		position, mapErr := sqlitePosition(row)
		if mapErr != nil {
			return nil, playbackStoreError("map watch position", mapErr)
		}
		positions = append(positions, position)
	}
	return positions, nil
}

func (s *sqlitePlaybackStore) GetWatch(
	ctx context.Context, watchID string,
) (core.PlaybackWatch, error) {
	if !core.ValidID(watchID) {
		return core.PlaybackWatch{}, fmt.Errorf("get playback watch: %w", core.ErrInvalidArgument)
	}
	row, err := s.q.GetPlaybackWatch(ctx, watchID)
	if errors.Is(err, sql.ErrNoRows) {
		return core.PlaybackWatch{}, core.ErrNotFound
	}
	if err != nil {
		return core.PlaybackWatch{}, playbackStoreError("get playback watch", err)
	}
	watch, err := sqlitePlaybackWatch(row)
	if err != nil {
		return core.PlaybackWatch{}, playbackStoreError("map playback watch", err)
	}
	return watch, nil
}

func (s *sqlitePlaybackStore) ListWatches(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	if err := validatePlaybackQuery(query); err != nil {
		return nil, fmt.Errorf("list playback watches: %w", err)
	}
	switch query.Mode {
	case core.PlaybackQueryNow:
		return s.listNow(ctx, query)
	case core.PlaybackQueryHistory:
		return s.listHistory(ctx, query)
	case core.PlaybackQueryRecent:
		return s.findRecent(ctx, query)
	case core.PlaybackQueryRecentServer:
		return s.listRecent(ctx, query)
	default:
		return nil, fmt.Errorf("list playback watches: %w", core.ErrInvalidArgument)
	}
}

func (s *sqlitePlaybackStore) listRecent(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	rows, err := s.q.ListRecentPlaybackWatches(ctx, sqlite.ListRecentPlaybackWatchesParams{
		MediaServerID: query.MediaServerID, EndedAfter: sqliteNullableTime(&query.EndedAfter),
		PageSize: int64(query.PageSize),
	})
	if err != nil {
		return nil, playbackStoreError("list recent playback watches", err)
	}
	watches := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := sqliteRecentServerWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map recent playback watch", mapErr)
		}
		watches = append(watches, watch)
	}
	return watches, nil
}

func (s *sqlitePlaybackStore) listNow(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	beforeTime, beforeID := sqlitePlaybackCursor(query)
	rows, err := s.q.ListNowPlaying(ctx, sqlite.ListNowPlayingParams{
		BeforeStartedAt: beforeTime, BeforeID: beforeID, PageSize: int64(query.PageSize),
	})
	if err != nil {
		return nil, playbackStoreError("list now playing", err)
	}
	watches := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := sqliteNowWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map now playing", mapErr)
		}
		watches = append(watches, watch)
	}
	return watches, nil
}

func (s *sqlitePlaybackStore) listHistory(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	beforeTime, beforeID := sqlitePlaybackCursor(query)
	rows, err := s.q.ListPlaybackHistory(ctx, sqlite.ListPlaybackHistoryParams{
		MediaServerFilter: query.MediaServerID, BeforeStartedAt: beforeTime,
		BeforeID: beforeID, PageSize: int64(query.PageSize),
	})
	if err != nil {
		return nil, playbackStoreError("list playback history", err)
	}
	watches := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := sqliteHistoryWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map playback history", mapErr)
		}
		watches = append(watches, watch)
	}
	return watches, nil
}

func (s *sqlitePlaybackStore) ListActivity(
	ctx context.Context, query core.ActivityQuery,
) ([]core.PlaybackWatch, error) {
	if err := validateActivityQuery(query); err != nil {
		return nil, fmt.Errorf("list activity: %w", err)
	}
	beforeTime, beforeID := sqliteActivityCursor(query.Before)
	params := newSQLiteActivityParams(query, beforeTime, beforeID)
	rows, err := s.listActivityRows(ctx, query, params)
	if err != nil {
		return nil, playbackStoreError("list activity", err)
	}
	result := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := sqliteActivityWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map activity watch", mapErr)
		}
		result = append(result, watch)
	}
	return result, nil
}

type sqliteActivityParams struct {
	library, itemType, client, device, playMethod, source, importSource string
	transcodeReason                                                     string
	startedAfterSet, startedBeforeSet, pageSize                         int64
	startedAfter, startedBefore, search, beforeTime, beforeID           string
}

func newSQLiteActivityParams(query core.ActivityQuery, beforeTime, beforeID string) sqliteActivityParams {
	minimum := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	maximum := time.Date(9999, 12, 31, 23, 59, 59, 999999000, time.UTC)
	return sqliteActivityParams{
		library: query.LibraryID, itemType: query.ItemType, client: query.Client, device: query.DeviceID,
		playMethod: string(query.PlayMethod), source: string(query.Source), importSource: query.ImportSource.Stored(),
		transcodeReason:  encodedReasonFilter(query.TranscodeReason),
		startedAfterSet:  boolToInt64(query.StartedAfter != nil),
		startedAfter:     formatSQLiteTime(activityTime(query.StartedAfter, minimum)),
		startedBeforeSet: boolToInt64(query.StartedBefore != nil),
		startedBefore:    formatSQLiteTime(activityTime(query.StartedBefore, maximum)),
		search:           query.Search, beforeTime: beforeTime, beforeID: beforeID, pageSize: int64(query.Limit),
	}
}

func (s *sqlitePlaybackStore) listActivityRows(
	ctx context.Context, query core.ActivityQuery, params sqliteActivityParams,
) ([]sqlite.ListActivityWatchesRow, error) {
	switch {
	case query.MediaServerID != "" && query.MediaUserID != "":
		rows, err := s.q.ListServerUserActivityWatches(ctx, params.serverUser(query.MediaServerID, query.MediaUserID))
		return normalizeSQLiteActivityRows(rows), err
	case query.MediaServerID != "":
		rows, err := s.q.ListServerActivityWatches(ctx, params.server(query.MediaServerID))
		return normalizeSQLiteActivityRows(rows), err
	case query.MediaUserID != "":
		rows, err := s.q.ListUserActivityWatches(ctx, params.user(query.MediaUserID))
		return normalizeSQLiteActivityRows(rows), err
	default:
		return s.q.ListActivityWatches(ctx, params.global())
	}
}

func (p sqliteActivityParams) global() sqlite.ListActivityWatchesParams {
	return sqlite.ListActivityWatchesParams{
		LibraryFilter: p.library, ItemTypeFilter: p.itemType, ClientFilter: p.client,
		DeviceFilter: p.device, PlayMethodFilter: p.playMethod, SourceFilter: p.source,
		ImportSourceFilter: p.importSource, TranscodeReasonFilter: p.transcodeReason, StartedAfterSet: p.startedAfterSet, StartedAfter: p.startedAfter,
		StartedBeforeSet: p.startedBeforeSet, StartedBefore: p.startedBefore, SearchText: p.search,
		BeforeStartedAt: p.beforeTime, BeforeID: p.beforeID, PageSize: p.pageSize,
	}
}

func (p sqliteActivityParams) user(userID string) sqlite.ListUserActivityWatchesParams {
	base := p.global()
	return sqlite.ListUserActivityWatchesParams{
		MediaUserID: userID, LibraryFilter: base.LibraryFilter, ItemTypeFilter: base.ItemTypeFilter,
		ClientFilter: base.ClientFilter, DeviceFilter: base.DeviceFilter, PlayMethodFilter: base.PlayMethodFilter,
		SourceFilter: base.SourceFilter, ImportSourceFilter: base.ImportSourceFilter, TranscodeReasonFilter: base.TranscodeReasonFilter,
		StartedAfterSet: base.StartedAfterSet, StartedAfter: base.StartedAfter,
		StartedBeforeSet: base.StartedBeforeSet, StartedBefore: base.StartedBefore,
		SearchText: base.SearchText, BeforeStartedAt: base.BeforeStartedAt,
		BeforeID: base.BeforeID, PageSize: base.PageSize,
	}
}

func (p sqliteActivityParams) server(serverID string) sqlite.ListServerActivityWatchesParams {
	base := p.global()
	return sqlite.ListServerActivityWatchesParams{
		MediaServerID: serverID, LibraryFilter: base.LibraryFilter, ItemTypeFilter: base.ItemTypeFilter,
		ClientFilter: base.ClientFilter, DeviceFilter: base.DeviceFilter, PlayMethodFilter: base.PlayMethodFilter,
		SourceFilter: base.SourceFilter, ImportSourceFilter: base.ImportSourceFilter, TranscodeReasonFilter: base.TranscodeReasonFilter,
		StartedAfterSet: base.StartedAfterSet, StartedAfter: base.StartedAfter,
		StartedBeforeSet: base.StartedBeforeSet, StartedBefore: base.StartedBefore,
		SearchText: base.SearchText, BeforeStartedAt: base.BeforeStartedAt,
		BeforeID: base.BeforeID, PageSize: base.PageSize,
	}
}

func (p sqliteActivityParams) serverUser(serverID, userID string) sqlite.ListServerUserActivityWatchesParams {
	base := p.server(serverID)
	return sqlite.ListServerUserActivityWatchesParams{
		MediaServerID: serverID, MediaUserID: userID, LibraryFilter: base.LibraryFilter,
		ItemTypeFilter: base.ItemTypeFilter, ClientFilter: base.ClientFilter, DeviceFilter: base.DeviceFilter,
		PlayMethodFilter: base.PlayMethodFilter, SourceFilter: base.SourceFilter,
		ImportSourceFilter: base.ImportSourceFilter, TranscodeReasonFilter: base.TranscodeReasonFilter, StartedAfterSet: base.StartedAfterSet,
		StartedAfter: base.StartedAfter, StartedBeforeSet: base.StartedBeforeSet,
		StartedBefore: base.StartedBefore, SearchText: base.SearchText,
		BeforeStartedAt: base.BeforeStartedAt, BeforeID: base.BeforeID, PageSize: base.PageSize,
	}
}

type sqliteActivityRow interface {
	sqlite.ListActivityWatchesRow | sqlite.ListUserActivityWatchesRow |
		sqlite.ListServerActivityWatchesRow | sqlite.ListServerUserActivityWatchesRow
}

func normalizeSQLiteActivityRows[T sqliteActivityRow](rows []T) []sqlite.ListActivityWatchesRow {
	result := make([]sqlite.ListActivityWatchesRow, 0, len(rows))
	for _, row := range rows {
		result = append(result, sqlite.ListActivityWatchesRow(row))
	}
	return result
}

func (s *sqlitePlaybackStore) ListTimelineWatches(
	ctx context.Context, query core.TimelineWatchQuery,
) ([]core.PlaybackWatch, error) {
	if err := validateTimelineWatchQuery(query); err != nil {
		return nil, fmt.Errorf("list timeline watches: %w", err)
	}
	beforeTime, beforeID := sqliteActivityCursor(query.Before)
	rows, err := s.q.ListTimelineWatches(ctx, sqlite.ListTimelineWatchesParams{
		MediaServerID: query.MediaServerID, MediaUserID: query.MediaUserID,
		BeforeStartedAt: beforeTime, BeforeID: beforeID, PageSize: int64(query.Limit),
	})
	if err != nil {
		return nil, playbackStoreError("list timeline watches", err)
	}
	result := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := sqliteTimelineWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map timeline watch", mapErr)
		}
		result = append(result, watch)
	}
	return result, nil
}

func sqliteActivityCursor(cursor *core.ActivityCursor) (string, string) {
	if cursor == nil {
		return formatSQLiteTime(time.Date(9999, 12, 31, 23, 59, 59, 999999000, time.UTC)), "\uffff"
	}
	return formatSQLiteTime(cursor.StartedAt), cursor.ID
}

func (s *sqlitePlaybackStore) findRecent(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	key := query.Key
	row, err := s.q.FindRecentPlaybackWatch(ctx, sqlite.FindRecentPlaybackWatchParams{
		MediaServerID: key.MediaServerID, MediaUserID: key.MediaUserID,
		DeviceID: key.DeviceID, ItemID: key.ItemID, ServerSessionID: key.ServerSessionID,
		EndedAfter: sqliteNullableTime(&query.EndedAfter),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return []core.PlaybackWatch{}, nil
	}
	if err != nil {
		return nil, playbackStoreError("find recent playback watch", err)
	}
	watch, err := sqliteRecentWatch(row)
	if err != nil {
		return nil, playbackStoreError("map recent playback watch", err)
	}
	return []core.PlaybackWatch{watch}, nil
}

func sqlitePlaybackCursor(query core.PlaybackQuery) (string, string) {
	if query.BeforeStartedAt.IsZero() {
		return formatSQLiteTime(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)), "\uffff"
	}
	return formatSQLiteTime(query.BeforeStartedAt), query.BeforeID
}

func sqliteWatchParams(w core.PlaybackWatch) (sqlite.UpsertPlaybackWatchParams, error) {
	stream, err := encodeStreamDetails(w.Stream)
	if err != nil {
		return sqlite.UpsertPlaybackWatchParams{}, err
	}
	return sqlite.UpsertPlaybackWatchParams{
		ID: w.ID, MediaServerID: w.MediaServerID, MediaUserID: w.MediaUserID,
		Username: w.Username, DeviceID: w.DeviceID, DeviceName: w.DeviceName, Client: w.Client,
		ServerSessionID: w.ServerSessionID, ItemID: w.ItemID, ItemName: w.ItemName,
		ItemType: w.ItemType, SeriesID: optionalStreamString(w.SeriesID), SeriesName: w.SeriesName,
		LibraryID: w.LibraryID, LibraryName: w.LibraryName,
		SeasonNumber: sqliteNullableInt32(w.SeasonNumber), EpisodeNumber: sqliteNullableInt32(w.EpisodeNumber),
		PlayMethod: string(w.PlayMethod), State: string(w.State),
		StreamContainer: stream.container, StreamVideoCodec: stream.videoCodec,
		StreamAudioCodec: stream.audioCodec, StreamBitrate: stream.bitrate,
		StreamWidth: stream.width, StreamHeight: stream.height,
		StreamFramerateHundredths: stream.framerate, StreamAudioChannels: stream.audioChannels,
		StreamIsVideoDirect: sqliteNullBool(stream.videoDirect),
		StreamIsAudioDirect: sqliteNullBool(stream.audioDirect), StreamTranscodeReasons: stream.reasons,
		StartedAt: formatSQLiteTime(w.StartedAt), LastSeenAt: formatSQLiteTime(w.LastSeenAt),
		EndedAt: sqliteNullableTime(w.EndedAt), ActiveSeconds: durationSeconds(w.ActiveTime),
		LastPositionMs: durationMilliseconds(w.LastPosition), Source: string(w.Source),
		RuntimeMs: nullableDurationMilliseconds(w.Runtime),
		CreatedAt: formatSQLiteTime(w.CreatedAt), UpdatedAt: formatSQLiteTime(w.UpdatedAt),
	}, nil
}

func sqliteNullableInt32(value *int32) sql.NullInt64 {
	if value == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*value), Valid: true}
}

func sqliteInt32(value sql.NullInt64) (*int32, error) {
	if !value.Valid {
		return nil, nil
	}
	if value.Int64 < math.MinInt32 || value.Int64 > math.MaxInt32 {
		return nil, errors.New("playback episode number exceeds int32")
	}
	converted := int32(value.Int64)
	return &converted, nil
}

func sqliteOptionalTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid {
		return nil, nil
	}
	parsed, err := parseSQLiteTime(value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func sqliteStoredWatch(
	id, serverID, serverName, userID, username, deviceID, deviceName, client, sessionID string,
	itemID, itemName, itemType string, seriesID sql.NullString, seriesName, libraryID, libraryName string,
	season, episode sql.NullInt64,
	method, state, started, lastSeen string,
	ended sql.NullString,
	activeSeconds, positionMS int64, runtimeMS sql.NullInt64,
	source, created, updated string,
	importSource, importRecordID, importOriginRecordID sql.NullString,
	stream storedStreamDetails,
) (core.PlaybackWatch, error) {
	seasonNumber, err := sqliteInt32(season)
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	episodeNumber, err := sqliteInt32(episode)
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	startedAt, err := parseSQLiteTime(started)
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	lastSeenAt, err := parseSQLiteTime(lastSeen)
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	endedAt, err := sqliteOptionalTime(ended)
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	createdAt, err := parseSQLiteTime(created)
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	updatedAt, err := parseSQLiteTime(updated)
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	details, err := stream.domain()
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	runtime, err := durationFromNullMilliseconds(runtimeMS)
	if err != nil {
		return core.PlaybackWatch{}, err
	}
	return storedPlaybackWatch{
		id: id, mediaServerID: serverID, mediaServerName: serverName, mediaUserID: userID,
		username: username, deviceID: deviceID, deviceName: deviceName, client: client,
		serverSessionID: sessionID, itemID: itemID, itemName: itemName, itemType: itemType,
		seriesID: seriesID.String, seriesName: seriesName, libraryID: libraryID, libraryName: libraryName,
		seasonNumber: seasonNumber, episodeNumber: episodeNumber,
		playMethod: core.PlayMethod(method), state: core.WatchState(state),
		stream:    details,
		startedAt: startedAt, lastSeenAt: lastSeenAt, endedAt: endedAt,
		activeSeconds: activeSeconds, lastPositionMS: positionMS, runtime: runtime,
		source:       core.WatchSource(source),
		importSource: core.ImportSourceFromStored(importSource.String), importRecordID: importRecordID.String,
		importOriginRecordID: importOriginRecordID.String,
		createdAt:            createdAt, updatedAt: updatedAt,
	}.domain(), nil
}

func sqliteOpenWatch(row sqlite.ListOpenPlaybackWatchesRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func sqliteNowWatch(row sqlite.ListNowPlayingRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func sqliteHistoryWatch(row sqlite.ListPlaybackHistoryRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func sqlitePlaybackWatch(row sqlite.GetPlaybackWatchRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func sqliteActivityWatch(row sqlite.ListActivityWatchesRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber, row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt,
		row.EndedAt, row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func sqliteTimelineWatch(row sqlite.ListTimelineWatchesRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber, row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt,
		row.EndedAt, row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func sqliteRecentWatch(row sqlite.FindRecentPlaybackWatchRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func sqliteRecentServerWatch(row sqlite.ListRecentPlaybackWatchesRow) (core.PlaybackWatch, error) {
	return sqliteStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		sqliteStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func sqliteStream(
	container, videoCodec, audioCodec sql.NullString,
	bitrate, width, height, framerate, channels sql.NullInt64,
	videoDirect, audioDirect sql.NullInt64,
	reasons sql.NullString,
) storedStreamDetails {
	return storedStreamDetails{
		container: container, videoCodec: videoCodec, audioCodec: audioCodec, bitrate: bitrate,
		width: width, height: height, framerate: framerate, audioChannels: channels,
		videoDirect: sqliteBoolFromNull(videoDirect), audioDirect: sqliteBoolFromNull(audioDirect),
		reasons: reasons,
	}
}

func sqlitePosition(row sqlite.WatchPosition) (core.PlaybackPosition, error) {
	observedAt, err := parseSQLiteTime(row.ObservedAt)
	if err != nil {
		return core.PlaybackPosition{}, err
	}
	stream, err := sqliteStream(
		row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec, row.StreamBitrate,
		row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths, row.StreamAudioChannels,
		row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons,
	).domain()
	if err != nil {
		return core.PlaybackPosition{}, err
	}
	return core.PlaybackPosition{
		WatchID: row.WatchID, ObservedAt: observedAt,
		Position: time.Duration(row.PositionMs) * time.Millisecond, Paused: row.Paused != 0,
		PlayMethod: core.PlayMethod(row.PlayMethod), Stream: stream, Source: core.WatchSource(row.Source),
		IsTransition: row.IsTransition != 0,
	}, nil
}

func sqliteNullBool(value sql.NullBool) sql.NullInt64 {
	if !value.Valid {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: boolToInt64(value.Bool), Valid: true}
}

func sqliteBoolFromNull(value sql.NullInt64) sql.NullBool {
	return sql.NullBool{Bool: value.Int64 != 0, Valid: value.Valid}
}
