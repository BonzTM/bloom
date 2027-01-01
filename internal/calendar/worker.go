package calendar

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// passInterval is how soon a new request shows its dates.
	passInterval = time.Minute
	storeLimit   = 10 * time.Second
	// titleLimit bounds all calls for one title, and probeLimit the one that checks
	// the provider after a failure.
	titleLimit = 20 * time.Second
	probeLimit = 10 * time.Second
	// leaseTime outlives the plan, one title with the check of the provider, and its
	// storage. Each stored title renews it. A process that ends without a release
	// holds up the next one for this long.
	leaseTime = time.Minute
	// callGap is the time between two calls. The provider's client keeps it within one
	// process. After a change of the process, the worker has to.
	callGap = 250 * time.Millisecond
	// awayPause is the wait when the provider does not answer.
	awayPause = 15 * time.Minute
	// keptDays is how long a past date stays in the calendar.
	keptDays = core.MaxCalendarDays
)

// Source reads the dates, and tells whether it has a credential.
type Source interface {
	core.MetadataDatesProvider
	KeyReader
}

// WorkerDependencies are the boundaries of the worker.
type WorkerDependencies struct {
	Queue  core.CalendarQueue
	Leases core.CalendarLeaser
	Writer core.CalendarWriter
	Source Source
	Clock  core.Clock
	Logger *slog.Logger
}

// Worker reads each wanted title once a day. A lease lets one process read at a
// time, and each title is stored by itself, so a restart loses at most one.
type Worker struct{ deps WorkerDependencies }

// NewWorker validates dependencies and returns a stopped worker.
func NewWorker(deps WorkerDependencies) (*Worker, error) {
	if deps.Queue == nil || deps.Leases == nil || deps.Writer == nil || deps.Source == nil || deps.Clock == nil || deps.Logger == nil {
		return nil, errors.New("calendar worker: all dependencies are required")
	}
	return &Worker{deps: deps}, nil
}

