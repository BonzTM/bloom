package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresPlaybackStore struct {
	pool         *sql.DB
	q            *postgres.Queries
	resumeWindow time.Duration
}

var (
	_ core.PlaybackStore        = (*postgresPlaybackStore)(nil)
	_ core.PlaybackLibraryStore = (*postgresPlaybackStore)(nil)
	_ core.ActivityStore        = (*postgresPlaybackStore)(nil)
)

func newPostgresPlaybackStore(pool *sql.DB, resumeWindow time.Duration) *postgresPlaybackStore {
	return &postgresPlaybackStore{pool: pool, q: postgres.New(pool), resumeWindow: resumeWindow}
}

func (s *postgresPlaybackStore) LoadOpenWatches(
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
		watch, mapErr := postgresOpenWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map open playback watch", mapErr)
		}
		watches = append(watches, watch)
	}
	return watches, nil
}

func (s *postgresPlaybackStore) ListUnresolvedWatchItemIDs(
	ctx context.Context, mediaServerID, afterItemID string, limit int,
) ([]string, error) {
	if !core.ValidID(mediaServerID) || limit < 1 || limit > core.MaxPlaybackLibraryBackfillItems {
		return nil, fmt.Errorf("list unresolved watch items: %w", core.ErrInvalidArgument)
	}
	items, err := s.q.ListUnresolvedWatchItemIDs(ctx, postgres.ListUnresolvedWatchItemIDsParams{
		MediaServerID: mediaServerID, AfterItemID: afterItemID,
		RowLimit: int32(limit),
	})
	if err != nil {
		return nil, playbackStoreError("list unresolved watch items", err)
	}
	return items, nil
}

func (s *postgresPlaybackStore) BackfillWatchLibrary(
	ctx context.Context, mediaServerID, itemID string, library core.Library,
) error {
	if !core.ValidID(mediaServerID) || !core.ValidLibraryID(itemID) || !library.Valid() {
		return fmt.Errorf("backfill watch library: %w", core.ErrInvalidArgument)
	}
	err := withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		if err := lockPostgresServers(ctx, q, mediaServerID); err != nil {
			return err
		}
		_, err := q.BackfillWatchLibrary(ctx, postgres.BackfillWatchLibraryParams{
			MediaServerID: mediaServerID, ItemID: itemID, LibraryID: library.ID, LibraryName: library.Name,
		})
		return err
	})
	if err != nil {
		return playbackStoreError("backfill watch library", err)
	}
	return nil
}

func (s *postgresPlaybackStore) SaveWatches(
	ctx context.Context,
	mutations []core.PlaybackMutation,
) (result error) {
	if err := validatePlaybackMutations(mutations); err != nil {
		return fmt.Errorf("save playback watches: %w", err)
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return playbackStoreError("begin playback transaction", err)
	}
	defer rollbackPlayback(tx, &result)
	queries := s.q.WithTx(tx)
	if err := lockPostgresMutations(ctx, queries, mutations); err != nil {
		return err
	}
	for _, mutation := range mutations {
		if err := s.savePostgresMutation(ctx, queries, mutation); err != nil {
			return err
		}
	}
	if err := refreshCatalogRollups(ctx, postgresCatalogRollups{queries}, playbackRollupKeys(mutations)); err != nil {
		return playbackStoreError("refresh catalog rollups", err)
	}
	if err := tx.Commit(); err != nil {
		return playbackStoreError("commit playback transaction", err)
	}
	return nil
}

func (s *postgresPlaybackStore) savePostgresMutation(
	ctx context.Context,
	queries *postgres.Queries,
	mutation core.PlaybackMutation,
) error {
	params, err := postgresWatchParams(mutation.Watch)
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
	if err := s.deletePostgresImportDuplicates(ctx, queries, mutation.Watch); err != nil {
		return err
	}
	if mutation.SegmentEnd != nil {
		params := postgres.CloseOpenWatchSegmentParams{
			WatchID: mutation.Watch.ID, EndedAt: nullableTime(mutation.SegmentEnd),
		}
		if _, err := queries.CloseOpenWatchSegment(ctx, params); err != nil {
			return playbackStoreError("close playback segment", err)
		}
	}
	if mutation.SegmentStart != nil {
		params := postgres.CreateWatchSegmentParams{
			WatchID: mutation.Watch.ID, StartedAt: core.NormalizeTime(*mutation.SegmentStart),
			Source: string(mutation.SegmentSource),
		}
		if err := queries.CreateWatchSegment(ctx, params); err != nil {
			return playbackStoreError("create playback segment", err)
		}
	}
	if err := savePostgresPosition(ctx, queries, mutation.Position); err != nil {
		return err
	}
	return createPostgresPlaybackNotification(ctx, queries, mutation.Watch, !existed)
}

