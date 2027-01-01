package calendar

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// memory is a store for one process. The suite in internal/db proves the worker
// against the real databases.
type memory struct {
	wanted []core.MetadataTitleKey
	states map[core.MetadataTitleKey]core.CalendarTitleState
	dates  map[core.MetadataTitleKey][]core.MetadataDate
	reader core.CalendarReaderState
	lost   bool
	// failing breaks the list of wanted titles.
	failing atomic.Bool
}

func (m *memory) WantedCalendarTitles(context.Context, time.Time, int) ([]core.MetadataTitleKey, int, error) {
	if m.failing.Load() {
		return nil, 0, errBroken
	}
	return m.wanted, len(m.wanted), nil
}

func (m *memory) CalendarTitleStates(context.Context) ([]core.CalendarTitleState, error) {
	states := make([]core.CalendarTitleState, 0, len(m.states))
	for _, state := range m.states {
		states = append(states, state)
	}
	return states, nil
}

func (m *memory) CalendarReaderState(context.Context) (core.CalendarReaderState, error) {
	return m.reader, nil
}

func (m *memory) ClaimCalendar(context.Context, core.CalendarLease, time.Time) (bool, error) {
	return true, nil
}

func (m *memory) ReleaseCalendar(_ context.Context, _ string, state core.CalendarReaderState) error {
	m.reader = state
	return nil
}

func (m *memory) SaveCalendarTitle(_ context.Context, _ core.CalendarLease, title core.MetadataDates, at time.Time) error {
	if m.lost {
		return core.ErrCalendarLeaseLost
	}
	key := core.MetadataKey(title.MetadataTitle)
	m.states[key] = core.CalendarTitleState{Key: key, Ended: title.Ended, AttemptedAt: at}
	m.dates[key] = title.Dates
	return nil
}

func (m *memory) FailCalendarTitles(_ context.Context, _ core.CalendarLease, keys []core.MetadataTitleKey, at time.Time) error {
	for _, key := range keys {
		m.states[key] = core.CalendarTitleState{Key: key, AttemptedAt: at}
	}
	return nil
}

func (m *memory) DropCalendarTitles(_ context.Context, _ core.CalendarLease, keys []core.MetadataTitleKey) error {
	for _, key := range keys {
		delete(m.states, key)
	}
	return nil
}

type source struct {
	key

	asked  atomic.Int64
	answer func(number string) (core.MetadataDates, error)
	probe  error
}

func (s *source) MovieDates(_ context.Context, number string) (core.MetadataDates, error) {
	s.asked.Add(1)
	return s.answer(number)
}

func (s *source) SeriesDates(ctx context.Context, number string) (core.MetadataSeriesDates, error) {
	dates, err := s.MovieDates(ctx, number)
	return core.MetadataSeriesDates{MetadataDates: dates}, err
}

func (s *source) Probe(context.Context) error { return s.probe }

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func movie(number string) core.MetadataTitleKey {
	return core.MetadataTitleKey{Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: number}
}

func film(number string, days ...core.CalendarDay) core.MetadataDates {
	dates := core.MetadataDates{
		Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: number, Title: "Film",
	}
	for _, day := range days {
		dates.Dates = append(dates.Dates, core.MetadataDate{Day: day, Type: core.MetadataReleaseDigital})
	}
	return dates
}

func newTestWorker(t *testing.T, configured bool, wanted ...core.MetadataTitleKey) (*Worker, *memory, *source) {
	t.Helper()
	store := &memory{
		wanted: wanted, states: map[core.MetadataTitleKey]core.CalendarTitleState{}, dates: map[core.MetadataTitleKey][]core.MetadataDate{},
	}
	titles := &source{key: key(configured), answer: func(number string) (core.MetadataDates, error) { return film(number), nil }}
	worker, err := NewWorker(WorkerDependencies{
		Queue: store, Leases: store, Writer: store, Source: titles, Clock: wallClock{}, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return worker, store, titles
}

// Spec 0006: once a day. A failed pass is repeated.
func TestRunReadsEachTitleOnceADayUntilItStops(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		worker, store, titles := newTestWorker(t, true, movie("1"))
		store.failing.Store(true)
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- worker.Run(ctx) }()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if titles.asked.Load() != 0 {
			t.Errorf("asked %d times although the store failed", titles.asked.Load())
		}
		store.failing.Store(false)
		time.Sleep(22 * time.Hour)
		synctest.Wait()
		if titles.asked.Load() != 1 {
			t.Errorf("after 22 hours: asked %d times, want 1", titles.asked.Load())
		}
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if titles.asked.Load() != 2 {
			t.Errorf("after 24 hours: asked %d times, want 2", titles.asked.Load())
		}
		stop()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
	})
}

func TestWithoutACredentialNothingIsAsked(t *testing.T) {
	t.Parallel()
	worker, _, titles := newTestWorker(t, false, movie("1"))
	if err := worker.RunOnce(t.Context()); err != nil || titles.asked.Load() != 0 {
		t.Errorf("RunOnce = %v, asked %d", err, titles.asked.Load())
	}
}

