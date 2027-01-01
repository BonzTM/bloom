package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresCalendarQueries struct{ q *postgres.Queries }

func newPostgresCalendar(pool *sql.DB) *CalendarStore {
	return &CalendarStore{
		queries: postgresCalendarQueries{postgres.New(pool)},
		write: func(ctx context.Context, work func(calendarQueries) error) error {
			return withTransaction(ctx, pool, func(tx *sql.Tx) error {
				return work(postgresCalendarQueries{postgres.New(tx)})
			})
		},
	}
}

func (c postgresCalendarQueries) wanted(
	ctx context.Context, endedBefore time.Time, limit int,
) ([]core.MetadataTitleKey, int, error) {
	rows, err := c.q.ListWantedCalendarTitles(ctx, postgres.ListWantedCalendarTitlesParams{
		EndedBefore: core.NormalizeTime(endedBefore), RowLimit: int64(limit),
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

func (c postgresCalendarQueries) titleStates(ctx context.Context) ([]core.CalendarTitleState, error) {
	rows, err := c.q.ListCalendarTitleStates(ctx)
	if err != nil {
		return nil, err
	}
	states := make([]core.CalendarTitleState, 0, len(rows))
	for _, row := range rows {
		attempted := core.NormalizeTime(row.AttemptedAt)
		states = append(states, core.CalendarTitleState{
			Key: calendarKey(row.Kind, row.Provider, row.ProviderID), Ended: row.Ended, AttemptedAt: attempted,
		})
	}
	return states, nil
}

func (c postgresCalendarQueries) reader(ctx context.Context) (core.CalendarReaderState, error) {
	row, err := c.q.GetCalendarReader(ctx)
	if err != nil {
		return core.CalendarReaderState{}, err
	}
	return core.CalendarReaderState{
		LeftOut: int(row.LeftOut), Failure: core.CalendarFailure(row.Failure), RetryAt: timeFromNull(row.RetryAt),
	}, nil
}

func (c postgresCalendarQueries) claim(
	ctx context.Context, lease core.CalendarLease, now, latestExpiry time.Time,
) (int64, error) {
	return c.q.ClaimCalendarReader(ctx, postgres.ClaimCalendarReaderParams{
		LeaseToken: lease.Token, LeaseExpiresAt: nullableTime(&lease.ExpiresAt),
		Now: nullableTime(&now), LatestExpiry: nullableTime(&latestExpiry),
	})
}

func (c postgresCalendarQueries) renew(ctx context.Context, lease core.CalendarLease) (int64, error) {
	return c.q.RenewCalendarReader(ctx, postgres.RenewCalendarReaderParams{
		LeaseToken: lease.Token, LeaseExpiresAt: nullableTime(&lease.ExpiresAt),
	})
}

func (c postgresCalendarQueries) release(
	ctx context.Context, token string, state core.CalendarReaderState,
) (int64, error) {
	return c.q.ReleaseCalendarReader(ctx, postgres.ReleaseCalendarReaderParams{
		LeaseToken: token, LeftOut: int64(state.LeftOut), Failure: string(state.Failure),
		RetryAt: nullableTime(state.RetryAt),
	})
}

func (c postgresCalendarQueries) saveTitle(ctx context.Context, title core.MetadataDates, at time.Time) error {
	year := int32(title.Year) //nolint:gosec // ValidateMetadataTitle bounds it to 9999.
	return c.q.SaveCalendarTitle(ctx, postgres.SaveCalendarTitleParams{
		Kind: string(title.Kind), Provider: string(title.Provider), ProviderID: title.ProviderID,
		Title: title.Title, ReleaseYear: year, PosterPath: title.PosterPath, Ended: title.Ended,
		AttemptedAt: core.NormalizeTime(at), ReadAt: nullableTime(&at),
	})
}

func (c postgresCalendarQueries) failTitle(ctx context.Context, key core.MetadataTitleKey, at time.Time) error {
	return c.q.FailCalendarTitle(ctx, postgres.FailCalendarTitleParams{
		Kind: string(key.Kind), Provider: string(key.Provider), ProviderID: key.ProviderID, AttemptedAt: core.NormalizeTime(at),
	})
}

func (c postgresCalendarQueries) deleteTitle(ctx context.Context, key core.MetadataTitleKey) error {
	return c.q.DeleteCalendarTitle(ctx, postgres.DeleteCalendarTitleParams{
		Kind: string(key.Kind), Provider: string(key.Provider), ProviderID: key.ProviderID,
	})
}

func (c postgresCalendarQueries) deleteDates(ctx context.Context, key core.MetadataTitleKey) error {
	return c.q.DeleteCalendarDates(ctx, postgres.DeleteCalendarDatesParams{
		Kind: string(key.Kind), Provider: string(key.Provider), ProviderID: key.ProviderID,
	})
}

func (c postgresCalendarQueries) createDate(
	ctx context.Context, key core.MetadataTitleKey, date core.MetadataDate,
) error {
	season, episode := calendarNumbers(date)
	return c.q.CreateCalendarDate(ctx, postgres.CreateCalendarDateParams{
		Kind: string(key.Kind), Provider: string(key.Provider), ProviderID: key.ProviderID,
		ReleaseType: string(date.Type), SeasonNumber: season, EpisodeNumber: episode,
		EpisodeName: date.EpisodeName, Day: string(date.Day),
	})
}

func (c postgresCalendarQueries) entries(
	ctx context.Context, viewer core.CalendarViewer, days core.CalendarRange, limit int,
) ([]core.CalendarEntry, error) {
	rows, err := c.q.ListCalendarEntries(ctx, postgres.ListCalendarEntriesParams{
		AccountID: viewer.AccountID, AllRequests: viewer.AllRequests,
		FromDay: string(days.From), ToDay: string(days.To), RowLimit: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	entries := make([]core.CalendarEntry, 0, len(rows))
	for _, row := range rows {
		entry := core.CalendarEntry{
			MetadataDate: storedCalendarDate(row.Day, row.ReleaseType, row.EpisodeName, int64(row.SeasonNumber), int64(row.EpisodeNumber)),
			Title: storedCalendarTitle(
				calendarKey(row.Kind, row.Provider, row.ProviderID), row.Title, row.PosterPath, int(row.ReleaseYear),
			),
		}
		if readAt := timeFromNull(row.ReadAt); readAt != nil {
			entry.ReadAt = *readAt
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (c postgresCalendarQueries) skipped(ctx context.Context) (int64, error) {
	return c.q.CountSkippedCalendarTitles(ctx)
}

func (c postgresCalendarQueries) age(ctx context.Context) (*time.Time, error) {
	at, err := c.q.GetCalendarAge(ctx)
	if err != nil {
		return nil, err
	}
	return timeFromNull(at), nil
}