func createPostgresPlaybackNotification(
	ctx context.Context, queries *postgres.Queries, watch core.PlaybackWatch, inserted bool,
) error {
	if !inserted || watch.Source == core.WatchSourceImport {
		return nil
	}
	event, payload, err := playbackSessionStartedEvent(watch)
	if err != nil {
		return err
	}
	rows, err := queries.CreatePlaybackNotificationEmission(ctx, postgres.CreatePlaybackNotificationEmissionParams{
		WatchID: event.WatchID, EmittedAt: event.At,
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
	rows, err = queries.CreatePlaybackNotificationEvent(ctx, postgres.CreatePlaybackNotificationEventParams{
		ID: id, WatchID: event.WatchID, Title: event.ItemName, SourcePayloadJson: payload,
		OccurredAt: event.At, CreatedAt: event.At,
	})
	if err != nil {
		return playbackStoreError("insert playback notification", err)
	}
	if rows == 0 {
		return nil
	}
	if err := queries.AddPlaybackNotificationRecipients(ctx, postgres.AddPlaybackNotificationRecipientsParams{
		Matching: true,
		EventID:  id, MediaServerID: event.MediaServerID, MediaUserID: event.MediaUserID,
	}); err != nil {
		return playbackStoreError("address playback notification", err)
	}
	return nil
}

func lockPostgresMutations(ctx context.Context, queries *postgres.Queries, mutations []core.PlaybackMutation) error {
	servers := make([]string, 0, len(mutations))
	for _, mutation := range mutations {
		servers = append(servers, mutation.Watch.MediaServerID)
	}
	if err := lockPostgresServers(ctx, queries, servers...); err != nil {
		return playbackStoreError("lock playback", err)
	}
	return lockPostgresCollectedKeys(ctx, queries, mutations)
}

func lockPostgresCollectedKeys(
	ctx context.Context, queries *postgres.Queries, mutations []core.PlaybackMutation,
) error {
	keys := make([]string, 0, len(mutations))
	for _, mutation := range mutations {
		watch := mutation.Watch
		if watch.Source != core.WatchSourceImport {
			keys = append(keys, watchDedupKey(watch.MediaServerID, watch.MediaUserID, watch.ItemID))
		}
	}
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		if err := queries.LockWatchDedup(ctx, key); err != nil {
			return playbackStoreError("lock watch deduplication key", err)
		}
	}
	return nil
}

func (s *postgresPlaybackStore) deletePostgresImportDuplicates(
	ctx context.Context, queries *postgres.Queries, watch core.PlaybackWatch,
) error {
	if watch.Source == core.WatchSourceImport {
		return nil
	}
	if err := queries.DeleteJellyfinUserDataDuplicate(ctx, postgresMarkDeletion(watch.MediaServerID, newPlayKey(watch.MediaUserID, watch.ItemID))); err != nil {
		return playbackStoreError("delete Jellyfin user-data duplicate", err)
	}
	err := queries.DeleteOverlappingImportedWatches(ctx, postgres.DeleteOverlappingImportedWatchesParams{
		MediaServerID: watch.MediaServerID, MediaUserID: watch.MediaUserID, ItemID: watch.ItemID,
		StartAfter: watch.StartedAt.Add(-s.resumeWindow), StartBefore: watch.StartedAt.Add(s.resumeWindow),
	})
	if err != nil {
		return playbackStoreError("delete overlapping imported watches", err)
	}
	return nil
}

func savePostgresPosition(
	ctx context.Context,
	queries *postgres.Queries,
	position *core.PlaybackPosition,
) error {
	if position == nil {
		return nil
	}
	stream, err := encodeStreamDetails(position.Stream)
	if err != nil {
		return playbackStoreError("encode playback position", err)
	}
	params := postgres.UpsertWatchPositionParams{
		WatchID: position.WatchID, ObservedAt: core.NormalizeTime(position.ObservedAt),
		PositionMs: durationMilliseconds(position.Position), Paused: position.Paused,
		PlayMethod: string(position.PlayMethod), Source: string(position.Source),
		StreamContainer: stream.container, StreamVideoCodec: stream.videoCodec,
		StreamAudioCodec: stream.audioCodec, StreamBitrate: stream.bitrate,
		StreamWidth: postgresNullInt32(stream.width), StreamHeight: postgresNullInt32(stream.height),
		StreamFramerateHundredths: postgresNullInt32(stream.framerate),
		StreamAudioChannels:       postgresNullInt32(stream.audioChannels),
		StreamIsVideoDirect:       stream.videoDirect, StreamIsAudioDirect: stream.audioDirect,
		StreamTranscodeReasons: stream.reasons,
		IsTransition:           position.IsTransition,
	}
	if err := queries.UpsertWatchPosition(ctx, params); err != nil {
		return playbackStoreError("upsert playback position", err)
	}
	if err := queries.TrimWatchPositions(ctx, position.WatchID); err != nil {
		return playbackStoreError("trim playback positions", err)
	}
	return nil
}

func (s *postgresPlaybackStore) ListWatchPositions(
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
		position, mapErr := postgresPosition(row)
		if mapErr != nil {
			return nil, playbackStoreError("map watch position", mapErr)
		}
		positions = append(positions, position)
	}
	return positions, nil
}

