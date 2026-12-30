package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeSessionLinks struct {
	linked bool
	err    error
}

func (f *fakeSessionLinks) MediaSessionLinked(context.Context, MediaSession) (bool, error) {
	return f.linked, f.err
}

type fakeStatuses struct {
	disabled map[string]bool
	err      error
	calls    int
	during   func()
}

func (f *fakeStatuses) MediaUserStatuses(context.Context, string) (map[string]bool, error) {
	f.calls++
	if f.during != nil {
		f.during()
	}
	return f.disabled, f.err
}

type stepClock struct{ now time.Time }

func (c *stepClock) Now() time.Time { return c.now }

func newTestGuard(t *testing.T) (*MediaSessionGuard, *fakeSessionLinks, *fakeStatuses, *stepClock) {
	t.Helper()
	links, statuses := &fakeSessionLinks{linked: true}, &fakeStatuses{disabled: map[string]bool{"mia": false, "admin": false}}
	clock := &stepClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	guard, err := NewMediaSessionGuard(links, statuses, clock)
	if err != nil {
		t.Fatalf("NewMediaSessionGuard: %v", err)
	}
	return guard, links, statuses, clock
}

var miaSession = MediaSession{AccountID: "account", MediaServerID: "server", MediaUserID: "mia"}

func TestMediaSessionEndsWhenTheServerDisablesOrDeletesTheUser(t *testing.T) {
	for name, answer := range map[string]map[string]bool{
		"disabled": {"mia": true, "admin": false}, "deleted": {"admin": false},
	} {
		t.Run(name, func(t *testing.T) {
			guard, _, statuses, clock := newTestGuard(t)
			if err := guard.Check(t.Context(), miaSession); err != nil {
				t.Fatalf("active user: %v", err)
			}
			statuses.disabled = answer
			clock.now = clock.now.Add(MediaSessionRecheckInterval - time.Second)
			if err := guard.Check(t.Context(), miaSession); err != nil || statuses.calls != 1 {
				t.Fatalf("inside the interval = %v after %d calls", err, statuses.calls)
			}
			clock.now = clock.now.Add(time.Second)
			if err := guard.Check(t.Context(), miaSession); !errors.Is(err, ErrMediaSessionEnded) {
				t.Fatalf("after the interval = %v", err)
			}
			guard.Confirm("server", "mia")
			if err := guard.Check(t.Context(), miaSession); err != nil {
				t.Fatalf("after a new successful sign-in: %v", err)
			}
		})
	}
}

func TestMediaSessionSurvivesAServerThatDoesNotAnswer(t *testing.T) {
	guard, _, statuses, clock := newTestGuard(t)
	statuses.err = &MediaServerError{Kind: MediaServerUnavailable, Operation: "user_statuses"}
	for range 3 {
		if err := guard.Check(t.Context(), miaSession); err != nil {
			t.Fatalf("down server ended a session: %v", err)
		}
	}
	if statuses.calls != 1 {
		t.Fatalf("a down server was asked %d times in one interval", statuses.calls)
	}
	statuses.err, statuses.disabled = nil, map[string]bool{}
	clock.now = clock.now.Add(mediaSessionRetryInterval)
	if err := guard.Check(t.Context(), miaSession); err != nil {
		t.Fatalf("an empty user list ended a session: %v", err)
	}
	// A refusal that Bloom already knows outlives a later outage.
	statuses.disabled = map[string]bool{"mia": true}
	clock.now = clock.now.Add(mediaSessionRetryInterval)
	if err := guard.Check(t.Context(), miaSession); !errors.Is(err, ErrMediaSessionEnded) {
		t.Fatalf("disabled user = %v", err)
	}
	statuses.err = errors.New("down again")
	clock.now = clock.now.Add(MediaSessionRecheckInterval)
	if err := guard.Check(t.Context(), miaSession); !errors.Is(err, ErrMediaSessionEnded) {
		t.Fatalf("disabled user during an outage = %v", err)
	}
}