// Run looks for titles to read every minute until its context ends.
func (w *Worker) Run(ctx context.Context) error {
	ticker := time.NewTicker(passInterval)
	defer ticker.Stop()
	for {
		if err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
			w.deps.Logger.WarnContext(ctx, "calendar pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// RunOnce makes one pass, if no other process is in one.
func (w *Worker) RunOnce(ctx context.Context) error {
	lease, claimed, err := w.claim(ctx)
	if err != nil || !claimed {
		return err
	}
	state, err := w.pass(ctx, lease)
	if errors.Is(err, core.ErrCalendarLeaseLost) {
		return err
	}
	return errors.Join(err, w.release(ctx, lease, state))
}

// pass removes what nobody wants and reads what is due. It returns how it ended. The
// removal needs no provider, so it does not wait for one.
func (w *Worker) pass(ctx context.Context, lease core.CalendarLease) (core.CalendarReaderState, error) {
	state, err := w.deps.Queue.CalendarReaderState(ctx)
	if err != nil {
		return state, err
	}
	todo, err := w.plan(ctx)
	if err != nil {
		return state, err
	}
	state.LeftOut = todo.leftOut
	if err = w.drop(ctx, lease, todo.gone); err != nil || waiting(state.RetryAt, w.now()) {
		return state, err
	}
	state.Failure, state.RetryAt = "", nil
	configured, err := w.deps.Source.HasKey(ctx, core.MetadataProviderTMDB)
	if err != nil || !configured || len(todo.due) == 0 {
		return state, err
	}
	if state.Failure, err = w.read(ctx, lease, todo.due); state.Failure != "" {
		state.RetryAt = new(w.now().Add(awayPause))
	}
	return state, err
}

func (w *Worker) claim(ctx context.Context) (core.CalendarLease, bool, error) {
	token, err := core.NewID()
	if err != nil {
		return core.CalendarLease{}, false, fmt.Errorf("create calendar lease: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	now := w.now()
	lease := core.CalendarLease{Token: token, ExpiresAt: now.Add(leaseTime)}
	claimed, err := w.deps.Leases.ClaimCalendar(ctx, lease, now)
	return lease, claimed, err
}

// release also tries it after a stop. Bloom can have closed the database by then, and
// the lease ends by itself.
func (w *Worker) release(ctx context.Context, lease core.CalendarLease, state core.CalendarReaderState) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeLimit)
	defer cancel()
	return w.deps.Leases.ReleaseCalendar(ctx, lease.Token, state)
}

func (w *Worker) now() time.Time { return core.NormalizeTime(w.deps.Clock.Now()) }

func (w *Worker) drop(ctx context.Context, lease core.CalendarLease, gone []core.MetadataTitleKey) error {
	if len(gone) == 0 {
		return nil
	}
	return w.store(ctx, lease, func(ctx context.Context, lease core.CalendarLease) error {
		return w.deps.Writer.DropCalendarTitles(ctx, lease, gone)
	})
}

// read asks for the titles until all are done or the provider is away.
func (w *Worker) read(
	ctx context.Context, lease core.CalendarLease, due []core.MetadataTitleKey,
) (failure core.CalendarFailure, err error) {
	read, skipped := 0, 0
	defer func() {
		w.deps.Logger.InfoContext(ctx, "calendar read",
			"due", len(due), "read", read, "skipped", skipped, "failure", failure)
	}()
	if err = w.waitForTurn(ctx); err != nil {
		return "", err
	}
	for _, key := range due {
		ok, failure, err := w.readTitle(ctx, lease, key)
		if err != nil || failure != "" {
			return failure, err
		}
		if ok {
			read++
		} else {
			skipped++
		}
	}
	return "", nil
}

// waitForTurn keeps the distance to the last call of the process that had the lease
// before. Together they would otherwise make five calls in a second.
func (w *Worker) waitForTurn(ctx context.Context) error {
	timer := time.NewTimer(callGap)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// readTitle reads and stores one title. It reports false for a title that is
// skipped, and a failure when no title can be read.
func (w *Worker) readTitle(
	ctx context.Context, lease core.CalendarLease, key core.MetadataTitleKey,
) (bool, core.CalendarFailure, error) {
	dates, err := w.ask(ctx, key)
	if ctx.Err() != nil {
		return false, "", ctx.Err()
	}
	if err == nil {
		dates.Dates = w.keep(dates.Dates)
		return true, "", w.store(ctx, lease, func(ctx context.Context, lease core.CalendarLease) error {
			return w.deps.Writer.SaveCalendarTitle(ctx, lease, dates, w.now())
		})
	}
	if failure := w.diagnose(ctx, err); failure != "" {
		return false, failure, nil
	}
	if ctx.Err() != nil {
		return false, "", ctx.Err()
	}
	w.deps.Logger.WarnContext(ctx, "calendar skips a title",
		"kind", key.Kind, "provider_id", key.ProviderID, "error", err)
	return false, "", w.store(ctx, lease, func(ctx context.Context, lease core.CalendarLease) error {
		return w.deps.Writer.FailCalendarTitles(ctx, lease, []core.MetadataTitleKey{key}, w.now())
	})
}

func (w *Worker) ask(ctx context.Context, key core.MetadataTitleKey) (core.MetadataDates, error) {
	ctx, cancel := context.WithTimeout(ctx, titleLimit)
	defer cancel()
	var dates core.MetadataDates
	var err error
	if key.Kind == core.MediaKindMovie {
		dates, err = w.deps.Source.MovieDates(ctx, key.ProviderID)
	} else {
		var series core.MetadataSeriesDates
		series, err = w.deps.Source.SeriesDates(ctx, key.ProviderID)
		dates = series.MetadataDates
	}
	if got := core.MetadataKey(dates.MetadataTitle); err == nil && got != key {
		err = fmt.Errorf("the provider answered with %s %s: %w", got.Kind, got.ProviderID, core.ErrMetadataMalformed)
	}
	return dates, err
}

// diagnose tells a broken title from a provider that is away. A number that the
// provider does not know is an answer. For the rest it asks the provider itself, so
// that broken titles in a row do not stop the ones after them.
func (w *Worker) diagnose(ctx context.Context, err error) core.CalendarFailure {
	if errors.Is(err, core.ErrNotFound) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	switch err := w.deps.Source.Probe(ctx); {
	case err == nil:
		return ""
	case errors.Is(err, core.ErrMetadataNotConfigured):
		return core.CalendarNotConfigured
	case errors.Is(err, core.ErrMetadataUnauthorized):
		return core.CalendarUnauthorized
	default:
		return core.CalendarUnavailable
	}
}

// store bounds one write and lets it renew the lease.
func (w *Worker) store(
	ctx context.Context, lease core.CalendarLease, write func(context.Context, core.CalendarLease) error,
) error {
	ctx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	lease.ExpiresAt = w.now().Add(leaseTime)
	return write(ctx, lease)
}

// keep leaves out days that nobody looks at any more. It bounds a title by its
// soonest dates.
func (w *Worker) keep(dates []core.MetadataDate) []core.MetadataDate {
	first := core.NewCalendarDay(w.now().AddDate(0, 0, -keptDays))
	kept := make([]core.MetadataDate, 0, len(dates))
	for _, date := range dates {
		if date.Day >= first {
			kept = append(kept, date)
		}
	}
	slices.SortStableFunc(kept, func(a, b core.MetadataDate) int { return cmp.Compare(a.Day, b.Day) })
	return kept[:min(len(kept), core.MaxCalendarTitleDates)]
}