func (s *postgresPlaybackStore) GetWatch(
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
	watch, err := postgresPlaybackWatch(row)
	if err != nil {
		return core.PlaybackWatch{}, playbackStoreError("map playback watch", err)
	}
	return watch, nil
}

func (s *postgresPlaybackStore) ListWatches(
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

func (s *postgresPlaybackStore) listRecent(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	rows, err := s.q.ListRecentPlaybackWatches(ctx, postgres.ListRecentPlaybackWatchesParams{
		MediaServerID: query.MediaServerID, EndedAfter: nullableTime(&query.EndedAfter),
		PageSize: int32(query.PageSize), //nolint:gosec // validated above.
	})
	if err != nil {
		return nil, playbackStoreError("list recent playback watches", err)
	}
	watches := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := postgresRecentServerWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map recent playback watch", mapErr)
		}
		watches = append(watches, watch)
	}
	return watches, nil
}

func (s *postgresPlaybackStore) listNow(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	beforeTime, beforeID := postgresPlaybackCursor(query)
	rows, err := s.q.ListNowPlaying(ctx, postgres.ListNowPlayingParams{
		BeforeStartedAt: beforeTime, BeforeID: beforeID,
		PageSize: int32(query.PageSize), //nolint:gosec // validated above.
	})
	if err != nil {
		return nil, playbackStoreError("list now playing", err)
	}
	watches := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := postgresNowWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map now playing", mapErr)
		}
		watches = append(watches, watch)
	}
	return watches, nil
}

func (s *postgresPlaybackStore) listHistory(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	beforeTime, beforeID := postgresPlaybackCursor(query)
	rows, err := s.q.ListPlaybackHistory(ctx, postgres.ListPlaybackHistoryParams{
		MediaServerFilter: query.MediaServerID, BeforeStartedAt: beforeTime,
		BeforeID: beforeID, PageSize: int32(query.PageSize), //nolint:gosec // validated above.
	})
	if err != nil {
		return nil, playbackStoreError("list playback history", err)
	}
	watches := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := postgresHistoryWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map playback history", mapErr)
		}
		watches = append(watches, watch)
	}
	return watches, nil
}

func (s *postgresPlaybackStore) ListActivity(
	ctx context.Context, query core.ActivityQuery,
) ([]core.PlaybackWatch, error) {
	if err := validateActivityQuery(query); err != nil {
		return nil, fmt.Errorf("list activity: %w", err)
	}
	beforeTime, beforeID := postgresActivityCursor(query.Before)
	params := newPostgresActivityParams(query, beforeTime, beforeID)
	rows, err := s.listActivityRows(ctx, query, params)
	if err != nil {
		return nil, playbackStoreError("list activity", err)
	}
	result := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := postgresActivityWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map activity watch", mapErr)
		}
		result = append(result, watch)
	}
	return result, nil
}

