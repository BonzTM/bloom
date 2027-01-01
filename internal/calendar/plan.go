package calendar

import (
	"context"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// readAgain is one hour less than a day. A date that moves right after a read is
	// then right within 24 hours, also when a pass over all titles takes a while.
	readAgain = 23 * time.Hour
	// endedAgain is when the library asks again for a series that has ended.
	endedAgain = 30 * 24 * time.Hour
	// clockSkew is how far the clock of another process can be ahead. A stored time
	// beyond it comes from a wrong clock and does not count.
	clockSkew = time.Minute
)

// work is what one pass has to do.
type work struct {
	// due are the titles to read, in order.
	due []core.MetadataTitleKey
	// gone are the titles that nobody wants any more.
	gone    []core.MetadataTitleKey
	leftOut int
}

// plan compares what people want with what is stored.
func (w *Worker) plan(ctx context.Context) (work, error) {
	ctx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	now := w.deps.Clock.Now()
	titles, total, err := w.deps.Queue.WantedCalendarTitles(ctx, now.Add(-endedAgain), core.MaxCalendarTitles)
	if err != nil {
		return work{}, err
	}
	known, err := w.deps.Queue.CalendarTitleStates(ctx)
	if err != nil {
		return work{}, err
	}
	return work{
		due: dueTitles(titles, known, now), gone: goneTitles(titles, known, now), leftOut: total - len(titles),
	}, nil
}

// waiting ignores a time that is later than any pause: a wrong clock stored it.
func waiting(retryAt *time.Time, now time.Time) bool {
	return retryAt != nil && now.Before(*retryAt) && !retryAt.After(now.Add(awayPause+clockSkew))
}

func dueTitles(titles []core.MetadataTitleKey, known []core.CalendarTitleState, now time.Time) []core.MetadataTitleKey {
	recent := make(map[core.MetadataTitleKey]bool, len(known))
	for _, state := range known {
		recent[state.Key] = within(state.AttemptedAt, readAgain, now)
	}
	var due []core.MetadataTitleKey
	for _, title := range titles {
		if !recent[title] {
			due = append(due, title)
		}
	}
	return due
}

// goneTitles keeps a series that has ended for as long as the library does not ask
// again. Without its record, the library would ask each time.
func goneTitles(titles []core.MetadataTitleKey, known []core.CalendarTitleState, now time.Time) []core.MetadataTitleKey {
	wanted := make(map[core.MetadataTitleKey]bool, len(titles))
	for _, title := range titles {
		wanted[title] = true
	}
	var gone []core.MetadataTitleKey
	for _, state := range known {
		if !wanted[state.Key] && (!state.Ended || !within(state.AttemptedAt, endedAgain, now)) {
			gone = append(gone, state.Key)
		}
	}
	return gone
}

func within(at time.Time, span time.Duration, now time.Time) bool {
	return at.After(now.Add(-span)) && !at.After(now.Add(clockSkew))
}
