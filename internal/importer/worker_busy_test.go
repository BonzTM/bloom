package importer

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

// busyReporting and busyItems are busy for their first calls.
type busyReporting struct {
	reportingStub
	busy, calls int
}

func (s *busyReporting) PlaybackReporting(ctx context.Context, id string, cursor int64, limit int) (core.PlaybackReportingPage, error) {
	if s.calls++; s.calls <= s.busy {
		return core.PlaybackReportingPage{}, &core.MediaServerError{Kind: core.MediaServerSaturated, Operation: "playback_reporting"}
	}
	return s.reportingStub.PlaybackReporting(ctx, id, cursor, limit)
}

type busyItems struct {
	importerItems
	busy int
}

func (s *busyItems) ResolveLibrary(ctx context.Context, id, itemID string) (core.Library, bool, error) {
	if s.busy--; s.busy >= 0 {
		return core.Library{}, false, &core.MediaServerError{Kind: core.MediaServerSaturated, Operation: "resolve_library"}
	}
	return s.importerItems.ResolveLibrary(ctx, id, itemID)
}

func TestWorkerCompletesAnImportThatFindsBloomBusy(t *testing.T) {
	store := workerStore{job: pendingWorkerJob(t)}
	record := core.ImportedWatch{
		RecordID: "1", MediaUserID: "user", ItemID: "item", PlayMethod: core.PlayMethodUnknown,
		StartedAt: time.Date(2026, 9, 25, 11, 0, 0, 0, time.UTC),
	}
	reporting := &busyReporting{busy: 2}
	reporting.records = []core.ImportedWatch{record}
	worker := newTestWorker(t, &store, reporting)
	worker.config.LeaseDuration = defaultLeaseDuration
	worker.deps.Exclusions = importerExclusions{value: core.MediaServerExclusions{
		MediaServerID: store.job.MediaServerID, LibraryIDs: []string{"excluded"},
	}}
	items := &busyItems{busy: 2}
	items.items = map[string]core.Library{"item": {ID: "kept", Name: "Kept"}}
	worker.deps.Items = items
	pauses := 0
	worker.deps.Wait = func(context.Context, time.Duration) error { pauses++; return nil }
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	// Each pause renews the lease, and the commit does it once more.
	if store.finished != core.ImportCompleted || store.result.Imported != 1 || pauses != 4 || store.renewed != 5 {
		t.Fatalf("state %q, counters %+v, %d pauses, %d renewals", store.finished, store.result, pauses, store.renewed)
	}
}

func TestWorkerStopsAnImportThatWasCancelledWhileBloomIsBusy(t *testing.T) {
	store := workerStore{job: pendingWorkerJob(t)}
	worker := newTestWorker(t, &store, &busyReporting{busy: 1000})
	worker.deps.Wait = func(context.Context, time.Duration) error {
		store.job.LeaseToken = "" // As CancelImport does.
		return nil
	}
	if err := worker.runOnce(t.Context()); err != nil || store.finished != "" {
		t.Fatalf("runOnce = %v, state %q, want the import left alone", err, store.finished)
	}
}

// slowImport makes each step of an import take its longest time, and reports each
// step that ends after the lease. Another Bloom could own the import by then.
type slowImport struct {
	*workerStore
	t     *testing.T
	clock *testutil.FakeClock
	pages int
}

func (s *slowImport) step(name string, takes time.Duration) {
	s.t.Helper()
	s.clock.Advance(takes)
	if now, lease := s.clock.Now(), *s.job.LeaseExpiresAt; !now.Before(lease) {
		s.t.Errorf("%s ends %s after the lease", name, now.Sub(lease))
	}
}

func (s *slowImport) ClaimImport(ctx context.Context, lease core.ImportLease, now time.Time) (core.ImportJob, error) {
	job, err := s.workerStore.ClaimImport(ctx, lease, now)
	s.step("claim", defaultStoreTimeout)
	return job, err
}

