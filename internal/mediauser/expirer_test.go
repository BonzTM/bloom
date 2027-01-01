package mediauser_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/testutil"
)

type expirerFixture struct {
	servers  *fakeServers
	expiries *memoryExpiries
	resets   *memoryResets
	people   *mediauser.Service
	clock    *testutil.FakeClock
	audits   []telemetry.AuditEvent
	outcomes []string
	logs     bytes.Buffer
}

func (f *expirerFixture) Emit(_ context.Context, event telemetry.AuditEvent) error {
	f.audits = append(f.audits, event)
	return nil
}

func (f *expirerFixture) IncMediaUserExpiry(action, outcome string) {
	f.outcomes = append(f.outcomes, action+" "+outcome)
}

func newExpirerFixture(t *testing.T) *expirerFixture {
	t.Helper()
	f := &expirerFixture{servers: newFakeServers(), expiries: newMemoryExpiries(), resets: newMemoryResets(), clock: testutil.NewFakeClock(testNow)}
	f.people = newTestServiceWith(t, f.servers, f.expiries, f.resets, f.clock)
	return f
}

func (f *expirerFixture) schedule(t *testing.T, action core.MediaUserExpiryAction) {
	t.Helper()
	if err := f.people.SetExpiry(t.Context(), accountID, sam, testNow.Add(time.Hour), action); err != nil {
		t.Fatalf("SetExpiry: %v", err)
	}
}

// pass runs exactly one worker pass, the way Run does.
func (f *expirerFixture) pass(t *testing.T) {
	t.Helper()
	f.passWith(t, t.Context())
}

func (f *expirerFixture) passWith(t *testing.T, parent context.Context) { //nolint:revive // t comes first in the helpers of this file.
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	worker, err := mediauser.NewExpirer(mediauser.ExpirerConfig{}, mediauser.ExpirerDependencies{
		Queue: f.expiries, People: f.people, Clock: f.clock, Metrics: f, Audit: f,
		Logger: slog.New(slog.NewTextHandler(&f.logs, nil)),
		Wait: func(context.Context, time.Duration) error {
			cancel()
			return context.Canceled
		},
	})
	if err != nil {
		t.Fatalf("NewExpirer: %v", err)
	}
	if err := worker.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func (f *expirerFixture) assertAudit(t *testing.T, result telemetry.AuditResult, reason string) {
	t.Helper()
	if len(f.audits) != 1 {
		t.Fatalf("audits = %+v, want one", f.audits)
	}
	event := f.audits[0]
	if event.Actor != "system" || event.Action != "media_user.expire" || event.Result != result || event.Reason != reason ||
		event.Resource != mediauser.AuditResource(sam) {
		t.Fatalf("audit = %+v", event)
	}
}

func TestExpirerDisablesOnceWhenDue(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.pass(t)
	if len(f.servers.writes) != 0 {
		t.Fatalf("writes before the date = %v", f.servers.writes)
	}
	f.clock.Advance(time.Hour)
	f.pass(t)
	f.pass(t)
	if !f.servers.users[samID].Disabled || !slices.Equal(f.servers.writes, []string{"policy " + samID}) {
		t.Fatalf("user = %+v, writes = %v", f.servers.users[samID], f.servers.writes)
	}
	if state := f.expiries.rows[samID].State; state != core.MediaUserExpiryApplied {
		t.Fatalf("state = %s", state)
	}
	f.assertAudit(t, telemetry.AuditSuccess, "disabled")
}

func TestExpirerDeletesAndDropsTheRecord(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDelete)
	f.clock.Advance(time.Hour)
	f.pass(t)
	if _, exists := f.servers.users[samID]; exists || len(f.expiries.rows) != 0 {
		t.Fatalf("users = %+v, expiries = %+v", f.servers.users, f.expiries.rows)
	}
	f.assertAudit(t, telemetry.AuditSuccess, "deleted")
}