type postgresActivityParams struct {
	library, itemType, client, device, playMethod, source, importSource string
	transcodeReason                                                     string
	startedAfterSet, startedBeforeSet, pageSize                         int32
	startedAfter, startedBefore, beforeTime                             time.Time
	search, beforeID                                                    string
}

func newPostgresActivityParams(
	query core.ActivityQuery, beforeTime time.Time, beforeID string,
) postgresActivityParams {
	minimum := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	maximum := time.Date(9999, 12, 31, 23, 59, 59, 999999000, time.UTC)
	return postgresActivityParams{
		library: query.LibraryID, itemType: query.ItemType, client: query.Client, device: query.DeviceID,
		playMethod: string(query.PlayMethod), source: string(query.Source), importSource: query.ImportSource.Stored(),
		transcodeReason:  encodedReasonFilter(query.TranscodeReason),
		startedAfterSet:  boolToInt32(query.StartedAfter != nil),
		startedAfter:     activityTime(query.StartedAfter, minimum),
		startedBeforeSet: boolToInt32(query.StartedBefore != nil),
		startedBefore:    activityTime(query.StartedBefore, maximum), search: query.Search,
		beforeTime: beforeTime, beforeID: beforeID, pageSize: int32(query.Limit), //nolint:gosec // validated above.
	}
}

func (s *postgresPlaybackStore) listActivityRows(
	ctx context.Context, query core.ActivityQuery, params postgresActivityParams,
) ([]postgres.ListActivityWatchesRow, error) {
	switch {
	case query.MediaServerID != "" && query.MediaUserID != "":
		rows, err := s.q.ListServerUserActivityWatches(ctx, params.serverUser(query.MediaServerID, query.MediaUserID))
		return normalizePostgresActivityRows(rows), err
	case query.MediaServerID != "":
		rows, err := s.q.ListServerActivityWatches(ctx, params.server(query.MediaServerID))
		return normalizePostgresActivityRows(rows), err
	case query.MediaUserID != "":
		rows, err := s.q.ListUserActivityWatches(ctx, params.user(query.MediaUserID))
		return normalizePostgresActivityRows(rows), err
	default:
		return s.q.ListActivityWatches(ctx, params.global())
	}
}

func (p postgresActivityParams) global() postgres.ListActivityWatchesParams {
	return postgres.ListActivityWatchesParams{
		LibraryFilter: p.library, ItemTypeFilter: p.itemType, ClientFilter: p.client,
		DeviceFilter: p.device, PlayMethodFilter: p.playMethod, SourceFilter: p.source,
		ImportSourceFilter: p.importSource, TranscodeReasonFilter: p.transcodeReason, StartedAfterSet: p.startedAfterSet, StartedAfter: p.startedAfter,
		StartedBeforeSet: p.startedBeforeSet, StartedBefore: p.startedBefore, SearchText: p.search,
		BeforeStartedAt: p.beforeTime, BeforeID: p.beforeID, PageSize: p.pageSize,
	}
}

func (p postgresActivityParams) user(userID string) postgres.ListUserActivityWatchesParams {
	base := p.global()
	return postgres.ListUserActivityWatchesParams{
		MediaUserID: userID, LibraryFilter: base.LibraryFilter, ItemTypeFilter: base.ItemTypeFilter,
		ClientFilter: base.ClientFilter, DeviceFilter: base.DeviceFilter, PlayMethodFilter: base.PlayMethodFilter,
		SourceFilter: base.SourceFilter, ImportSourceFilter: base.ImportSourceFilter, TranscodeReasonFilter: base.TranscodeReasonFilter,
		StartedAfterSet: base.StartedAfterSet, StartedAfter: base.StartedAfter,
		StartedBeforeSet: base.StartedBeforeSet, StartedBefore: base.StartedBefore,
		SearchText: base.SearchText, BeforeStartedAt: base.BeforeStartedAt,
		BeforeID: base.BeforeID, PageSize: base.PageSize,
	}
}

