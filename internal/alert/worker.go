// Package alert turns causes that last into alerts, and tells the channels that want
// them once when one opens and once when it ends. It belongs to the platform: the
// areas report their causes through core.AlertSource.
package alert

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	lookInterval = 15 * time.Second
	// longestStep bounds the time that one look can count. A longer one means that
	// Bloom slept or that the clock moved, and nobody knows what happened meanwhile.
	longestStep = time.Minute
	// takeOverAfter is how long the watch must stand still before another process
	// takes it.
	takeOverAfter = time.Minute
	// beatInterval is how often the watch moves when nothing else is written. One look and
	// its time limit fit between it and takeOverAfter.
	beatInterval = 45 * time.Second
	workLimit    = 10 * time.Second
)

// Worker looks at every cause while Bloom runs.
type Worker struct {
	store   core.AlertStore
	clock   core.Clock
	logger  *slog.Logger
	sources []core.AlertSource
	id      string

	// lookedAt is the time of the look before this one, of any result.
	lookedAt time.Time
	// counting says that the last look of this process counted.
	counting bool
	// sinceBeat is the time since the watch moved.
	sinceBeat time.Duration
	// unwritten is the time of each cause that the next write adds to what is stored. A look
	// that did not see the cause, or could not store what it saw, adds nothing.
	unwritten map[identity]time.Duration
	// reported is what the sources said at the last look.
	reported report
	// seen is the watch of another process, and still for how long it did not move.
	seen  core.AlertWatch
	still time.Duration
}

// NewWorker validates dependencies and returns a stopped worker.
func NewWorker(store core.AlertStore, clock core.Clock, logger *slog.Logger) (*Worker, error) {
	if store == nil || clock == nil || logger == nil {
		return nil, errors.New("alert worker: all dependencies are required")
	}
	id, err := core.NewID()
	if err != nil {
		return nil, err
	}
	return &Worker{store: store, clock: clock, logger: logger, id: id}, nil
}

// Watch sets the sources of causes. Call it before Run.
func (w *Worker) Watch(sources []core.AlertSource) { w.sources = sources }