func TestExpirerNeverTouchesAnAdministrator(t *testing.T) {
	for _, action := range []core.MediaUserExpiryAction{core.MediaUserExpiryDisable, core.MediaUserExpiryDelete} {
		f := newExpirerFixture(t)
		f.schedule(t, action)
		promoted := f.servers.users[samID]
		promoted.Administrator = true
		f.servers.users[samID] = promoted
		f.clock.Advance(time.Hour)
		f.pass(t)
		f.clock.Advance(24 * time.Hour)
		f.pass(t)
		if len(f.servers.writes) != 0 {
			t.Fatalf("%s writes = %v, want none", action, f.servers.writes)
		}
		if state := f.expiries.rows[samID].State; state != core.MediaUserExpirySkipped {
			t.Fatalf("%s state = %s", action, state)
		}
		f.assertAudit(t, telemetry.AuditDenied, "administrator")
	}
}

func TestExpirerKeepsRetryingWhileTheServerIsDown(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.servers.err = &core.MediaServerError{
		Kind: core.MediaServerUnavailable, Operation: "get_user", Err: errors.New("dial tcp secret-host"),
	}
	f.clock.Advance(time.Hour)
	delays := make([]time.Duration, 0, 12)
	for range 12 {
		f.pass(t)
		row := f.expiries.rows[samID]
		if row.State != core.MediaUserExpiryScheduled || row.LastError != "media server get_user: unavailable" {
			t.Fatalf("row = %+v", row)
		}
		delays = append(delays, row.NextAttemptAt.Sub(f.clock.Now()))
		f.clock.Set(row.NextAttemptAt)
	}
	if delays[0] != time.Minute || delays[1] != 2*time.Minute || delays[11] != time.Hour {
		t.Fatalf("delays = %v", delays)
	}
	if strings.Contains(f.logs.String(), "secret-host") {
		t.Fatal("log contains upstream detail")
	}
	f.servers.err = nil
	f.pass(t)
	if !f.servers.users[samID].Disabled {
		t.Fatal("user was not disabled once the server returned")
	}
}

// Earlier failures make the wait longer. Bloom's own limit does not.
func TestExpirerAsksAgainSoonWhenBloomIsBusy(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.servers.err = &core.MediaServerError{Kind: core.MediaServerSaturated, Operation: "get_user"}
	f.clock.Advance(time.Hour)
	for range 8 {
		f.pass(t)
		row := f.expiries.rows[samID]
		if delay := row.NextAttemptAt.Sub(f.clock.Now()); row.State != core.MediaUserExpiryScheduled || delay != time.Minute {
			t.Fatalf("row = %+v, next attempt in %s, want a minute", row, delay)
		}
		f.clock.Set(row.NextAttemptAt)
	}
	// The first real failure after them waits like a first failure.
	f.servers.err = &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "get_user"}
	f.pass(t)
	if row := f.expiries.rows[samID]; row.Attempts != 1 || row.NextAttemptAt.Sub(f.clock.Now()) != time.Minute {
		t.Fatalf("after the first real failure = %+v", row)
	}
}