func (p postgresActivityParams) server(serverID string) postgres.ListServerActivityWatchesParams {
	base := p.global()
	return postgres.ListServerActivityWatchesParams{
		MediaServerID: serverID, LibraryFilter: base.LibraryFilter, ItemTypeFilter: base.ItemTypeFilter,
		ClientFilter: base.ClientFilter, DeviceFilter: base.DeviceFilter, PlayMethodFilter: base.PlayMethodFilter,
		SourceFilter: base.SourceFilter, ImportSourceFilter: base.ImportSourceFilter, TranscodeReasonFilter: base.TranscodeReasonFilter,
		StartedAfterSet: base.StartedAfterSet, StartedAfter: base.StartedAfter,
		StartedBeforeSet: base.StartedBeforeSet, StartedBefore: base.StartedBefore,
		SearchText: base.SearchText, BeforeStartedAt: base.BeforeStartedAt,
		BeforeID: base.BeforeID, PageSize: base.PageSize,
	}
}

func (p postgresActivityParams) serverUser(serverID, userID string) postgres.ListServerUserActivityWatchesParams {
	base := p.server(serverID)
	return postgres.ListServerUserActivityWatchesParams{
		MediaServerID: serverID, MediaUserID: userID, LibraryFilter: base.LibraryFilter,
		ItemTypeFilter: base.ItemTypeFilter, ClientFilter: base.ClientFilter, DeviceFilter: base.DeviceFilter,
		PlayMethodFilter: base.PlayMethodFilter, SourceFilter: base.SourceFilter,
		ImportSourceFilter: base.ImportSourceFilter, TranscodeReasonFilter: base.TranscodeReasonFilter, StartedAfterSet: base.StartedAfterSet,
		StartedAfter: base.StartedAfter, StartedBeforeSet: base.StartedBeforeSet,
		StartedBefore: base.StartedBefore, SearchText: base.SearchText,
		BeforeStartedAt: base.BeforeStartedAt, BeforeID: base.BeforeID, PageSize: base.PageSize,
	}
}

type postgresActivityRow interface {
	postgres.ListActivityWatchesRow | postgres.ListUserActivityWatchesRow |
		postgres.ListServerActivityWatchesRow | postgres.ListServerUserActivityWatchesRow
}

func normalizePostgresActivityRows[T postgresActivityRow](rows []T) []postgres.ListActivityWatchesRow {
	result := make([]postgres.ListActivityWatchesRow, 0, len(rows))
	for _, row := range rows {
		result = append(result, postgres.ListActivityWatchesRow(row))
	}
	return result
}

func (s *postgresPlaybackStore) ListTimelineWatches(
	ctx context.Context, query core.TimelineWatchQuery,
) ([]core.PlaybackWatch, error) {
	if err := validateTimelineWatchQuery(query); err != nil {
		return nil, fmt.Errorf("list timeline watches: %w", err)
	}
	beforeTime, beforeID := postgresActivityCursor(query.Before)
	rows, err := s.q.ListTimelineWatches(ctx, postgres.ListTimelineWatchesParams{
		MediaServerID: query.MediaServerID, MediaUserID: query.MediaUserID,
		BeforeStartedAt: beforeTime, BeforeID: beforeID,
		PageSize: int32(query.Limit), //nolint:gosec // validated above.
	})
	if err != nil {
		return nil, playbackStoreError("list timeline watches", err)
	}
	result := make([]core.PlaybackWatch, 0, len(rows))
	for _, row := range rows {
		watch, mapErr := postgresTimelineWatch(row)
		if mapErr != nil {
			return nil, playbackStoreError("map timeline watch", mapErr)
		}
		result = append(result, watch)
	}
	return result, nil
}

func postgresActivityCursor(cursor *core.ActivityCursor) (time.Time, string) {
	if cursor == nil {
		return time.Date(9999, 12, 31, 23, 59, 59, 999999000, time.UTC), "\uffff"
	}
	return core.NormalizeTime(cursor.StartedAt), cursor.ID
}

