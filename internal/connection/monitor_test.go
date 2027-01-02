package connection

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const leak = "http://admin:hunter2@10.0.0.7:7878/?apikey=abc123"

// services are connections whose answers a test controls.
type services struct {
	mu      sync.Mutex
	answers map[string]func(context.Context) error
	listErr error
}

func (s *services) set(id string, answer func(context.Context) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[id] = answer
}

func (s *services) Connections(context.Context) ([]core.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	connections := make([]core.Connection, 0, len(s.answers))
	for _, id := range slices.Sorted(maps.Keys(s.answers)) {
		connections = append(connections, core.Connection{Kind: core.ConnectionDownloadManager, ID: id, Name: "name of " + id})
	}
	return connections, s.listErr
}

func (s *services) CheckConnection(ctx context.Context, id string) error {
	s.mu.Lock()
	answer := s.answers[id]
	s.mu.Unlock()
	return answer(ctx)
}

func works(context.Context) error { return nil }

func refuses(context.Context) error {
	return &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable, Err: errors.New("dial " + leak)}
}

func hangs(ctx context.Context) error {
	<-ctx.Done()
	return &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable, Err: fmt.Errorf("get %s: %w", leak, ctx.Err())}
}

// local fails before the call leaves Bloom, as the read of the stored key can.
func local(context.Context) error {
	return fmt.Errorf("get credential of %s: %w", leak, context.DeadlineExceeded)
}

// memoryStore follows the rules of the real one, which the engine suite proves.
type memoryStore struct {
	mu   sync.Mutex
	rows map[string]core.ConnectionHealth
	err  error
}

func (s *memoryStore) ListConnectionHealth(context.Context) ([]core.ConnectionHealth, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Values(s.rows)), s.err
}

func (s *memoryStore) RecordConnectionCheck(_ context.Context, check core.ConnectionCheck) (core.ConnectionHealth, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.rows[check.ID]
	row.Kind, row.ID, row.CheckedAt, row.Failure = check.Kind, check.ID, check.At, check.Failure
	if check.Failure == "" {
		row.AnsweredAt, row.FailedSince = &check.At, nil
	} else if row.FailedSince == nil {
		row.FailedSince = &check.At
	}
	s.rows[check.ID] = row
	return row, true, s.err
}

func (s *memoryStore) ForgetConnection(_ context.Context, _ core.ConnectionKind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rows, id)
	return nil
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() } // The virtual time of the test.

type fixture struct {
	*Monitor
	services *services
	store    *memoryStore
	log      *bytes.Buffer
}

// start runs a monitor in a bubble with virtual time.
func start(t *testing.T, answers map[string]func(context.Context) error) fixture {
	t.Helper()
	f := fixture{
		services: &services{answers: answers},
		store:    &memoryStore{rows: map[string]core.ConnectionHealth{}}, log: &bytes.Buffer{},
	}
	monitor, err := NewMonitor(f.store, wallClock{}, slog.New(slog.NewTextHandler(f.log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	monitor.Watch([]core.ConnectionChecker{f.services})
	f.Monitor = monitor
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- monitor.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	return f
}

// logged waits until the monitor is idle, so that nothing writes meanwhile.
func (f fixture) logged() string {
	synctest.Wait()
	return f.log.String()
}

func (f fixture) status(t *testing.T, id string) core.ConnectionState {
	t.Helper()
	states, err := f.States(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range states {
		if state.ID == id {
			return state
		}
	}
	return core.ConnectionState{}
}

// Spec 0002, AC-3: only the connection that stops shows a failure, within the
// 2 minutes of the outage, and the failure clears within 2 minutes.
func TestOnlyTheConnectionThatStopsFails(t *testing.T) {
	for name, stopped := range map[string]func(context.Context) error{"refuses": refuses, "hangs": hangs} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, map[string]func(context.Context) error{"one": works, "two": works})
				time.Sleep(time.Second) // The outage starts right after a check.
				outage := time.Now()
				f.services.set("one", stopped)
				time.Sleep(50 * time.Second)
				if got := f.status(t, "one").Health.Status(); got != core.ConnectionOK {
					t.Errorf("after one failed check the status is %q, want ok", got)
				}
				time.Sleep(20 * time.Second)
				failed := f.status(t, "one").Health
				if failed.Status() != core.ConnectionFailed || failed.Failure != core.ConnectionUnreachable {
					t.Errorf("70 seconds into the outage: %+v, want unreachable", failed)
				}
				if delay := failed.FailedSince.Sub(outage); delay < 0 || delay > checkInterval {
					t.Errorf("failed since %s after the outage started, want at most one interval", delay)
				}
				if other := f.status(t, "two").Health; other.Status() != core.ConnectionOK || time.Since(other.CheckedAt) > checkInterval {
					t.Errorf("the other connection: %+v, want ok and checked in time", other)
				}
				time.Sleep(2 * time.Minute)
				f.services.set("one", works)
				time.Sleep(checkInterval + checkLimit)
				if got := f.status(t, "one").Health.Status(); got != core.ConnectionOK {
					t.Errorf("40 seconds after the answer the status is %q, want ok", got)
				}
				for _, line := range []string{"connection failed", "connection works again"} {
					if count := strings.Count(f.logged(), line); count != 1 {
						t.Errorf("logged %q %d times, want once:\n%s", line, count, f.logged())
					}
				}
			})
		})
	}
}