// A shutdown while the worker waits for its place is no attempt.
func TestExpirerGivesTheAttemptBackAtShutdown(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.clock.Advance(time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	f.expiries.beforeHolds = cancel
	f.servers.err = core.NotAsked(context.Canceled)
	f.passWith(t, ctx)
	if row := f.expiries.rows[samID]; row.Attempts != 0 || row.LeaseToken != "" || row.State != core.MediaUserExpiryScheduled {
		t.Fatalf("row = %+v, want no attempt and no lease", row)
	}
}

func TestExpirerDropsAUserDeletedOutOfBand(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	delete(f.servers.users, samID)
	f.clock.Advance(time.Hour)
	// The server hides a record Bloom cannot read: that may be this user.
	f.pass(t)
	if row := f.expiries.rows[samID]; row.State != core.MediaUserExpiryScheduled || row.LastError == "" {
		t.Fatalf("row without proof = %+v", row)
	}
	f.servers.skipped, f.audits = 0, nil
	f.clock.Advance(time.Hour)
	f.pass(t)
	if len(f.expiries.rows) != 0 {
		t.Fatalf("expiries = %+v, want none", f.expiries.rows)
	}
	f.assertAudit(t, telemetry.AuditSuccess, "user_missing")
}

func TestExpirerRepeatsAnActionWhoseSettlementWasLost(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.clock.Advance(time.Hour)
	f.expiries.settleErr = errors.New("database restarted")
	f.pass(t)
	f.expiries.settleErr = nil
	f.pass(t)
	if len(f.servers.writes) != 1 {
		t.Fatalf("writes under a live lease = %v", f.servers.writes)
	}
	f.clock.Advance(10 * time.Minute)
	f.pass(t)
	if len(f.servers.writes) != 2 || f.expiries.rows[samID].State != core.MediaUserExpiryApplied {
		t.Fatalf("writes = %v, row = %+v", f.servers.writes, f.expiries.rows[samID])
	}
}

func TestExpirerSurvivesAPanic(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.servers.panicOnWrite = true
	f.clock.Advance(time.Hour)
	f.pass(t)
	if row := f.expiries.rows[samID]; row.LastError != "the access expiry could not be applied" {
		t.Fatalf("row = %+v", row)
	}
}

func TestNewExpirerRejectsAShortLease(t *testing.T) {
	f := newExpirerFixture(t)
	_, err := mediauser.NewExpirer(mediauser.ExpirerConfig{LeaseDuration: 20 * time.Second}, mediauser.ExpirerDependencies{
		Queue: f.expiries, People: f.people, Clock: f.clock, Metrics: f, Audit: f, Logger: slog.New(slog.DiscardHandler),
	})
	if !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("NewExpirer = %v", err)
	}
	if _, err := mediauser.NewExpirer(mediauser.ExpirerConfig{}, mediauser.ExpirerDependencies{}); err == nil {
		t.Fatal("NewExpirer accepted missing dependencies")
	}
}

func TestSetExpiryRefusals(t *testing.T) {
	for name, testCase := range map[string]struct {
		ref    mediauser.Ref
		at     time.Time
		action core.MediaUserExpiryAction
		want   error
	}{
		"administrator":  {root, testNow.Add(time.Hour), core.MediaUserExpiryDisable, core.ErrMediaUserAdministrator},
		"past date":      {sam, testNow, core.MediaUserExpiryDisable, core.ErrInvalidArgument},
		"too far":        {sam, testNow.AddDate(11, 0, 0), core.MediaUserExpiryDisable, core.ErrInvalidArgument},
		"unknown action": {sam, testNow.Add(time.Hour), "suspend", core.ErrInvalidArgument},
	} {
		f := newExpirerFixture(t)
		if err := f.people.SetExpiry(t.Context(), accountID, testCase.ref, testCase.at, testCase.action); !errors.Is(err, testCase.want) {
			t.Errorf("%s = %v, want %v", name, err, testCase.want)
		}
		if len(f.expiries.rows) != 0 {
			t.Errorf("%s stored %+v", name, f.expiries.rows)
		}
	}
}

func TestExpiryIsListedClearedAndForgotten(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	people, err := f.people.List(t.Context(), serverID)
	if err != nil || people.Items[1].Expiry == nil || people.Items[0].Expiry != nil {
		t.Fatalf("people = %+v, %v", people, err)
	}
	// Enabling someone keeps an end date that is still ahead.
	enable := core.MediaUserPolicyChange{Disabled: new(false)}
	if err := f.people.Update(t.Context(), accountID, sam, enable); err != nil || len(f.expiries.rows) != 1 {
		t.Fatalf("enable before the date = %v, expiries %+v", err, f.expiries.rows)
	}
	f.clock.Advance(time.Hour)
	f.pass(t)
	if err := f.people.Update(t.Context(), accountID, sam, enable); err != nil || len(f.expiries.rows) != 0 {
		t.Fatalf("enable after the date = %v, expiries %+v", err, f.expiries.rows)
	}
	if err := f.people.SetExpiry(t.Context(), accountID, sam, f.clock.Now().Add(time.Hour), core.MediaUserExpiryDisable); err != nil {
		t.Fatalf("SetExpiry: %v", err)
	}
	// Clearing needs no media server.
	f.servers.err = errors.New("down")
	if err := f.people.ClearExpiry(t.Context(), sam); err != nil || len(f.expiries.rows) != 0 {
		t.Fatalf("clear = %v, expiries %+v", err, f.expiries.rows)
	}
}
