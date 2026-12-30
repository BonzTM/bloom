package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

const (
	statsOverviewLimit = 5
	statsListLimit     = 50
)

var statsRankedKinds = []core.StatsTitleKind{
	core.StatsTitleMovie, core.StatsTitleSeries, core.StatsTitleMusic, core.StatsTitleOther,
}

type statsAggregateBackend interface {
	totals(context.Context, core.StatsQuery) (core.StatsTotals, error)
	titles(context.Context, core.StatsQuery, core.StatsTitleKind, int32) ([]core.StatsTitle, error)
	users(context.Context, core.StatsQuery, int32) ([]core.StatsUser, error)
	libraries(context.Context, core.StatsQuery, int32) ([]core.StatsLibrary, error)
}

type statsBreakdownBackend interface {
	breakdowns(context.Context, core.StatsQuery) ([]core.StatsBreakdown, []core.StatsBreakdown, []core.StatsBreakdown, error)
}

type statsBucketBackend interface {
	bucketRows(context.Context, core.StatsQuery) ([]core.StatsBucketRow, error)
}

type statsRecentBackend interface {
	recentWatches(context.Context, core.StatsQuery) ([]core.PlaybackWatch, error)
}

type statsEarliestBackend interface {
	earliestWatch(context.Context, core.StatsQuery) (*time.Time, error)
}

type statsStreamBackend interface {
	transcodeReasons(context.Context, core.StatsQuery) ([]core.StatsBreakdown, error)
	concurrencySlots(context.Context, core.StatsQuery) ([]statsConcurrencySlot, error)
	unmeasuredPlays(context.Context, core.StatsQuery) (int64, error)
}

type statsStore struct {
	aggregates statsAggregateBackend
	breakdowns statsBreakdownBackend
	buckets    statsBucketBackend
	recent     statsRecentBackend
	earliest   statsEarliestBackend
	streams    statsStreamBackend
}

var _ core.StatsReader = (*statsStore)(nil)