// Only the service itself can show that it fails. Trouble inside Bloom leaves
// the state as it was, until it is too old to say anything.
func TestLocalTroubleIsNoFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, map[string]func(context.Context) error{"one": works, "two": refuses, "new": local})
		time.Sleep(time.Minute + time.Second)
		f.services.set("one", local)
		f.services.set("two", local)
		time.Sleep(time.Minute + 30*time.Second)
		if one, two := f.status(t, "one").Health.Status(), f.status(t, "two").Health.Status(); one != core.ConnectionOK || two != core.ConnectionFailed {
			t.Errorf("after 90 seconds of local trouble the states are %q and %q, want the last known ok and failed", one, two)
		}
		time.Sleep(time.Minute)
		for _, id := range []string{"one", "two", "new"} {
			if got := f.status(t, id).Health.Status(); got != core.ConnectionUnchecked {
				t.Errorf("%s is %q without a result for more than 2 minutes, want unchecked", id, got)
			}
		}
		if count := strings.Count(f.logged(), "connection could not be checked"); count != 3 {
			t.Errorf("logged the local trouble %d times, want once for each connection:\n%s", count, f.logged())
		}
		f.services.set("two", refuses)
		time.Sleep(time.Minute)
		if got := f.status(t, "two").Health; got.Status() != core.ConnectionFailed || time.Since(*got.FailedSince) < 3*time.Minute {
			t.Errorf("after the trouble: %+v, want the time of the first failure", got)
		}
	})
}

// One failed check keeps an answer on the page, but only while the answer is new.
func TestOldAnswerDoesNotCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, map[string]func(context.Context) error{"stopped": works, "blocked": works})
		want := func(id string, status core.ConnectionStatus) {
			t.Helper()
			if got := f.status(t, id).Health; got.Status() != status {
				t.Errorf("%s: %+v is %q, want %q", id, got, got.Status(), status)
			}
		}
		time.Sleep(time.Second)
		f.services.set("stopped", local) // As long without a result as a Bloom that was off.
		f.services.set("blocked", refuses)
		time.Sleep(checkInterval)
		want("blocked", core.ConnectionOK)
		f.services.set("blocked", local)
		time.Sleep(100 * time.Second)
		want("blocked", core.ConnectionUnchecked) // Its failed check is 101 seconds old, its answer 131.
		time.Sleep(time.Hour)
		f.services.set("stopped", refuses)
		time.Sleep(checkInterval)
		want("stopped", core.ConnectionUnchecked)
		time.Sleep(checkInterval)
		want("stopped", core.ConnectionFailed)
	})
}

// The error of a service can hold its address and key. Nothing of it is kept.
func TestErrorTextIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, map[string]func(context.Context) error{"one": refuses, "two": hangs, "three": local})
		time.Sleep(2 * time.Minute)
		var text strings.Builder
		text.WriteString(f.logged())
		for _, id := range []string{"one", "two", "three"} {
			state := f.status(t, id)
			fmt.Fprintf(&text, "%+v", state)
		}
		kept := text.String()
		if strings.Count(kept, "name of three") < 2 || strings.Count(kept, string(core.ConnectionUnreachable)) < 4 {
			t.Errorf("the log or the state is missing, so this proves nothing: %s", kept)
		}
		for _, secret := range []string{"hunter2", "10.0.0.7", "abc123"} {
			if strings.Contains(kept, secret) {
				t.Errorf("%q was kept: %s", secret, kept)
			}
		}
	})
}

func TestDeletedConnectionsAreForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gone := func(context.Context) error { return core.ErrNotFound }
		f := start(t, map[string]func(context.Context) error{"one": works, "two": works, "deleted meanwhile": gone})
		future := core.ConnectionHealth{Kind: "of a later version", ID: "three"}
		f.store.mu.Lock()
		f.store.rows["three"] = future
		f.store.mu.Unlock()
		time.Sleep(time.Second)
		f.services.mu.Lock()
		delete(f.services.answers, "two")
		f.services.listErr = errors.New("the database is busy")
		f.services.mu.Unlock()
		time.Sleep(checkInterval)
		wantRows := func(want ...string) {
			t.Helper()
			f.store.mu.Lock()
			defer f.store.mu.Unlock()
			if got := slices.Sorted(maps.Keys(f.store.rows)); !slices.Equal(got, want) {
				t.Errorf("stored %q, want %q", got, want)
			}
		}
		wantRows("one", "three", "two") // An unreadable list is no proof of a deletion.
		f.services.mu.Lock()
		f.services.listErr = nil
		f.services.mu.Unlock()
		time.Sleep(checkInterval)
		wantRows("one", "three")
	})
}

func TestStoreFailuresDoNotStopTheMonitor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, map[string]func(context.Context) error{"one": works})
		time.Sleep(time.Second)
		f.store.mu.Lock()
		f.store.err = errors.New("the database is gone")
		f.store.mu.Unlock()
		time.Sleep(time.Minute)
		if _, err := f.States(t.Context()); err == nil {
			t.Error("States hides that the store failed")
		}
		f.store.mu.Lock()
		f.store.err = nil
		f.store.mu.Unlock()
		f.services.set("one", refuses)
		time.Sleep(time.Minute + time.Second)
		if got := f.status(t, "one").Health.Status(); got != core.ConnectionFailed {
			t.Errorf("after the store is back the status is %q, want failed", got)
		}
	})
}

func TestClassify(t *testing.T) {
	t.Parallel()
	manager := func(kind core.DownloadManagerErrorKind) error {
		return fmt.Errorf("check: %w", &core.DownloadManagerError{Kind: kind})
	}
	media := func(kind core.MediaServerErrorKind) error {
		return fmt.Errorf("check: %w", &core.MediaServerError{Kind: kind})
	}
	client := func(reason core.DownloadClientReason) error {
		return fmt.Errorf("check: %w", &core.DownloadClientError{Reason: reason})
	}
	helper := func(reason core.IndexerHelperReason) error {
		return fmt.Errorf("check: %w", &core.IndexerHelperError{Reason: reason})
	}
	for want, errs := range map[core.ConnectionFailure][]error{
		"":                           {nil},
		core.ConnectionUnreachable:   {manager(core.DownloadManagerUnavailable), media(core.MediaServerUnavailable), client(core.DownloadClientUnreachable), client(core.DownloadClientTimeout), client(core.DownloadClientUnavailable), helper(core.HelperUnreachable), helper(core.HelperTimeout), helper(core.HelperCertificate)},
		core.ConnectionUnauthorized:  {manager(core.DownloadManagerUnauthorized), media(core.MediaServerUnauthorized), client(core.DownloadClientWrongKey), client(core.DownloadClientWrongLogin), client(core.DownloadClientAccessDenied), client(core.DownloadClientBanned)},
		core.ConnectionNotFound:      {manager(core.DownloadManagerNotFound), media(core.MediaServerNotFound)},
		core.ConnectionMalformed:     {manager(core.DownloadManagerMalformed), media(core.MediaServerMalformed), client(core.DownloadClientMalformed), helper(core.HelperOther), helper(core.HelperFailed)},
		core.ConnectionCheckFailed:   {manager("new"), media("new"), client("new")},
		core.ConnectionMisconfigured: {client(core.DownloadClientOldVersion), client(core.DownloadClientUnknownCategory), client(core.DownloadClientAddOnlyKey), client(core.DownloadClientHostRefused), client(core.DownloadClientBlocked), helper(core.HelperForbidden)},
	} {
		for _, err := range errs {
			if got, known := classify(err); got != want || !known {
				t.Errorf("classify(%v) = %q, %t, want %q", err, got, known, want)
			}
		}
	}
	if _, known := classify(fmt.Errorf("get: %w", core.ErrNotFound)); known {
		t.Error("a deleted connection counts as a result")
	}
	for _, err := range []error{&core.DownloadClientError{Reason: core.DownloadClientUnreachable, Err: core.ErrModuleOff}, media(core.MediaServerSaturated), context.DeadlineExceeded, errors.New("decrypt")} {
		if _, known := classify(err); known {
			t.Errorf("%v never left Bloom and counts as a result", err)
		}
	}
}
