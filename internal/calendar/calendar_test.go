package calendar

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

var (
	errBroken = errors.New("broken")
	oneDay    = core.CalendarRange{From: "2027-03-01", To: "2027-03-01"}
)

type pageStore struct {
	entries []core.CalendarEntry
	summary core.CalendarSummary
	err     error
}

func (s *pageStore) CalendarEntries(
	_ context.Context, _ core.CalendarViewer, _ core.CalendarRange, limit int,
) ([]core.CalendarEntry, error) {
	return s.entries[:min(limit, len(s.entries))], s.err
}

func (s *pageStore) CalendarSummary(context.Context) (core.CalendarSummary, error) {
	return s.summary, s.err
}

type key bool

func (k key) HasKey(context.Context, core.MetadataProviderKind) (bool, error) { return bool(k), nil }

func page(t *testing.T, store *pageStore, configured bool) core.CalendarPage {
	t.Helper()
	service, err := NewService(store, key(configured))
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Page(t.Context(), core.CalendarViewer{}, oneDay)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPageSaysWhenItIsCut(t *testing.T) {
	t.Parallel()
	full := slices.Repeat([]core.CalendarEntry{{}}, core.MaxCalendarEntries)
	if got := page(t, &pageStore{entries: full}, true); got.Truncated || len(got.Entries) != core.MaxCalendarEntries {
		t.Errorf("a full page has %d dates, truncated=%t", len(got.Entries), got.Truncated)
	}
	if got := page(t, &pageStore{entries: append(full, core.CalendarEntry{})}, true); !got.Truncated || len(got.Entries) != core.MaxCalendarEntries {
		t.Errorf("a longer one has %d dates, truncated=%t", len(got.Entries), got.Truncated)
	}
}

// Without a credential the last dates stay, and the page says why they get old.
func TestPageWithoutACredentialKeepsTheDates(t *testing.T) {
	t.Parallel()
	store := &pageStore{entries: make([]core.CalendarEntry, 2), summary: core.CalendarSummary{Failure: core.CalendarUnavailable, LeftOut: 3}}
	if got := page(t, store, false); got.Failure != core.CalendarNotConfigured || len(got.Entries) != 2 || got.LeftOut != 3 {
		t.Errorf("without a credential: %+v", got.CalendarSummary)
	}
	if got := page(t, store, true); got.Failure != core.CalendarUnavailable {
		t.Errorf("with one: %+v", got.CalendarSummary)
	}
}

func TestPageReportsAStoreFailure(t *testing.T) {
	t.Parallel()
	service, err := NewService(&pageStore{err: errBroken}, key(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Page(t.Context(), core.CalendarViewer{}, oneDay); !errors.Is(err, errBroken) {
		t.Errorf("error = %v", err)
	}
	if _, err := NewService(nil, key(true)); err == nil {
		t.Error("a service without a store was made")
	}
}
