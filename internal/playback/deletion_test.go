package playback_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/playback"
	"github.com/BonzTM/bloom/internal/testutil"
)

type fakeDeletionStore struct {
	request core.WatchDeletion
	result  core.WatchDeletionResult
	err     error
}

func (f *fakeDeletionStore) DeleteWatches(_ context.Context, deletion core.WatchDeletion) (core.WatchDeletionResult, error) {
	f.request = deletion
	return f.result, f.err
}

func TestDeleterProtectsResumableWatchesAndDropsReportsOnce(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	store := &fakeDeletionStore{result: core.WatchDeletionResult{Deleted: []core.DeletedWatch{
		{ID: "1", MediaServerID: "a"}, {ID: "2", MediaServerID: "a"}, {ID: "3", MediaServerID: "b"},
	}}}
	var dropped []string
	drop := func(serverID string) { dropped = append(dropped, serverID) }
	deleter, err := playback.NewDeleter(store, testutil.NewFakeClock(now), 5*time.Minute, drop)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = deleter.Delete(t.Context(), []string{"1", "2", "3"}); err != nil {
		t.Fatal(err)
	}
	if !store.request.ActiveAfter.Equal(now.Add(-6*time.Minute)) || !slices.Equal(dropped, []string{"a", "b"}) {
		t.Fatalf("active after %s, dropped %v", store.request.ActiveAfter, dropped)
	}
	store.err, dropped = core.ErrPlaybackStore, nil
	if _, err = deleter.Delete(t.Context(), []string{"1"}); !errors.Is(err, core.ErrPlaybackStore) || dropped != nil {
		t.Fatalf("failed delete = %v, dropped %v", err, dropped)
	}
}

func TestNewDeleterNeedsAResumeWindow(t *testing.T) {
	t.Parallel()
	if _, err := playback.NewDeleter(&fakeDeletionStore{}, testutil.NewFakeClock(time.Now()), 0); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("NewDeleter = %v, want ErrInvalidArgument", err)
	}
}
