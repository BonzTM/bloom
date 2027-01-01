package catalog

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

// busyCatalogSource is busy for the first calls of each operation.
type busyCatalogSource struct {
	revalidationCatalogSource
	busy  int
	calls map[string]int
}

func (s *busyCatalogSource) answer(operation string) error {
	s.calls[operation]++
	if s.calls[operation] <= s.busy {
		return &core.MediaServerError{Kind: core.MediaServerSaturated, Operation: operation, Retryable: true}
	}
	return nil
}

func (s *busyCatalogSource) Libraries(ctx context.Context, id string) ([]core.Library, error) {
	if err := s.answer("libraries"); err != nil {
		return nil, err
	}
	return s.revalidationCatalogSource.Libraries(ctx, id)
}

func (s *busyCatalogSource) CatalogItems(ctx context.Context, id, library string, start, limit int) (core.LibraryCatalogPage, error) {
	if err := s.answer("items"); err != nil {
		return core.LibraryCatalogPage{}, err
	}
	return s.revalidationCatalogSource.CatalogItems(ctx, id, library, start, limit)
}

func (s *busyCatalogSource) CatalogItemIDs(ctx context.Context, id string, ids []string) (core.Listing[string], error) {
	if err := s.answer("ids"); err != nil {
		return core.Listing[string]{}, err
	}
	return s.revalidationCatalogSource.CatalogItemIDs(ctx, id, ids)
}

func runBusySync(t *testing.T, busy int) (*fakeCatalogStore, *busyCatalogSource, time.Duration) {
	t.Helper()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	store, clock := catalogWorkerStore(now), testutil.NewFakeClock(now)
	store.missingIDs = []string{"deleted"}
	source := &busyCatalogSource{busy: busy, calls: map[string]int{}}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: source, Clock: clock, Metrics: &fakeCatalogMetrics{}, Logger: slog.New(slog.DiscardHandler),
		Wait: func(_ context.Context, pause time.Duration, _ <-chan struct{}) error {
			clock.Advance(pause)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil && busy < 10 {
		t.Fatalf("runOnce: %v", err)
	}
	return store, source, clock.Now().Sub(now)
}

// Bloom's own limit is no failure of a sync: each step asks again after a short pause.
func TestWorkerCompletesASyncThatFindsBloomBusy(t *testing.T) {
	store, source, took := runBusySync(t, 2)
	if !store.finished || store.failedWith != "" {
		t.Fatalf("finished = %t, failed with %q", store.finished, store.failedWith)
	}
	for _, operation := range []string{"libraries", "items", "ids"} {
		if source.calls[operation] != 3 {
			t.Errorf("%s was asked %d times, want 3", operation, source.calls[operation])
		}
	}
	if len(store.committed) != 1 || len(store.archivedIDs) != 1 || took > time.Minute {
		t.Fatalf("items %v, archived %v, after %s", store.committed, store.archivedIDs, took)
	}
}

func TestWorkerGivesUpOnASyncWhenBloomStaysBusy(t *testing.T) {
	store, source, took := runBusySync(t, 1000)
	if store.finished || store.failedWith == "" || source.calls["libraries"] != 12 || took > 5*time.Minute {
		t.Fatalf("finished = %t, failed with %q after %d calls and %s", store.finished, store.failedWith, source.calls["libraries"], took)
	}
}