// NewStatsReader returns the statistics reader for the configured engine.
func NewStatsReader(pool *sql.DB, driver config.Driver) (core.StatsReader, error) {
	if pool == nil {
		return nil, fmt.Errorf("build statistics reader: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		backend := newSQLiteStatsBackend(pool)
		return newStatsStore(backend), nil
	case config.DriverPostgres:
		backend := newPostgresStatsBackend(pool)
		return newStatsStore(backend), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

type statsBackend interface {
	statsAggregateBackend
	statsBreakdownBackend
	statsBucketBackend
	statsRecentBackend
	statsEarliestBackend
	statsStreamBackend
}

func newStatsStore(backend statsBackend) *statsStore {
	return &statsStore{
		aggregates: backend, breakdowns: backend, buckets: backend, recent: backend,
		earliest: backend, streams: backend,
	}
}

func (s *statsStore) ReadStats(ctx context.Context, query core.StatsQuery) (core.StatsResult, error) {
	if err := query.Validate(); err != nil {
		return core.StatsResult{}, fmt.Errorf("read statistics: %w", err)
	}
	if err := s.resolveWindow(ctx, &query); err != nil {
		return core.StatsResult{}, fmt.Errorf("read statistics %s: %w", query.Report, err)
	}
	result := core.StatsResult{Window: query.Window}
	var err error
	switch query.Report {
	case core.StatsReportOverview:
		err = s.readOverview(ctx, query, &result)
	case core.StatsReportDaily:
		err = s.readDaily(ctx, query, &result)
	case core.StatsReportPatterns:
		err = s.readPatterns(ctx, query, &result)
	case core.StatsReportConcurrency:
		err = s.readConcurrency(ctx, query, &result)
	case core.StatsReportTitles:
		result.Titles, err = s.aggregates.titles(ctx, query, query.TitleKind, statsListLimit)
	case core.StatsReportUsers:
		result.Users, err = s.aggregates.users(ctx, query, core.MaxStatsUsers)
	case core.StatsReportLibraries:
		result.Libraries, err = s.aggregates.libraries(ctx, query, statsListLimit)
	case core.StatsReportUser:
		err = s.readUser(ctx, query, &result)
	default:
		err = core.ErrInvalidArgument
	}
	if err != nil {
		return core.StatsResult{}, fmt.Errorf("read statistics %s: %w", query.Report, err)
	}
	return result, nil
}

// resolveWindow gives an all-time window its real start.
func (s *statsStore) resolveWindow(ctx context.Context, query *core.StatsQuery) error {
	if query.Window.Kind != core.StatsWindowAllTime {
		return nil
	}
	earliest, err := s.earliest.earliestWatch(ctx, *query)
	if err != nil {
		return err
	}
	query.Window = query.Window.StartingAt(earliest)
	return nil
}

func (s *statsStore) readOverview(ctx context.Context, query core.StatsQuery, result *core.StatsResult) error {
	var err error
	result.Totals, err = s.aggregates.totals(ctx, query)
	if err != nil {
		return err
	}
	for _, kind := range statsRankedKinds {
		rows, titleErr := s.aggregates.titles(ctx, query, kind, statsOverviewLimit)
		if titleErr != nil {
			return titleErr
		}
		result.Titles = append(result.Titles, rows...)
	}
	result.Users, err = s.aggregates.users(ctx, query, statsOverviewLimit)
	if err != nil {
		return err
	}
	result.Clients, result.Devices, result.PlayMethods, err = s.breakdowns.breakdowns(ctx, query)
	if err != nil {
		return err
	}
	result.TranscodeReasons, err = s.streams.transcodeReasons(ctx, query)
	return err
}

func (s *statsStore) readDaily(ctx context.Context, query core.StatsQuery, result *core.StatsResult) error {
	rows, err := s.buckets.bucketRows(ctx, query)
	if err != nil {
		return err
	}
	result.Daily = dailyBuckets(query.Window, rows)
	return nil
}

func (s *statsStore) readPatterns(ctx context.Context, query core.StatsQuery, result *core.StatsResult) error {
	rows, err := s.buckets.bucketRows(ctx, query)
	if err != nil {
		return err
	}
	result.Weekdays, result.Hours = patternBuckets(query.Window.Location, rows)
	return nil
}

func (s *statsStore) readUser(ctx context.Context, query core.StatsQuery, result *core.StatsResult) error {
	var err error
	result.Totals, err = s.aggregates.totals(ctx, query)
	if err != nil {
		return err
	}
	for _, kind := range statsRankedKinds {
		rows, titleErr := s.aggregates.titles(ctx, query, kind, statsOverviewLimit)
		if titleErr != nil {
			return titleErr
		}
		result.Titles = append(result.Titles, rows...)
	}
	result.Clients, result.Devices, result.PlayMethods, err = s.breakdowns.breakdowns(ctx, query)
	if err != nil {
		return err
	}
	if result.TranscodeReasons, err = s.streams.transcodeReasons(ctx, query); err != nil {
		return err
	}
	if err = s.readDaily(ctx, query, result); err != nil {
		return err
	}
	result.Watches, err = s.recent.recentWatches(ctx, query)
	return err
}

func statsValueInt64(value any) (int64, error) {
	switch typed := value.(type) {
	case int64:
		return typed, nil
	case int32:
		return int64(typed), nil
	case []byte:
		return strconv.ParseInt(string(typed), 10, 64)
	case string:
		return strconv.ParseInt(typed, 10, 64)
	default:
		return 0, fmt.Errorf("unexpected statistics integer %T", value)
	}
}

func statsValueString(value any) (string, error) {
	switch typed := value.(type) {
	case string:
		return typed, nil
	case []byte:
		return string(typed), nil
	default:
		return "", fmt.Errorf("unexpected statistics string %T", value)
	}
}

func statsValueTime(value any) (time.Time, error) {
	switch typed := value.(type) {
	case time.Time:
		return core.NormalizeTime(typed), nil
	case string:
		return parseSQLiteTime(typed)
	case []byte:
		return parseSQLiteTime(string(typed))
	default:
		return time.Time{}, fmt.Errorf("unexpected statistics timestamp %T", value)
	}
}

func mapStatsLibrary(
	serverID, libraryID string, libraryName any, plays int64, watchSeconds any,
	uniqueUsers, uniqueTitles int64, lastWatched any,
) (core.StatsLibrary, error) {
	name, nameErr := statsValueString(libraryName)
	seconds, secondsErr := statsValueInt64(watchSeconds)
	watched, timeErr := statsValueTime(lastWatched)
	if nameErr != nil || secondsErr != nil || timeErr != nil {
		return core.StatsLibrary{}, errors.Join(nameErr, secondsErr, timeErr)
	}
	return core.StatsLibrary{
		MediaServerID: serverID, LibraryID: libraryID, LibraryName: name,
		Plays: plays, WatchSeconds: seconds, UniqueUsers: uniqueUsers,
		UniqueTitles: uniqueTitles, LastWatchedAt: watched,
	}, nil
}

func statsStoreError(operation string, err error) error {
	return fmt.Errorf("%s: %w", operation, errors.Join(core.ErrPlaybackStore, err))
}

func enforceStatsBucketRowLimit(count int) error {
	if count > core.MaxStatsBucketRows {
		return core.ErrStatsRowLimit
	}
	return nil
}
