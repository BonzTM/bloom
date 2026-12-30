package mediauser_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/testutil"
)

type guardedFixture struct {
	*expirerFixture
	accounts *fakeAccounts
}

func newGuardedFixture(t *testing.T) guardedFixture {
	t.Helper()
	f := &expirerFixture{
		servers: newFakeServers(), expiries: newMemoryExpiries(), resets: newMemoryResets(), clock: testutil.NewFakeClock(testNow),
	}
	accounts := &fakeAccounts{}
	f.people = newGuardedService(t, f.servers, f.expiries, f.resets, f.clock, accounts)
	return guardedFixture{expirerFixture: f, accounts: accounts}
}

func TestChangesToASignInUserAreAuthorizedFirst(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *mediauser.Service) error{
		"disable": func(t *testing.T, s *mediauser.Service) error {
			t.Helper()
			return s.Update(t.Context(), accountID, sam, disable)
		},
		"delete": func(t *testing.T, s *mediauser.Service) error {
			t.Helper()
			return s.Delete(t.Context(), accountID, sam)
		},
		"expiry": func(t *testing.T, s *mediauser.Service) error {
			t.Helper()
			return s.SetExpiry(t.Context(), accountID, sam, testNow.Add(time.Hour), core.MediaUserExpiryDisable)
		},
		"password": func(t *testing.T, s *mediauser.Service) error {
			t.Helper()
			_, err := s.CreatePasswordReset(t.Context(), sam, core.SessionProof{AccountID: accountID})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGuardedFixture(t)
			f.accounts.refusal = core.ErrPermissionNotHeld
			if err := change(t, f.people); !errors.Is(err, core.ErrPermissionNotHeld) {
				t.Fatalf("error = %v", err)
			}
			if len(f.servers.writes) != 0 || len(f.expiries.rows) != 0 || len(f.resets.rows) != 0 || len(f.accounts.calls) != 1 {
				t.Fatalf("refused change left writes %v, calls %v", f.servers.writes, f.accounts.calls)
			}
		})
	}
}

func TestLosingAccessEndsBloomSessions(t *testing.T) {
	end := "end " + samID + " refused=true"
	for name, change := range map[string]func(*testing.T, guardedFixture) error{
		"disable": func(t *testing.T, f guardedFixture) error {
			t.Helper()
			return f.people.Update(t.Context(), accountID, sam, disable)
		},
		"delete": func(t *testing.T, f guardedFixture) error {
			t.Helper()
			return f.people.Delete(t.Context(), accountID, sam)
		},
		"password reset": func(t *testing.T, f guardedFixture) error {
			t.Helper()
			_, err := f.people.RedeemPasswordReset(t.Context(), f.newReset(t), newPassword)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGuardedFixture(t)
			want := end
			if name == "password reset" {
				want = "end " + samID + " refused=false"
			}
			if err := change(t, f); err != nil || !slices.Contains(f.accounts.calls, want) {
				t.Fatalf("change = %v, calls %v", err, f.accounts.calls)
			}
			f = newGuardedFixture(t)
			f.accounts.endFailed = errors.New("database down")
			if err := change(t, f); !errors.Is(err, f.accounts.endFailed) {
				t.Fatalf("sessions that stay open are not reported: %v", err)
			}
		})
	}
	for _, action := range []core.MediaUserExpiryAction{core.MediaUserExpiryDisable, core.MediaUserExpiryDelete} {
		f := newGuardedFixture(t)
		f.schedule(t, action)
		f.clock.Advance(time.Hour)
		f.pass(t)
		if !slices.Contains(f.accounts.calls, end) {
			t.Fatalf("expiry %s kept the sessions: %v", action, f.accounts.calls)
		}
	}
	f := newGuardedFixture(t)
	limits := core.MediaUserPolicyChange{Limits: core.MediaUserLimits{MaxActiveSessions: new(1)}}
	if err := f.people.Update(t.Context(), accountID, sam, limits); err != nil || len(f.accounts.calls) != 0 {
		t.Fatalf("a harmless change = %v, calls %v", err, f.accounts.calls)
	}
}

func TestPasswordResetLinkDiesWithItsCreatorsPermission(t *testing.T) {
	f := newGuardedFixture(t)
	code := f.newReset(t)
	f.accounts.refusal = core.ErrPermissionNotHeld
	if _, err := f.people.RedeemPasswordReset(t.Context(), code, newPassword); !errors.Is(err, core.ErrPasswordResetUnavailable) {
		t.Fatalf("redeem = %v", err)
	}
	f.accounts.refusal = nil
	if _, err := f.people.RedeemPasswordReset(t.Context(), code, newPassword); !errors.Is(err, core.ErrPasswordResetUnavailable) {
		t.Fatalf("redeem a refused link again = %v", err)
	}
	if len(f.servers.writes) != 0 {
		t.Fatalf("writes = %v", f.servers.writes)
	}
}

// The loss is recorded before the media server is asked, so no other change can
// count on the user while the server works.
func TestRemovalIsRecordedBeforeTheServerActs(t *testing.T) {
	begin := "begin " + accountID + " " + samID
	for name, change := range map[string]func(guardedFixture) error{
		"disable": func(f guardedFixture) error { return f.people.Update(context.Background(), accountID, sam, disable) },
		"delete":  func(f guardedFixture) error { return f.people.Delete(context.Background(), accountID, sam) },
	} {
		f := newGuardedFixture(t)
		seen := false
		f.servers.duringWrite = func() { seen = slices.Equal(f.accounts.calls, []string{begin}) }
		if err := change(f); err != nil || !seen {
			t.Errorf("%s = %v, recorded first %v: %v", name, err, seen, f.accounts.calls)
		}
	}
	f := newGuardedFixture(t)
	enable := core.MediaUserPolicyChange{Disabled: new(false)}
	if err := f.people.Update(t.Context(), accountID, sam, enable); err != nil || !slices.Contains(f.accounts.calls, "allow "+samID) {
		t.Fatalf("enable = %v, calls %v", err, f.accounts.calls)
	}
}

func TestResetLinkNeedsTheOperatorsSession(t *testing.T) {
	f := newGuardedFixture(t)
	f.accounts.signedOut = core.ErrAccountChanged
	if _, err := f.people.CreatePasswordReset(t.Context(), sam, core.SessionProof{AccountID: accountID}); !errors.Is(err, core.ErrAccountChanged) {
		t.Fatalf("create after sign-out = %v", err)
	}
	if len(f.resets.rows) != 0 {
		t.Fatal("a signed-out operator got a reset link")
	}
}

func TestExpiryWaitsForAnotherAdministrator(t *testing.T) {
	for _, action := range []core.MediaUserExpiryAction{core.MediaUserExpiryDisable, core.MediaUserExpiryDelete} {
		f := newGuardedFixture(t)
		f.schedule(t, action)
		f.accounts.refusal = core.ErrLastRoleAdministrator
		f.clock.Advance(time.Hour)
		f.pass(t)
		expiry := f.expiries.rows[samID]
		if len(f.servers.writes) != 0 || expiry.State != core.MediaUserExpiryScheduled ||
			!strings.Contains(expiry.LastError, "last account that can manage roles") {
			t.Fatalf("%s: writes = %v, expiry = %+v", action, f.servers.writes, expiry)
		}
		f.assertAudit(t, telemetry.AuditDenied, "last_role_administrator")
		f.accounts.refusal = nil
		f.clock.Advance(2 * time.Minute)
		f.pass(t)
		if len(f.servers.writes) != 1 {
			t.Fatalf("%s was not applied once another administrator existed: %v", action, f.servers.writes)
		}
	}
}
