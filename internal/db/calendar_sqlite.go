package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteCalendarQueries struct{ q *sqlite.Queries }

func newSQLiteCalendar(pool *sql.DB) *CalendarStore {
	return &CalendarStore{
		queries: sqliteCalendarQueries{sqliteQueries(pool)},
		write: func(ctx context.Context, work func(calendarQueries) error) error {
			return withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
				return work(sqliteCalendarQueries{sqlite.New(conn)})
			})
		},
	}
}

func (c sqliteCalendarQueries) wanted(
	ctx context.Context, endedBefore time.Time, limit int,
) ([]core.MetadataTitleKey, int, error) {
	rows, err := c.q.ListWantedCalendarTitles(ctx, sqlite.ListWantedCalendarTitlesParams{
		EndedBefore: formatSQLiteTime(endedBefore), RowLimit: int64(limit),
	})
	if err != nil || len(rows) == 0 {
		return nil, 0, err
	}
	keys := make([]core.MetadataTitleKey, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, calendarKey(row.Kind, row.Provider, row.ProviderID))
	}
	return keys, int(rows[0].Total), nil
}

func (c sqliteCalendarQueries) titleStates(ctx context.Context) ([]core.CalendarTitleState, error) {
	rows, err := c.q.ListCalendarTitleStates(ctx)
	if err != nil {
		return nil, err
	}
	states := make([]core.CalendarTitleState, 0, len(rows))
	for _, row := range rows {
		attempted, err := parseSQLiteTime(row.AttemptedAt)
		if err != nil {
			return nil, err
		}
		states = append(states, core.CalendarTitleState{
			Key: calendarKey(row.Kind, row.Provider, row.ProviderID), Ended: row.Ended != 0, AttemptedAt: attempted,
		})
	}
	return states, nil
}

func (c sqliteCalendarQueries) reader(ctx context.Context) (core.CalendarReaderState, error) {
	row, err := c.q.GetCalendarReader(ctx)
	if err != nil {
		return core.CalendarReaderState{}, err
	}
	retryAt, err := sqliteOptionalTime(row.RetryAt)
	return core.CalendarReaderState{
		LeftOut: int(row.LeftOut), Failure: core.CalendarFailure(row.Failure), RetryAt: retryAt,
	}, err
}

func (c sqliteCalendarQueries) claim(
	ctx context.Context, lease core.CalendarLease, now, latestExpiry time.Time,
) (int64, error) {
	return c.q.ClaimCalendarReader(ctx, sqlite.ClaimCalendarReaderParams{
		LeaseToken: lease.Token, LeaseExpiresAt: sqliteNullableTime(&lease.ExpiresAt),
		Now: sqliteNullableTime(&now), LatestExpiry: sqliteNullableTime(&latestExpiry),
	})
}

func (c sqliteCalendarQueries) renew(ctx context.Context, lease core.CalendarLease) (int64, error) {
	return c.q.RenewCalendarReader(ctx, sqlite.RenewCalendarReaderParams{
		LeaseToken: lease.Token, LeaseExpiresAt: sqliteNullableTime(&lease.ExpiresAt),
	})
}

func (c sqliteCalendarQueries) release(
	ctx context.Context, token string, state core.CalendarReaderState,
) (int64, error) {
	return c.q.ReleaseCalendarReader(ctx, sqlite.ReleaseCalendarReaderParams{
		LeaseToken: token, LeftOut: int64(state.LeftOut), Failure: string(state.Failure),
		RetryAt: sqliteNullableTime(state.RetryAt),
	})
}

func (c sqliteCalendarQueries) saveTitle(ctx context.Context, title core.MetadataDates, at time.Time) error {
	return c.q.SaveCalendarTitle(ctx, sqlite.SaveCalendarTitleParams{
		Kind: string(title.Kind), Provider: string(title.Provider), ProviderID: title.ProviderID,
		Title: title.Title, ReleaseYear: int64(title.Year), PosterPath: title.PosterPath, Ended: boolToInt64(title.Ended),
		AttemptedAt: formatSQLiteTime(at), ReadAt: sqliteNullableTime(&at),
	})
}

func (c sqliteCalendarQueries) failTitle(ctx context.Context, key core.MetadataTitleKey, at time.Time) error {
	return c.q.FailCalendarTitle(ctx, sqlite.FailCalendarTitleParams{
		Kind: string(key.Kind), Provider: string(key.Provider), ProviderID: key.ProviderID, AttemptedAt: formatSQLiteTime(at),
	})
}

func (c sqliteCalendarQueries) deleteTitle(ctx context.Context, key core.MetadataTitleKey) error {
	return c.q.DeleteCalendarTitle(ctx, sqlite.DeleteCalendarTitleParams{
		Kind: string(key.Kind), Provider: string(key.Provider), ProviderID: key.ProviderID,
	})
}

func (c sqliteCalendarQueries) deleteDates(ctx context.Context, key core.MetadataTitleKey) error {
	return c.q.DeleteCalendarDates(ctx, sqlite.DeleteCalendarDatesParams{
		Kind: string(key.Kind), Provider: string(key.Provider), ProviderID: key.ProviderID,
	})
}

func (c sqliteCalendarQueries) createDate(
	ctx context.Context, key core.MetadataTitleKey, date core.MetadataDate,
) error {
	season, episode := calendarNumbers(date)
	return c.q.CreateCalendarDate(ctx, sqlite.CreateCalendarDateParams{
		Kind: string(key.Kind), Provider: string(key.Provider), ProviderID: key.ProviderID,
		ReleaseType: string(date.Type), SeasonNumber: int64(season), EpisodeNumber: int64(episode),
		EpisodeName: date.EpisodeName, Day: string(date.Day),
	})
}

func (c sqliteCalendarQueries) entries(
	ctx context.Context, viewer core.CalendarViewer, days core.CalendarRange, limit int,
) ([]core.CalendarEntry, error) {
	rows, err := c.q.ListCalendarEntries(ctx, sqlite.ListCalendarEntriesParams{
		AccountID: viewer.AccountID, AllRequests: viewer.AllRequests,
		FromDay: string(days.From), ToDay: string(days.To), RowLimit: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	entries := make([]core.CalendarEntry, 0, len(rows))
	for _, row := range rows {
		entry := core.CalendarEntry{
			MetadataDate: storedCalendarDate(row.Day, row.ReleaseType, row.EpisodeName, row.SeasonNumber, row.EpisodeNumber),
			Title: storedCalendarTitle(
				calendarKey(row.Kind, row.Provider, row.ProviderID), row.Title, row.PosterPath, int(row.ReleaseYear),
			),
		}
		readAt, err := sqliteOptionalTime(row.ReadAt)
		if err != nil {
			return nil, err
		}
		if readAt != nil {
			entry.ReadAt = *readAt
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (c sqliteCalendarQueries) skipped(ctx context.Context) (int64, error) {
	return c.q.CountSkippedCalendarTitles(ctx)
}

func (c sqliteCalendarQueries) age(ctx context.Context) (*time.Time, error) {
	at, err := c.q.GetCalendarAge(ctx)
	if err != nil {
		return nil, err
	}
	return sqliteOptionalTime(at)
}
