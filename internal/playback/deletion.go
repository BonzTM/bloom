package playback

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// deletionMargin covers a poll that is under way when the resume window ends.
const deletionMargin = time.Minute

// Deleter removes wrong history rows and drops the reports computed from them.
type Deleter struct {
	store      core.WatchDeletionStore
	clock      core.Clock
	quiet      time.Duration
	invalidate []func(serverID string)
}

// NewDeleter validates its dependencies. The resume window is how long the
// collector may reopen a finished watch.
func NewDeleter(
	store core.WatchDeletionStore, clock core.Clock, resumeWindow time.Duration, invalidate ...func(string),
) (*Deleter, error) {
	if store == nil || clock == nil || resumeWindow <= 0 {
		return nil, fmt.Errorf("history deleter: %w", core.ErrInvalidArgument)
	}
	return &Deleter{store: store, clock: clock, quiet: resumeWindow + deletionMargin, invalidate: invalidate}, nil
}

// Delete removes the watches that are finished and reports the others.
func (d *Deleter) Delete(ctx context.Context, watchIDs []string) (core.WatchDeletionResult, error) {
	now := core.NormalizeTime(d.clock.Now())
	result, err := d.store.DeleteWatches(ctx, core.WatchDeletion{
		WatchIDs: watchIDs, ActiveAfter: now.Add(-d.quiet), Now: now,
	})
	if err != nil {
		return core.WatchDeletionResult{}, fmt.Errorf("delete history: %w", err)
	}
	d.dropReports(result.Deleted)
	return result, nil
}

func (d *Deleter) dropReports(deleted []core.DeletedWatch) {
	servers := make(map[string]bool)
	for _, watch := range deleted {
		if servers[watch.MediaServerID] {
			continue
		}
		servers[watch.MediaServerID] = true
		for _, invalidate := range d.invalidate {
			invalidate(watch.MediaServerID)
		}
	}
}