// Run looks at once and then in each interval until ctx ends. No failure stops it.
func (w *Worker) Run(ctx context.Context) error {
	ticker := time.NewTicker(lookInterval)
	defer ticker.Stop()
	defer w.release(ctx)
	for {
		if err := w.look(ctx); err != nil && ctx.Err() == nil {
			w.logger.WarnContext(ctx, "look at alerts failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// look does everything of one interval. Only the process with the watch counts.
func (w *Worker) look(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, workLimit)
	defer cancel()
	now := w.clock.Now()
	step := stepSince(w.lookedAt, now)
	w.lookedAt = now
	if !w.counting {
		taken, err := w.takeWatch(ctx, step)
		if err != nil || !taken {
			return err
		}
		// What happened before this look is not known.
		step, w.unwritten = 0, nil
	}
	w.sinceBeat += step
	beat := !w.counting || w.sinceBeat >= beatInterval
	known := w.collect(ctx)
	if ctx.Err() != nil {
		return ctx.Err() // A stop in between. The report before this one still holds.
	}
	w.reported = known
	return w.update(ctx, now, step, beat)
}

// update stores what the last report means for the alerts. step is the time of this look.
func (w *Worker) update(ctx context.Context, now time.Time, step time.Duration, beat bool) error {
	counted := w.reported.add(w.unwritten, step)
	var changes []core.AlertChange
	err := w.store.UpdateAlerts(ctx, w.id, now, beat, func(stored []core.Alert) ([]core.AlertChange, error) {
		var decideErr error
		changes, decideErr = decide(stored, w.reported, counted, core.NormalizeTime(now), beat)
		return changes, decideErr
	})
	if errors.Is(err, core.ErrAlertWatchLost) {
		w.counting, w.seen, w.still = false, core.AlertWatch{}, 0
		return nil
	}
	if err != nil {
		return err
	}
	w.counting = true
	w.unwritten = counted
	if beat || len(changes) > 0 {
		w.sinceBeat, w.unwritten = 0, w.reported.unseen(counted)
	}
	w.logChanges(ctx, changes)
	return nil
}

// stepSince is the time between two looks. A clock that went back gives none, and one
// that went ahead gives little.
func stepSince(before, now time.Time) time.Duration {
	if before.IsZero() {
		return 0
	}
	return min(max(now.Sub(before), 0), longestStep)
}

// takeWatch takes a watch that nobody has, or that did not move for takeOverAfter.
func (w *Worker) takeWatch(ctx context.Context, step time.Duration) (bool, error) {
	watch, err := w.store.AlertWatch(ctx)
	if err != nil {
		return false, err
	}
	if watch != w.seen {
		w.seen, w.still = watch, 0
	} else {
		w.still += step
	}
	if watch.Holder == w.id {
		return true, nil
	}
	if watch.Holder != "" && w.still < takeOverAfter {
		return false, nil
	}
	return w.store.PassAlertWatch(ctx, watch, w.id)
}

// release stores the counted time, and lets another process go on at once after an ordered
// stop.
func (w *Worker) release(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workLimit/2)
	defer cancel()
	if w.counting {
		if err := w.update(ctx, w.lookedAt, 0, true); err != nil {
			w.logger.WarnContext(ctx, "store the time of alerts failed", "error", err)
		}
	}
	watch, err := w.store.AlertWatch(ctx)
	if err == nil && watch.Holder == w.id {
		_, err = w.store.PassAlertWatch(ctx, watch, "")
	}
	if err != nil {
		w.logger.WarnContext(ctx, "give up the watch over alerts failed", "error", err)
	}
}

// report is what the sources know now. A kind is in known only when its source answered.
type report struct {
	known  map[core.AlertKind]bool
	causes []core.AlertCause
}

// identity tells every cause apart.
type identity struct {
	kind    core.AlertKind
	subject string
}

// add gives the time of one look to each cause that the look saw, there or away.
func (r report) add(counted map[identity]time.Duration, step time.Duration) map[identity]time.Duration {
	sum := maps.Clone(counted)
	if sum == nil {
		sum = make(map[identity]time.Duration, len(r.causes))
	}
	for _, cause := range r.causes {
		if cause.Presence != core.AlertUnknown {
			sum[identity{cause.Kind, cause.Subject}] += step
		}
	}
	return sum
}

// unseen is the time that a write with this report left out, because nobody knew the cause.
func (r report) unseen(counted map[identity]time.Duration) map[identity]time.Duration {
	unknown := make(map[identity]bool)
	for _, cause := range r.causes {
		unknown[identity{cause.Kind, cause.Subject}] = cause.Presence == core.AlertUnknown
	}
	rest := maps.Clone(counted)
	maps.DeleteFunc(rest, func(key identity, _ time.Duration) bool { return r.known[key.kind] && !unknown[key] })
	return rest
}

func (w *Worker) collect(ctx context.Context) report {
	result := report{known: make(map[core.AlertKind]bool)}
	for _, source := range w.sources {
		causes, err := source.AlertCauses(ctx)
		if err != nil {
			w.logger.WarnContext(ctx, "read the causes of alerts failed", "kinds", source.AlertKinds(), "error", err)
			continue
		}
		for _, kind := range source.AlertKinds() {
			result.known[kind] = true
		}
		result.causes = append(result.causes, causes...)
	}
	return result
}

func (w *Worker) logChanges(ctx context.Context, changes []core.AlertChange) {
	messages := map[core.AlertStep]string{
		core.AlertOpen: "alert opened", core.AlertEnd: "alert ended", core.AlertDrop: "alert dropped, its cause does not exist any more",
	}
	for _, change := range changes {
		if message, told := messages[change.Step]; told && change.Alert.OpenedAt != nil {
			w.logger.InfoContext(ctx, message, "alert_id", change.Alert.ID, "kind", change.Alert.Kind,
				"name", change.Alert.Name, "since", change.Alert.Since)
		}
	}
}