func (s *slowImport) RenewImportLease(ctx context.Context, id string, lease core.ImportLease, now time.Time) error {
	s.step("renewal", defaultStoreTimeout)
	return s.workerStore.RenewImportLease(ctx, id, lease, now)
}

func (s *slowImport) CommitImportBatch(ctx context.Context, batch core.ImportBatch) (core.ImportBatchResult, error) {
	s.step("commit", defaultStoreTimeout)
	return s.workerStore.CommitImportBatch(ctx, batch)
}

func (s *slowImport) NextCatalogUser(_ context.Context, _, after string) (core.CatalogUser, error) {
	s.step("users", core.MaxBackgroundMediaCall)
	if after != "" {
		return core.CatalogUser{}, core.ErrNotFound
	}
	return core.CatalogUser{MediaUserID: "user", Username: "Alice"}, nil
}

func (s *slowImport) ListCatalogImportItems(context.Context, string, string, int) ([]core.CatalogImportItem, error) {
	s.step("catalog page", defaultStoreTimeout)
	if s.pages++; s.pages > 8 {
		return nil, nil
	}
	return []core.CatalogImportItem{{ItemID: "item", ItemName: "Film", ItemType: "Movie"}}, nil
}

func (s *slowImport) CatalogUserData(context.Context, string, string, []string) ([]core.LibraryUserData, error) {
	s.step("play state", core.MaxBackgroundMediaCall)
	played := s.clock.Now()
	return []core.LibraryUserData{{ItemID: "item", PlayCount: 1, LastPlayedAt: &played}}, nil
}

func (s *slowImport) PlaybackReporting(context.Context, string, int64, int) (core.PlaybackReportingPage, error) {
	s.step("history", core.MaxBackgroundMediaCall)
	if s.pages++; s.pages > 2 {
		return core.PlaybackReportingPage{}, nil
	}
	records := make([]core.ImportedWatch, core.ImportBatchSize)
	for index := range records {
		records[index] = core.ImportedWatch{RecordID: "1", MediaUserID: "user", ItemID: strconv.Itoa(index % 20)}
	}
	return core.PlaybackReportingPage{Records: records, Cursor: int64(s.pages)}, nil
}

func (s *slowImport) GetExclusions(context.Context, string) (core.MediaServerExclusions, error) {
	s.step("exclusions", defaultStoreTimeout)
	return core.MediaServerExclusions{MediaServerID: s.job.MediaServerID, LibraryIDs: []string{"excluded"}}, nil
}

func (s *slowImport) ResolveImportLibrary(context.Context, string, string) (string, bool, error) {
	s.step("catalog library", defaultStoreTimeout)
	return "", false, nil
}

func (s *slowImport) ResolveLibrary(context.Context, string, string) (core.Library, bool, error) {
	s.step("library", core.MaxBackgroundMediaCall)
	return core.Library{ID: "kept", Name: "Kept"}, true, nil
}

func TestImportLeaseCoversTheSlowestSteps(t *testing.T) {
	for source, cursor := range map[core.ImportSource]string{
		core.ImportSourceJellyfinUserData: "{}", core.ImportSourcePlaybackReporting: "0",
	} {
		t.Run(string(source), func(t *testing.T) {
			slow := &slowImport{
				workerStore: &workerStore{job: pendingWorkerJob(t)}, t: t,
				clock: testutil.NewFakeClock(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)),
			}
			slow.job.Source, slow.job.Cursor = source, cursor
			worker := newTestWorker(t, slow, slow)
			worker.config.LeaseDuration = defaultLeaseDuration
			worker.deps.Clock, worker.sources.userData = slow.clock, slow
			worker.deps.Exclusions, worker.deps.Libraries, worker.deps.Items = slow, slow, slow
			if err := worker.runOnce(t.Context()); err != nil || slow.finished != core.ImportCompleted {
				t.Fatalf("runOnce = %v, state %q", err, slow.finished)
			}
		})
	}
}