func (s *postgresPlaybackStore) findRecent(
	ctx context.Context,
	query core.PlaybackQuery,
) ([]core.PlaybackWatch, error) {
	key := query.Key
	row, err := s.q.FindRecentPlaybackWatch(ctx, postgres.FindRecentPlaybackWatchParams{
		MediaServerID: key.MediaServerID, MediaUserID: key.MediaUserID,
		DeviceID: key.DeviceID, ItemID: key.ItemID, ServerSessionID: key.ServerSessionID,
		EndedAfter: nullableTime(&query.EndedAfter),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return []core.PlaybackWatch{}, nil
	}
	if err != nil {
		return nil, playbackStoreError("find recent playback watch", err)
	}
	watch, err := postgresRecentWatch(row)
	if err != nil {
		return nil, playbackStoreError("map recent playback watch", err)
	}
	return []core.PlaybackWatch{watch}, nil
}

func postgresPlaybackCursor(query core.PlaybackQuery) (time.Time, string) {
	if query.BeforeStartedAt.IsZero() {
		return time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), "\uffff"
	}
	return core.NormalizeTime(query.BeforeStartedAt), query.BeforeID
}

func postgresWatchParams(w core.PlaybackWatch) (postgres.UpsertPlaybackWatchParams, error) {
	stream, err := encodeStreamDetails(w.Stream)
	if err != nil {
		return postgres.UpsertPlaybackWatchParams{}, err
	}
	return postgres.UpsertPlaybackWatchParams{
		ID: w.ID, MediaServerID: w.MediaServerID, MediaUserID: w.MediaUserID,
		Username: w.Username, DeviceID: w.DeviceID, DeviceName: w.DeviceName, Client: w.Client,
		ServerSessionID: w.ServerSessionID, ItemID: w.ItemID, ItemName: w.ItemName,
		ItemType: w.ItemType, SeriesID: optionalStreamString(w.SeriesID), SeriesName: w.SeriesName,
		LibraryID: w.LibraryID, LibraryName: w.LibraryName,
		SeasonNumber: nullableInt32(w.SeasonNumber), EpisodeNumber: nullableInt32(w.EpisodeNumber),
		PlayMethod: string(w.PlayMethod), State: string(w.State),
		StreamContainer: stream.container, StreamVideoCodec: stream.videoCodec,
		StreamAudioCodec: stream.audioCodec, StreamBitrate: stream.bitrate,
		StreamWidth: postgresNullInt32(stream.width), StreamHeight: postgresNullInt32(stream.height),
		StreamFramerateHundredths: postgresNullInt32(stream.framerate),
		StreamAudioChannels:       postgresNullInt32(stream.audioChannels),
		StreamIsVideoDirect:       stream.videoDirect, StreamIsAudioDirect: stream.audioDirect,
		StreamTranscodeReasons: stream.reasons,
		StartedAt:              core.NormalizeTime(w.StartedAt), LastSeenAt: core.NormalizeTime(w.LastSeenAt),
		EndedAt: nullableTime(w.EndedAt), ActiveSeconds: durationSeconds(w.ActiveTime),
		LastPositionMs: durationMilliseconds(w.LastPosition), Source: string(w.Source),
		RuntimeMs: nullableDurationMilliseconds(w.Runtime),
		CreatedAt: core.NormalizeTime(w.CreatedAt), UpdatedAt: core.NormalizeTime(w.UpdatedAt),
	}, nil
}

func postgresStoredWatch(
	id, serverID, serverName, userID, username, deviceID, deviceName, client, sessionID string,
	itemID, itemName, itemType string, seriesID sql.NullString, seriesName, libraryID, libraryName string,
	season, episode sql.NullInt32,
	method, state string,
	started, lastSeen time.Time,
	ended sql.NullTime,
	activeSeconds, positionMS int64, runtimeMS sql.NullInt64,
	source string,
	created, updated time.Time,
	importSource, importRecordID, importOriginRecordID sql.NullString,
	stream storedStreamDetails,
) (core.PlaybackWatch, error) {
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
		seasonNumber: int32FromNull(season), episodeNumber: int32FromNull(episode),
		playMethod: core.PlayMethod(method), state: core.WatchState(state),
		stream:    details,
		startedAt: core.NormalizeTime(started), lastSeenAt: core.NormalizeTime(lastSeen),
		endedAt: timeFromNull(ended), activeSeconds: activeSeconds, lastPositionMS: positionMS,
		runtime: runtime,
		source:  core.WatchSource(source), createdAt: core.NormalizeTime(created), updatedAt: core.NormalizeTime(updated),
		importSource: core.ImportSourceFromStored(importSource.String), importRecordID: importRecordID.String,
		importOriginRecordID: importOriginRecordID.String,
	}.domain(), nil
}

