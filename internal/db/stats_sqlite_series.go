package db

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

func (s *sqliteStatsBackend) earliestWatch(ctx context.Context, query core.StatsQuery) (*time.Time, error) {
	started, err := s.q.StatsEarliestWatch(ctx, query.Window.MediaServerID)
	if query.Report == core.StatsReportUser {
		started, err = s.q.StatsEarliestUserWatch(ctx, sqlite.StatsEarliestUserWatchParams{
			UserServerID: query.UserServerID, MediaUserID: query.MediaUserID,
		})
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, statsStoreError("query earliest statistics watch", err)
	}
	parsed, err := parseSQLiteTime(started)
	if err != nil {
		return nil, statsStoreError("map earliest statistics watch", err)
	}
	return &parsed, nil
}

func (s *sqliteStatsBackend) bucketRows(ctx context.Context, query core.StatsQuery) ([]core.StatsBucketRow, error) {
	filter, slot := sqliteStatsFilter(query), query.Window.SlotSeconds()
	rows, err := s.q.StatsSlotRows(ctx, sqlite.StatsSlotRowsParams{
		SlotSeconds: slot, WindowStart: filter.start, WindowEnd: filter.end,
		MediaServerFilter: filter.server, LibraryFilter: filter.library,
		UserServerFilter: filter.userServer, MediaUserFilter: filter.user, RowLimit: core.MaxStatsBucketRows + 1,
	})
	if err != nil {
		return nil, statsStoreError("query statistics buckets", err)
	}
	if err := enforceStatsBucketRowLimit(len(rows)); err != nil {
		return nil, err
	}
	result := make([]core.StatsBucketRow, 0, len(rows))
	for _, row := range rows {
		seconds, mapErr := statsValueInt64(row.WatchSeconds)
		if mapErr != nil {
			return nil, statsStoreError("map statistics buckets", mapErr)
		}
		result = append(result, core.StatsBucketRow{
			StartedAt: slotTime(row.Slot, slot), Plays: row.Plays, WatchSeconds: seconds,
		})
	}
	return result, nil
}

func (s *sqliteStatsBackend) transcodeReasons(
	ctx context.Context, query core.StatsQuery,
) ([]core.StatsBreakdown, error) {
	rows, err := s.q.StatsTranscodeReasons(ctx, sqlite.StatsTranscodeReasonsParams(sqliteStatsFilter(query).params()))
	if err != nil {
		return nil, statsStoreError("query statistics transcode reasons", err)
	}
	groups := make([]core.StatsBreakdown, 0, len(rows))
	for _, row := range rows {
		group, mapErr := mapStatsBreakdown(row.Reasons, row.Plays, row.WatchSeconds)
		if mapErr != nil {
			return nil, statsStoreError("map statistics transcode reasons", mapErr)
		}
		groups = append(groups, group)
	}
	return splitReasonGroups(groups)
}

func (s *sqliteStatsBackend) concurrencySlots(
	ctx context.Context, query core.StatsQuery,
) ([]statsConcurrencySlot, error) {
	filter, slot := sqliteStatsFilter(query), query.Window.SlotSeconds()
	rows, err := s.q.StatsConcurrencySlots(ctx, sqlite.StatsConcurrencySlotsParams{
		LeadStart:   formatSQLiteTime(query.Window.Start.Add(-statsConcurrencyLead)),
		WindowStart: filter.start, WindowEnd: filter.end, SlotSeconds: slot,
		MediaServerFilter: filter.server, LibraryFilter: filter.library,
		UserServerFilter: filter.userServer, MediaUserFilter: filter.user, RowLimit: core.MaxStatsBucketRows + 1,
	})
	if err != nil {
		return nil, statsStoreError("query statistics concurrency", err)
	}
	if err := enforceStatsBucketRowLimit(len(rows)); err != nil {
		return nil, err
	}
	result := make([]statsConcurrencySlot, 0, len(rows))
	for _, row := range rows {
		result = append(result, statsConcurrencySlot{at: slotTime(row.Slot, slot), peak: row.Peak, net: row.Net})
	}
	return result, nil
}

func (s *sqliteStatsBackend) unmeasuredPlays(ctx context.Context, query core.StatsQuery) (int64, error) {
	plays, err := s.q.StatsUnmeasuredPlays(ctx, sqlite.StatsUnmeasuredPlaysParams(sqliteStatsFilter(query).params()))
	if err != nil {
		return 0, statsStoreError("count statistics plays without intervals", err)
	}
	return plays, nil
}
