package alert

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

var at = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func steps(changes []core.AlertChange) map[string]core.AlertStep {
	result := make(map[string]core.AlertStep, len(changes))
	for _, change := range changes {
		result[change.Alert.Subject] = change.Step
	}
	return result
}

// The time itself is proven in internal/runtime, with the real database.
func TestDecideLeavesAloneWhatNobodyReported(t *testing.T) {
	t.Parallel()
	open := func(kind core.AlertKind, subject string) core.Alert {
		return core.Alert{ID: subject, Kind: kind, Subject: subject, OpenedAt: &at}
	}
	stored := []core.Alert{
		open("known", "gone"), open("known", "hidden"), open("unread", "unread"), open("later", "later"),
	}
	changes, err := decide(stored, report{
		known: map[core.AlertKind]bool{"known": true},
		causes: []core.AlertCause{
			{Kind: "known", Subject: "hidden"}, // Its owner could not find out.
			{Kind: "known", Subject: "at once", Presence: core.AlertPresent},
			{Kind: "known", Subject: "later on", Presence: core.AlertPresent, After: time.Hour},
			{Kind: "known", Subject: "fine", Presence: core.AlertAbsent},
			{Kind: "known", Subject: "hidden by a wider one", Presence: core.AlertPresent, Held: true},
		},
	}, nil, at, false)
	got := steps(changes)
	if err != nil || len(got) != 4 || got["hidden by a wider one"] != core.AlertKeep || got["gone"] != core.AlertDrop || got["at once"] != core.AlertOpen || got["later on"] != core.AlertKeep {
		t.Errorf("steps = %v, %v", got, err)
	}
}

// fakeStore keeps one process's alerts in memory.
type fakeStore struct {
	watch  core.AlertWatch
	alerts map[string]core.Alert
	fails  error
}

func (s *fakeStore) AlertWatch(context.Context) (core.AlertWatch, error) { return s.watch, s.fails }

func (s *fakeStore) PassAlertWatch(_ context.Context, _ core.AlertWatch, holder string) (bool, error) {
	s.watch.Holder = holder
	return s.fails == nil, s.fails
}

func (s *fakeStore) UpdateAlerts(_ context.Context, _ string, _ time.Time, _ bool, decide func([]core.Alert) ([]core.AlertChange, error)) error {
	stored := make([]core.Alert, 0, len(s.alerts))
	for _, alert := range s.alerts {
		stored = append(stored, alert)
	}
	changes, err := decide(stored)
	if err = errors.Join(err, s.fails); err != nil {
		return err
	}
	for _, change := range changes {
		s.alerts[change.Alert.Subject] = change.Alert
	}
	return nil
}

// fakeSource has one cause, which lasts.
type fakeSource struct {
	kind     core.AlertKind
	presence core.AlertPresence
	fails    error
}

func (s *fakeSource) AlertKinds() []core.AlertKind { return []core.AlertKind{s.kind} }

func (s *fakeSource) AlertCauses(context.Context) ([]core.AlertCause, error) {
	return []core.AlertCause{{Kind: s.kind, Subject: string(s.kind), Presence: s.presence, After: time.Hour}}, s.fails
}

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

// Each look is 15 seconds after the one before, and a write comes at least each 45 seconds.
func TestOnlyTheTimeOfAReadAndStoredLookCounts(t *testing.T) {
	t.Parallel()
	away := errors.New("the database is away")
	for name, trouble := range map[string]struct {
		begin, end func(*fakeStore, *fakeSource)
		other      time.Duration // counted for the source without trouble, over 12 looks
	}{
		"its source cannot be read": {
			func(_ *fakeStore, s *fakeSource) { s.fails = away }, func(_ *fakeStore, s *fakeSource) { s.fails = nil }, 3 * time.Minute,
		},
		"its source does not know": {
			func(_ *fakeStore, s *fakeSource) { s.presence = core.AlertUnknown },
			func(_ *fakeStore, s *fakeSource) { s.presence = core.AlertPresent }, 3 * time.Minute,
		},
		"nothing can be stored": {
			func(s *fakeStore, _ *fakeSource) { s.fails = away }, func(s *fakeStore, _ *fakeSource) { s.fails = nil }, 105 * time.Second,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := &fakeStore{alerts: make(map[string]core.Alert)}
			clock := &fakeClock{now: at}
			worker, err := NewWorker(store, clock, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			troubled, other := &fakeSource{kind: "troubled", presence: core.AlertPresent}, &fakeSource{kind: "other", presence: core.AlertPresent}
			worker.Watch([]core.AlertSource{troubled, other})
			looks := func(count int, wantError bool) {
				for range count {
					if err := worker.look(t.Context()); (err != nil) != wantError {
						t.Fatalf("look: %v", err)
					}
					clock.now = clock.now.Add(lookInterval)
				}
			}
			looks(3, false) // 30 seconds, which wait for the next write
			trouble.begin(store, troubled)
			looks(5, store.fails != nil)
			trouble.end(store, troubled)
			looks(5, false) // 75 seconds
			worker.release(t.Context())
			for kind, want := range map[string]time.Duration{"troubled": 105 * time.Second, "other": trouble.other} {
				if got := store.alerts[kind].Counted; got != want {
					t.Errorf("%s counted %s, want %s", kind, got, want)
				}
			}
		})
	}
}
