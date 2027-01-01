package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// maxCalendarClockSkew is how far another process can be ahead. A lease that ends
// later than that after a new one comes from a wrong clock.
const maxCalendarClockSkew = time.Minute

// noCalendarNumber stands for the date of a movie, which has no season and no episode.
const noCalendarNumber = -1

// calendarQueries hides which engine runs a statement.
type calendarQueries interface {
	wanted(ctx context.Context, endedBefore time.Time, limit int) ([]core.MetadataTitleKey, int, error)
	titleStates(ctx context.Context) ([]core.CalendarTitleState, error)
	reader(ctx context.Context) (core.CalendarReaderState, error)
	claim(ctx context.Context, lease core.CalendarLease, now, latestExpiry time.Time) (int64, error)
	renew(ctx context.Context, lease core.CalendarLease) (int64, error)
	release(ctx context.Context, token string, state core.CalendarReaderState) (int64, error)
	saveTitle(ctx context.Context, title core.MetadataDates, at time.Time) error
	failTitle(ctx context.Context, key core.MetadataTitleKey, at time.Time) error
	deleteTitle(ctx context.Context, key core.MetadataTitleKey) error
	deleteDates(ctx context.Context, key core.MetadataTitleKey) error
	createDate(ctx context.Context, key core.MetadataTitleKey, date core.MetadataDate) error
	entries(ctx context.Context, viewer core.CalendarViewer, days core.CalendarRange, limit int) ([]core.CalendarEntry, error)
	skipped(ctx context.Context) (int64, error)
	age(ctx context.Context) (*time.Time, error)
}

// CalendarStore keeps the release dates and decides who sees them.
type CalendarStore struct {
	queries calendarQueries
	write   func(ctx context.Context, work func(calendarQueries) error) error
}

var (
	_ core.CalendarQueue  = (*CalendarStore)(nil)
	_ core.CalendarLeaser = (*CalendarStore)(nil)
	_ core.CalendarWriter = (*CalendarStore)(nil)
	_ core.CalendarReader = (*CalendarStore)(nil)
)