// Broken titles in a row must not stop the ones after them. Only the provider itself
// tells that it is away.
func TestOnlyTheProviderStopsAPass(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		title, probe error
		asked        int64
		failure      core.CalendarFailure
	}{
		"broken titles":             {core.ErrMetadataUnavailable, nil, 3, ""},
		"unknown numbers":           {core.ErrNotFound, core.ErrMetadataUnreachable, 3, ""},
		"a provider that is away":   {core.ErrMetadataUnreachable, core.ErrMetadataUnreachable, 1, core.CalendarUnavailable},
		"a login page for each URL": {core.ErrMetadataMalformed, core.ErrMetadataMalformed, 1, core.CalendarUnavailable},
		"a refused credential":      {core.ErrMetadataUnauthorized, core.ErrMetadataUnauthorized, 1, core.CalendarUnauthorized},
		"a removed credential":      {core.ErrMetadataNotConfigured, core.ErrMetadataNotConfigured, 1, core.CalendarNotConfigured},
	} {
		worker, store, titles := newTestWorker(t, true, movie("1"), movie("2"), movie("3"))
		titles.probe = test.probe
		titles.answer = func(string) (core.MetadataDates, error) { return core.MetadataDates{}, test.title }
		if err := worker.RunOnce(t.Context()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		tried := map[int64]int{3: 3, 1: 0}[test.asked]
		if titles.asked.Load() != test.asked || store.reader.Failure != test.failure || len(store.states) != tried {
			t.Errorf("%s: asked %d, failure %q, %d titles tried, want %d, %q, %d",
				name, titles.asked.Load(), store.reader.Failure, len(store.states), test.asked, test.failure, tried)
		}
	}
}

// A provider that answers with another title must not be asked each minute.
func TestAnotherTitleCountsAsBroken(t *testing.T) {
	t.Parallel()
	worker, store, titles := newTestWorker(t, true, movie("1"))
	titles.answer = func(string) (core.MetadataDates, error) { return film("2"), nil }
	for range 2 {
		if err := worker.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if _, tried := store.states[movie("1")]; !tried || len(store.states) != 1 || titles.asked.Load() != 1 {
		t.Errorf("states = %v after %d reads", store.states, titles.asked.Load())
	}
}

// Spec 0006: at most 4 calls a second, also when another process just stopped reading.
func TestANewReaderKeepsTheDistanceToTheOneBefore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		worker, _, titles := newTestWorker(t, true, movie("1"))
		claimed, first := time.Now(), time.Time{}
		titles.answer = func(number string) (core.MetadataDates, error) {
			first = time.Now()
			return film(number), nil
		}
		if err := worker.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
		if gap := first.Sub(claimed); gap < 250*time.Millisecond {
			t.Errorf("the first call came %s after the claim, want at least 250ms", gap)
		}
	})
}

func TestALostLeaseStopsThePass(t *testing.T) {
	t.Parallel()
	worker, store, titles := newTestWorker(t, true, movie("1"), movie("2"))
	store.lost = true
	if err := worker.RunOnce(t.Context()); !errors.Is(err, core.ErrCalendarLeaseLost) || titles.asked.Load() != 1 {
		t.Errorf("RunOnce = %v after %d reads", err, titles.asked.Load())
	}
}

func TestPastDaysAndLongSeriesAreCut(t *testing.T) {
	t.Parallel()
	worker, store, titles := newTestWorker(t, true, movie("1"))
	today := time.Now().UTC()
	day := func(offset int) core.CalendarDay { return core.NewCalendarDay(today.AddDate(0, 0, offset)) }
	days := []core.CalendarDay{day(-63), day(-62), day(0)}
	for offset := 600; offset > 0; offset-- {
		days = append(days, day(offset))
	}
	titles.answer = func(string) (core.MetadataDates, error) { return film("1", days...), nil }
	if err := worker.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	kept := store.dates[movie("1")]
	if len(kept) != core.MaxCalendarTitleDates || kept[0].Day != day(-62) || kept[1].Day != day(0) || kept[499].Day != day(498) {
		t.Errorf("kept %d dates from %v", len(kept), kept[0])
	}
}

// A clock that was wrong once must not hide a title or stop the calendar.
func TestStoredTimesOfAWrongClockDoNotCount(t *testing.T) {
	t.Parallel()
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	due := func(at time.Time) bool {
		return len(dueTitles([]core.MetadataTitleKey{movie("1")}, []core.CalendarTitleState{{Key: movie("1"), AttemptedAt: at}}, now)) == 1
	}
	offsets := []time.Duration{-24 * time.Hour, -22 * time.Hour, 30 * time.Second, 2 * time.Hour}
	got := make([]string, 0, len(offsets))
	for _, offset := range offsets {
		pause := now.Add(offset)
		got = append(got, fmt.Sprintf("%s due=%t waits=%t", offset, due(now.Add(offset)), waiting(&pause, now)))
	}
	want := "-24h0m0s due=true waits=false, -22h0m0s due=false waits=false, 30s due=false waits=true, 2h0m0s due=true waits=false"
	if strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
}
