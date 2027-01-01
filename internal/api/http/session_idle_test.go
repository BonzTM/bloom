package http

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// expiryStore tells when a session ends, as the store of Bloom does.
type expiryStore struct {
	*controllableSessionStore
	expiry time.Time
}

func (s *expiryStore) FindCtx(ctx context.Context, token string) ([]byte, bool, error) {
	data, found, err := s.controllableSessionStore.FindCtx(ctx, token)
	if found {
		core.MarkSessionLoaded(ctx, token, s.expiry)
	}
	return data, found, err
}

// A request that only reads must not wait for a write, unless the idle expiry has
// moved far enough. The failing store shows whether the request writes.
func TestReadWritesTheSessionOnlyWhenItsIdleExpiryMoved(t *testing.T) {
	const idle = 15 * time.Minute // As in newAuthHarnessConfig, with a lifetime of one hour.
	tests := []struct {
		name   string
		left   time.Duration // Until the stored session ends.
		writes bool
	}{
		{"just renewed", idle, false},
		{"renewed a moment ago", idle - 5*time.Second, false},
		{"renewed a while ago", idle - 10*time.Second, true},
		{"almost over", time.Second, true},
		{"from before a shorter idle timeout", 50 * time.Minute, true},
		{"from before a slightly shorter idle timeout", idle + 5*time.Second, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newAuthHarness(t, nil)
			cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
			h.sessionStore.mu.Lock()
			h.sessionStore.commitErr = errors.Join(core.ErrSessionStore, core.ErrDatabaseBusy)
			h.sessionStore.mu.Unlock()
			h.server.sessions.Store = &expiryStore{h.sessionStore, time.Now().Add(test.left)}

			answer := h.request(t, http.MethodGet, "/api/v1/auth/me", "", cookie)
			want := http.StatusOK
			if test.writes {
				want = http.StatusServiceUnavailable
			}
			if answer.Code != want {
				t.Fatalf("status = %d, want %d: %s", answer.Code, want, answer.Body.String())
			}
			if got := answer.Header().Values("Set-Cookie"); len(got) != 0 {
				t.Errorf("Set-Cookie = %v without a write, want none", got)
			}
		})
	}
}

// The browser keeps its cookie as long as Bloom keeps the session.
func TestRenewedIdleExpiryReachesTheCookie(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.server.sessions.Store = &expiryStore{h.sessionStore, time.Now().Add(time.Minute)}
	renewed := sessionCookie(t, h.request(t, http.MethodGet, "/api/v1/auth/me", "", cookie))
	if left := time.Until(renewed.Expires); renewed.Value != cookie.Value || left < 14*time.Minute {
		t.Fatalf("the cookie ends in %s, want about 15 minutes for the same session", left)
	}
}

func TestIdleExpiryNeverPassesTheLifetime(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	deadline := now.Add(time.Minute)
	if idleExpiryMoved(deadline, deadline, now, time.Hour) {
		t.Error("a session that already ends with its lifetime is written again")
	}
	if !idleExpiryMoved(now.Add(10*time.Second), deadline, now, time.Hour) {
		t.Error("a session that can still be extended to its lifetime is not written")
	}
}
