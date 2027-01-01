package core

import (
	"fmt"
	"time"
)

// LibraryGrowthQuery selects one library and the days to report.
type LibraryGrowthQuery struct {
	// Window names the media server, the days, and the zone they are in.
	Window    StatsWindow
	LibraryID string
}

// Validate reports whether the query names one library and a bounded window.
func (q LibraryGrowthQuery) Validate() error {
	if !q.Window.valid() || q.Window.MediaServerID == "" || !ValidLibraryID(q.LibraryID) {
		return fmt.Errorf("library growth query: %w", ErrInvalidArgument)
	}
	return nil
}

// LibraryGrowth says how the number of titles in one library changed. A title is
// a movie or a series. A change counts when a completed catalog walk finds it, so a
// count that was shown stays. What the first completed walk finds is the starting
// stock of the library: it is in the totals and is no addition.
type LibraryGrowth struct {
	Window StatsWindow
	// RecordedFrom is when the first walk of this library completed since Bloom keeps
	// the record. Before that, only first sightings of titles are known. It is nil
	// until such a walk completed.
	RecordedFrom *time.Time
	Buckets      []LibraryGrowthBucket
}

// LibraryGrowthBucket is one day, week, or month. Total and Removed are nil for a
// bucket that ended before the record. In the bucket in which the record began,
// Removed counts from then on.
type LibraryGrowthBucket struct {
	Date    string
	Total   *int64
	Added   int64
	Removed *int64
}

// LibraryTitleSlot counts the titles that came to and left a library in one slot.
// Added leaves out the starting stock that is in Arrived. Removed leaves out the
// titles in Departed that left before the record.
type LibraryTitleSlot struct {
	At                                time.Time
	Arrived, Added, Departed, Removed int64
}

// NewLibraryGrowth counts the slots, which are in time order, into the buckets of
// the window. Opening is how many titles the library had when the window opened.
func NewLibraryGrowth(
	window StatsWindow, recordedFrom *time.Time, opening int64, slots []LibraryTitleSlot,
) LibraryGrowth {
	growth, total := LibraryGrowth{Window: window, RecordedFrom: recordedFrom, Buckets: []LibraryGrowthBucket{}}, opening
	for _, date := range window.BucketDates() {
		next := window.NextBucketDate(date)
		bucket := LibraryGrowthBucket{Date: date.Format(time.DateOnly)}
		removed := int64(0)
		for len(slots) > 0 && window.BucketDate(slots[0].At).Before(next) {
			bucket.Added += slots[0].Added
			removed += slots[0].Removed
			total += slots[0].Arrived - slots[0].Departed
			slots = slots[1:]
		}
		if recordedFrom != nil && recordedFrom.Before(window.endOfBucket(next)) {
			closing := total
			bucket.Total, bucket.Removed = &closing, &removed
		}
		growth.Buckets = append(growth.Buckets, bucket)
	}
	return growth
}
