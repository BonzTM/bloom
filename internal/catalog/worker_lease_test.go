package catalog

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

// slowWorld makes each step of a sync take its longest time, and reports each step
// that ends after the lease. Another Bloom could own the sync by then.
type slowWorld struct {
	*fakeCatalogStore
	t      *testing.T
	clock  *testutil.FakeClock
	lease  time.Time
	source busyCatalogSource
}

func (s *slowWorld) step(name string, takes time.Duration) {
	s.t.Helper()
	s.clock.Advance(takes)
	if now := s.clock.Now(); !now.Before(s.lease) {
		s.t.Errorf("%s ends %s after the lease", name, now.Sub(s.lease))
	}
}

func (s *slowWorld) ClaimLibrarySync(ctx context.Context, lease core.LibrarySyncLease, now, due time.Time) (core.LibrarySync, error) {
	s.lease = lease.ExpiresAt
	sync, err := s.fakeCatalogStore.ClaimLibrarySync(ctx, lease, now, due)
	s.step("claim", defaultStoreTimeout)
	return sync, err
}

func (s *slowWorld) CommitLibrarySyncPage(
	ctx context.Context, sync core.LibrarySync, items []core.LibraryItem, cursor string, now time.Time,
) (core.LibrarySync, error) {
	s.step("commit", defaultStoreTimeout)
	s.lease = *sync.LeaseExpiresAt
	return s.fakeCatalogStore.CommitLibrarySyncPage(ctx, sync, items, cursor, now)
}

func (s *slowWorld) CommitLibrarySyncArchives(
	ctx context.Context, sync core.LibrarySync, ids []string, cursor string, now time.Time,
) (core.LibrarySync, error) {
	s.step("archive", defaultStoreTimeout)
	s.lease = *sync.LeaseExpiresAt
	return s.fakeCatalogStore.CommitLibrarySyncArchives(ctx, sync, ids, cursor, now)
}

func (s *slowWorld) ListLibrarySyncMissingIDs(ctx context.Context, sync core.LibrarySync, after string, limit int) ([]string, error) {
	s.step("missing items", defaultStoreTimeout)
	return s.fakeCatalogStore.ListLibrarySyncMissingIDs(ctx, sync, after, limit)
}

func (s *slowWorld) RecordLibraryWalk(ctx context.Context, sync core.LibrarySync, libraryID string) error {
	s.step("library walk", defaultStoreTimeout)
	return s.fakeCatalogStore.RecordLibraryWalk(ctx, sync, libraryID)
}

func (s *slowWorld) FinishLibrarySync(ctx context.Context, sync core.LibrarySync, now time.Time) (core.LibrarySync, error) {
	if deadline, ok := ctx.Deadline(); ok {
		s.step("finish", time.Until(deadline))
	}
	return s.fakeCatalogStore.FinishLibrarySync(ctx, sync, now)
}

func (s *slowWorld) GetExclusions(context.Context, string) (core.MediaServerExclusions, error) {
	s.step("exclusions", defaultStoreTimeout)
	return core.MediaServerExclusions{}, nil
}

// slowSource takes as long as a call that waits for its place and is then slow.
type slowSource struct{ world *slowWorld }

func (s slowSource) Libraries(ctx context.Context, id string) ([]core.Library, error) {
	s.world.step("libraries", core.MaxBackgroundMediaCall)
	return s.world.source.Libraries(ctx, id)
}

func (s slowSource) CatalogItems(ctx context.Context, id, library string, start, limit int) (core.LibraryCatalogPage, error) {
	s.world.step("items", core.MaxBackgroundMediaCall)
	return s.world.source.CatalogItems(ctx, id, library, start, limit)
}

func (s slowSource) CatalogItemIDs(ctx context.Context, id string, ids []string) (core.Listing[string], error) {
	s.world.step("item ids", core.MaxBackgroundMediaCall)
	return s.world.source.CatalogItemIDs(ctx, id, ids)
}

func TestWorkerLeaseCoversTheSlowestSteps(t *testing.T) {
	for name, busy := range map[string]int{"free": 0, "busy at first": 2} {
		t.Run(name, func(t *testing.T) {
			now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
			world := &slowWorld{
				fakeCatalogStore: catalogWorkerStore(now), t: t, clock: testutil.NewFakeClock(now),
				source: busyCatalogSource{busy: busy, calls: map[string]int{}},
			}
			world.missingIDs = []string{"deleted"}
			worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
				Store: world, Source: slowSource{world}, Clock: world.clock, Exclusions: world,
				Metrics: &fakeCatalogMetrics{}, Logger: slog.New(slog.DiscardHandler),
				Wait: func(_ context.Context, pause time.Duration, _ <-chan struct{}) error {
					world.step("pause", pause)
					return nil
				},
			})
			if err != nil {
				t.Fatalf("NewWorker: %v", err)
			}
			if err := worker.runOnce(t.Context()); err != nil || !world.finished {
				t.Fatalf("runOnce = %v, finished = %t", err, world.finished)
			}
		})
	}
}