func postgresOpenWatch(row postgres.ListOpenPlaybackWatchesRow) (core.PlaybackWatch, error) {
	return postgresStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		postgresStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func postgresNowWatch(row postgres.ListNowPlayingRow) (core.PlaybackWatch, error) {
	return postgresStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		postgresStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func postgresHistoryWatch(row postgres.ListPlaybackHistoryRow) (core.PlaybackWatch, error) {
	return postgresStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		postgresStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func postgresPlaybackWatch(row postgres.GetPlaybackWatchRow) (core.PlaybackWatch, error) {
	return postgresStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		postgresStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func postgresActivityWatch(row postgres.ListActivityWatchesRow) (core.PlaybackWatch, error) {
	return postgresStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber, row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt,
		row.EndedAt, row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		postgresStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func postgresTimelineWatch(row postgres.ListTimelineWatchesRow) (core.PlaybackWatch, error) {
	return postgresStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber, row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt,
		row.EndedAt, row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		postgresStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func postgresRecentWatch(row postgres.FindRecentPlaybackWatchRow) (core.PlaybackWatch, error) {
	return postgresStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		postgresStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func postgresRecentServerWatch(row postgres.ListRecentPlaybackWatchesRow) (core.PlaybackWatch, error) {
	return postgresStoredWatch(
		row.ID, row.MediaServerID, row.MediaServerName, row.MediaUserID, row.Username,
		row.DeviceID, row.DeviceName, row.Client, row.ServerSessionID,
		row.ItemID, row.ItemName, row.ItemType, row.SeriesID, row.SeriesName, row.LibraryID, row.LibraryName,
		row.SeasonNumber, row.EpisodeNumber,
		row.PlayMethod, row.State, row.StartedAt, row.LastSeenAt, row.EndedAt,
		row.ActiveSeconds, row.LastPositionMs, row.RuntimeMs, row.Source, row.CreatedAt, row.UpdatedAt,
		row.ImportSource, row.ImportRecordID, row.ImportOriginRecordID,
		postgresStream(row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec,
			row.StreamBitrate, row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths,
			row.StreamAudioChannels, row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons),
	)
}

func postgresStream(
	container, videoCodec, audioCodec sql.NullString,
	bitrate sql.NullInt64,
	width, height, framerate, channels sql.NullInt32,
	videoDirect, audioDirect sql.NullBool,
	reasons sql.NullString,
) storedStreamDetails {
	return storedStreamDetails{
		container: container, videoCodec: videoCodec, audioCodec: audioCodec, bitrate: bitrate,
		width: int64FromNullInt32(width), height: int64FromNullInt32(height),
		framerate: int64FromNullInt32(framerate), audioChannels: int64FromNullInt32(channels),
		videoDirect: videoDirect, audioDirect: audioDirect, reasons: reasons,
	}
}

func postgresPosition(row postgres.WatchPosition) (core.PlaybackPosition, error) {
	stream, err := postgresStream(
		row.StreamContainer, row.StreamVideoCodec, row.StreamAudioCodec, row.StreamBitrate,
		row.StreamWidth, row.StreamHeight, row.StreamFramerateHundredths, row.StreamAudioChannels,
		row.StreamIsVideoDirect, row.StreamIsAudioDirect, row.StreamTranscodeReasons,
	).domain()
	if err != nil {
		return core.PlaybackPosition{}, err
	}
	return core.PlaybackPosition{
		WatchID: row.WatchID, ObservedAt: core.NormalizeTime(row.ObservedAt),
		Position: time.Duration(row.PositionMs) * time.Millisecond, Paused: row.Paused,
		PlayMethod: core.PlayMethod(row.PlayMethod), Stream: stream, Source: core.WatchSource(row.Source),
		IsTransition: row.IsTransition,
	}, nil
}

func postgresNullInt32(value sql.NullInt64) sql.NullInt32 {
	return sql.NullInt32{
		Int32: int32(value.Int64), //nolint:gosec // Encoded core stream values already passed bounded validation.
		Valid: value.Valid,
	}
}

func int64FromNullInt32(value sql.NullInt32) sql.NullInt64 {
	return sql.NullInt64{Int64: int64(value.Int32), Valid: value.Valid}
}