func TestMediaSessionChecksTheLinkEveryTimeAndTheServerOnceAtATime(t *testing.T) {
	guard, links, statuses, _ := newTestGuard(t)
	statuses.during = func() {
		statuses.during = nil
		if err := guard.Check(t.Context(), miaSession); err != nil {
			t.Errorf("request during a check = %v", err)
		}
	}
	if err := guard.Check(t.Context(), miaSession); err != nil || statuses.calls != 1 {
		t.Fatalf("check = %v after %d calls", err, statuses.calls)
	}
	links.linked = false
	if err := guard.Check(t.Context(), miaSession); !errors.Is(err, ErrMediaSessionEnded) {
		t.Fatalf("removed link = %v", err)
	}
	links.err = errors.New("database down")
	if err := guard.Check(t.Context(), miaSession); err == nil || errors.Is(err, ErrMediaSessionEnded) {
		t.Fatalf("storage failure = %v", err)
	}
}

// Another replica signed the user in after this one last asked.
func TestMediaSessionIgnoresARefusalOlderThanTheSignIn(t *testing.T) {
	guard, _, statuses, clock := newTestGuard(t)
	delete(statuses.disabled, "mia")
	other := MediaSession{AccountID: "x", MediaServerID: "server", MediaUserID: "admin"}
	if err := guard.Check(t.Context(), other); err != nil {
		t.Fatalf("seed answer: %v", err)
	}
	clock.now = clock.now.Add(10 * time.Second)
	fresh := miaSession
	fresh.AuthenticatedAt = clock.now
	statuses.err = errors.New("down")
	for range 3 {
		clock.now = clock.now.Add(time.Second)
		if err := guard.Check(t.Context(), fresh); err != nil {
			t.Fatalf("an older refusal ended a new session: %v", err)
		}
	}
	if statuses.calls != 2 {
		t.Fatalf("calls = %d, want one refresh for the new session", statuses.calls)
	}
	statuses.err, statuses.disabled = nil, map[string]bool{"mia": false, "admin": false}
	clock.now = clock.now.Add(mediaSessionRetryInterval)
	if err := guard.Check(t.Context(), fresh); err != nil || statuses.calls != 3 {
		t.Fatalf("after a refresh = %v, %d calls", err, statuses.calls)
	}
	statuses.disabled = map[string]bool{"mia": true, "admin": false}
	clock.now = clock.now.Add(MediaSessionRecheckInterval)
	if err := guard.Check(t.Context(), fresh); !errors.Is(err, ErrMediaSessionEnded) {
		t.Fatalf("a newer refusal = %v", err)
	}
}

// Clocks of replicas differ, so an answer from just after the sign-in may still
// be older than it. A later answer settles it.
func TestMediaSessionAllowsForClockSkewBetweenReplicas(t *testing.T) {
	guard, _, statuses, clock := newTestGuard(t)
	statuses.disabled = map[string]bool{"mia": true, "admin": false}
	fresh := miaSession
	fresh.AuthenticatedAt = clock.now.Add(-mediaSessionClockSkew / 2)
	if err := guard.Check(t.Context(), fresh); err != nil {
		t.Fatalf("a refusal within the skew ended the session: %v", err)
	}
	clock.now = clock.now.Add(mediaSessionRetryInterval)
	if err := guard.Check(t.Context(), fresh); !errors.Is(err, ErrMediaSessionEnded) || statuses.calls != 2 {
		t.Fatalf("a repeated refusal = %v after %d calls", err, statuses.calls)
	}
}

func TestMediaSessionCheckOutlivesTheClient(t *testing.T) {
	guard, _, _, _ := newTestGuard(t)
	ctx, cancel := context.WithCancel(t.Context())
	statuses := statusFunc(func(call context.Context) (map[string]bool, error) {
		cancel()
		if _, bounded := call.Deadline(); !bounded {
			t.Error("the check has no deadline")
		}
		return map[string]bool{"mia": true}, call.Err()
	})
	guard.servers = statuses
	if err := guard.Check(ctx, miaSession); !errors.Is(err, ErrMediaSessionEnded) {
		t.Fatalf("a client that left discarded the answer: %v", err)
	}
}

type statusFunc func(context.Context) (map[string]bool, error)

func (f statusFunc) MediaUserStatuses(ctx context.Context, _ string) (map[string]bool, error) {
	return f(ctx)
}
