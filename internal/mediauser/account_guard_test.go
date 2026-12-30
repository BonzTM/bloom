package mediauser_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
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
			_, err := s.CreatePasswordReset(t.Context(), sam, accountID)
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
	end := "end " + samID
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
			if err := change(t, f); err != nil || !slices.Contains(f.accounts.calls, end) {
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
