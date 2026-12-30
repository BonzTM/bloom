package core

import (
	"context"
	"time"
)

// MaxWatchDeletions bounds one deletion of history rows.
const MaxWatchDeletions = 100

// WatchDeletion removes finished watches and remembers them so that no import
// brings them back.
type WatchDeletion struct {
	WatchIDs []string
	// ActiveAfter protects collected watches that ended at or after it: the
	// collector may still reopen them.
	ActiveAfter time.Time
	Now         time.Time
}

// Valid reports whether the deletion names 1 through MaxWatchDeletions distinct watches.
func (d WatchDeletion) Valid() bool {
	if len(d.WatchIDs) < 1 || len(d.WatchIDs) > MaxWatchDeletions || d.Now.IsZero() || d.ActiveAfter.IsZero() {
		return false
	}
	seen := make(map[string]bool, len(d.WatchIDs))
	for _, id := range d.WatchIDs {
		if !ValidID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// DeletedWatch identifies one removed history row.
type DeletedWatch struct {
	ID            string
	MediaServerID string
}

// WatchDeletionResult says what happened to every requested watch.
type WatchDeletionResult struct {
	Deleted []DeletedWatch
	Active  []string
	Missing []string
}

// WatchDeletionStore removes watches, writes their tombstones, and rebuilds the
// affected catalog rollups in one transaction.
type WatchDeletionStore interface {
	DeleteWatches(ctx context.Context, deletion WatchDeletion) (WatchDeletionResult, error)
}