// NewCalendarStore returns the calendar persistence of one engine.
func NewCalendarStore(pool *sql.DB, driver config.Driver) (*CalendarStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("calendar store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLiteCalendar(pool), nil
	case config.DriverPostgres:
		return newPostgresCalendar(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// WantedCalendarTitles returns what to read, in the order of spec 0006, and how
// many titles there are without the limit.
func (s *CalendarStore) WantedCalendarTitles(
	ctx context.Context, endedBefore time.Time, limit int,
) ([]core.MetadataTitleKey, int, error) {
	if limit < 1 || limit > core.MaxCalendarTitles {
		return nil, 0, core.ErrInvalidArgument
	}
	titles, total, err := s.queries.wanted(ctx, endedBefore, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list wanted calendar titles: %w", err)
	}
	return titles, total, nil
}

// CalendarTitleStates returns every title that Bloom tried to read.
func (s *CalendarStore) CalendarTitleStates(ctx context.Context) ([]core.CalendarTitleState, error) {
	states, err := s.queries.titleStates(ctx)
	if err != nil {
		return nil, fmt.Errorf("list calendar title states: %w", err)
	}
	return states, nil
}

// CalendarReaderState returns how the last pass ended.
func (s *CalendarStore) CalendarReaderState(ctx context.Context) (core.CalendarReaderState, error) {
	state, err := s.queries.reader(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return core.CalendarReaderState{}, nil
	}
	if err != nil {
		return core.CalendarReaderState{}, fmt.Errorf("get calendar reader: %w", err)
	}
	return state, nil
}

// ClaimCalendar takes the lease when it is free or ended.
func (s *CalendarStore) ClaimCalendar(ctx context.Context, lease core.CalendarLease, now time.Time) (bool, error) {
	if !core.ValidID(lease.Token) || !lease.ExpiresAt.After(now) {
		return false, core.ErrInvalidArgument
	}
	claimed, err := s.queries.claim(ctx, lease, now, lease.ExpiresAt.Add(maxCalendarClockSkew))
	if err != nil {
		return false, fmt.Errorf("claim calendar: %w", err)
	}
	return claimed == 1, nil
}

// ReleaseCalendar ends the lease and keeps how the pass ended.
func (s *CalendarStore) ReleaseCalendar(ctx context.Context, token string, state core.CalendarReaderState) error {
	released, err := s.queries.release(ctx, token, state)
	if err != nil {
		return fmt.Errorf("release calendar: %w", err)
	}
	if released == 0 {
		return core.ErrCalendarLeaseLost
	}
	return nil
}

// SaveCalendarTitle replaces the title and all its dates, so a moved date has one day.
func (s *CalendarStore) SaveCalendarTitle(
	ctx context.Context, lease core.CalendarLease, title core.MetadataDates, at time.Time,
) error {
	if core.ValidateMetadataTitle(title.MetadataTitle) != nil || len(title.Dates) > core.MaxCalendarTitleDates || at.IsZero() {
		return core.ErrInvalidArgument
	}
	key := core.MetadataKey(title.MetadataTitle)
	return s.leased(ctx, lease, func(queries calendarQueries) error {
		if err := queries.saveTitle(ctx, title, at); err != nil {
			return fmt.Errorf("save calendar title: %w", err)
		}
		if err := queries.deleteDates(ctx, key); err != nil {
			return fmt.Errorf("delete calendar dates: %w", err)
		}
		for _, date := range title.Dates {
			if err := queries.createDate(ctx, key, date); err != nil {
				return fmt.Errorf("create calendar date: %w", err)
			}
		}
		return nil
	})
}

// FailCalendarTitles records a try and keeps the dates.
func (s *CalendarStore) FailCalendarTitles(
	ctx context.Context, lease core.CalendarLease, titles []core.MetadataTitleKey, at time.Time,
) error {
	return s.leased(ctx, lease, func(queries calendarQueries) error {
		for _, key := range titles {
			if err := queries.failTitle(ctx, key, at); err != nil {
				return fmt.Errorf("fail calendar title: %w", err)
			}
		}
		return nil
	})
}

// DropCalendarTitles removes titles that nobody wants any more.
func (s *CalendarStore) DropCalendarTitles(
	ctx context.Context, lease core.CalendarLease, titles []core.MetadataTitleKey,
) error {
	return s.leased(ctx, lease, func(queries calendarQueries) error {
		for _, key := range titles {
			if err := queries.deleteTitle(ctx, key); err != nil {
				return fmt.Errorf("delete calendar title: %w", err)
			}
		}
		return nil
	})
}

// leased renews the lease first. That also locks its row, so a process that lost
// the lease cannot write after the new owner.
func (s *CalendarStore) leased(
	ctx context.Context, lease core.CalendarLease, work func(calendarQueries) error,
) error {
	if !core.ValidID(lease.Token) {
		return core.ErrInvalidArgument
	}
	return s.write(ctx, func(queries calendarQueries) error {
		renewed, err := queries.renew(ctx, lease)
		if err != nil {
			return fmt.Errorf("renew calendar lease: %w", err)
		}
		if renewed == 0 {
			return core.ErrCalendarLeaseLost
		}
		return work(queries)
	})
}

// CalendarEntries returns the dates that the viewer may see, by day.
func (s *CalendarStore) CalendarEntries(
	ctx context.Context, viewer core.CalendarViewer, days core.CalendarRange, limit int,
) ([]core.CalendarEntry, error) {
	if !core.ValidID(viewer.AccountID) || days.From == "" || days.To == "" || limit < 1 || limit > core.MaxCalendarEntries+1 {
		return nil, core.ErrInvalidArgument
	}
	entries, err := s.queries.entries(ctx, viewer, days, limit)
	if err != nil {
		return nil, fmt.Errorf("list calendar entries: %w", err)
	}
	return entries, nil
}

// CalendarSummary describes the whole calendar.
func (s *CalendarStore) CalendarSummary(ctx context.Context) (core.CalendarSummary, error) {
	state, err := s.CalendarReaderState(ctx)
	if err != nil {
		return core.CalendarSummary{}, err
	}
	skipped, err := s.queries.skipped(ctx)
	if err != nil {
		return core.CalendarSummary{}, fmt.Errorf("count skipped calendar titles: %w", err)
	}
	age, err := s.queries.age(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return core.CalendarSummary{}, fmt.Errorf("get calendar age: %w", err)
	}
	return core.CalendarSummary{ReadAt: age, Failure: state.Failure, LeftOut: state.LeftOut, Skipped: int(skipped)}, nil
}

func calendarKey(kind, provider, providerID string) core.MetadataTitleKey {
	return core.MetadataTitleKey{
		Kind: core.MediaKind(kind), Provider: core.MetadataProviderKind(provider), ProviderID: providerID,
	}
}

// calendarNumbers are how the season and the episode are stored.
func calendarNumbers(date core.MetadataDate) (season, episode int32) {
	if date.Type != core.CalendarReleaseEpisode {
		return noCalendarNumber, noCalendarNumber
	}
	return int32(date.Season), int32(date.Episode) //nolint:gosec // The provider adapter bounds both.
}

func storedCalendarDate(day, releaseType, name string, season, episode int64) core.MetadataDate {
	return core.MetadataDate{
		Day: core.CalendarDay(day), Type: core.MetadataReleaseType(releaseType), EpisodeName: name,
		Season: int(max(season, 0)), Episode: int(max(episode, 0)),
	}
}

func storedCalendarTitle(key core.MetadataTitleKey, title, poster string, year int) core.MetadataTitle {
	return core.MetadataTitle{
		Kind: key.Kind, Provider: key.Provider, ProviderID: key.ProviderID, Title: title, Year: year, PosterPath: poster,
	}
}
