package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// expiryStore tells when a session ends, as the store of Bloom does, and counts
// the attempts to save one.
type expiryStore struct {
	*controllableSessionStore
	expiry time.Time
	saves  int
}

func (s *expiryStore) CommitCtx(ctx context.Context, token string, data []byte, expiry time.Time) error {
	s.saves++
	return s.controllableSessionStore.CommitCtx(ctx, token, data, expiry)
}

func (s *expiryStore) FindCtx(ctx context.Context, token string) ([]byte, bool, error) {
	data, found, err := s.controllableSessionStore.FindCtx(ctx, token)
	if found {
		core.MarkSessionLoaded(ctx, token, s.expiry)
	}
	return data, found, err
}

// A request that only reads must not wait for a write, unless the idle expiry has
// moved far enough. The person gets the answer also when that write fails.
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
			store := &expiryStore{controllableSessionStore: h.sessionStore, expiry: time.Now().Add(test.left)}
			h.server.sessions.Store = store

			answer := h.request(t, http.MethodGet, "/api/v1/auth/me", "", cookie)
			if answer.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", answer.Code, answer.Body.String())
			}
			want := 0
			if test.writes {
				want = 1
			}
			if store.saves != want {
				t.Errorf("attempts to save the session = %d, want %d", store.saves, want)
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
	h.server.sessions.Store = &expiryStore{controllableSessionStore: h.sessionStore, expiry: time.Now().Add(time.Minute)}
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

// The database is locked during one request and free again at the next one.
func TestFailedIdleRenewalIsLoggedAndTriedAgain(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.server.sessions.Store = &expiryStore{controllableSessionStore: h.sessionStore, expiry: time.Now().Add(time.Minute)}
	fail := func(err error) {
		h.sessionStore.mu.Lock()
		defer h.sessionStore.mu.Unlock()
		h.sessionStore.commitErr = err
	}

	fail(errors.Join(core.ErrSessionStore, core.ErrDatabaseBusy))
	answer := h.request(t, http.MethodGet, "/api/v1/auth/me", "", cookie)
	if answer.Code != http.StatusOK || len(answer.Header().Values("Set-Cookie")) != 0 {
		t.Fatalf("answer = %d with Set-Cookie %v, want 200 without one", answer.Code, answer.Header().Values("Set-Cookie"))
	}
	for _, want := range []string{
		`"level":"WARN","msg":"renew session idle expiry failed"`, `"route":"/api/v1/auth/me"`,
		`"request_id":"` + answer.Header().Get("X-Request-ID") + `"`, core.ErrDatabaseBusy.Error(),
	} {
		if !strings.Contains(h.logs.String(), want) {
			t.Errorf("the log lacks %s: %s", want, h.logs.String())
		}
	}

	fail(nil)
	if renewed := sessionCookie(t, h.request(t, http.MethodGet, "/api/v1/auth/me", "", cookie)); renewed.Value != cookie.Value {
		t.Error("the next request did not renew the same session")
	}
}

// A renewal is due in each case too, and must not hide that something else was lost.
func TestLostSessionChangeStaysAnError(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.sessionStore.commitErr = core.ErrSessionStore
	changed := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			h.server.sessions.Put(r.Context(), core.SessionAuthenticatedKey, int64(1))
			next(w, r)
		}
	}
	for name, handler := range map[string]http.Handler{
		"buffered": h.server.sessionHandler(changed(h.server.handleMe), true),
		"streamed": h.server.streamingSessionHandler(changed(h.server.handleExportWatches), true),
	} {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			if recovered := capturePanic(func() { handler.ServeHTTP(recorder, exportRouteRequest(cookie)) }); recovered != nil {
				t.Fatalf("panic = %v, want an answer", recovered)
			}
			if recorder.Code != http.StatusInternalServerError || decodeEnvelope(t, recorder).Code != codeInternal {
				t.Errorf("lost change = %d %s, want 500", recorder.Code, recorder.Body.String())
			}
			if event := h.audit.last(t); name == "streamed" && (event.Action != "watch.export" || event.Result != telemetry.AuditFailure) {
				t.Errorf("audit = %+v, want a failed export", event)
			}
		})
	}
}

func TestFailedSignOutStaysAnError(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.sessionStore.deleteErr = core.ErrSessionStore
	if answer := h.request(t, http.MethodPost, "/api/v1/auth/logout", "", cookie); answer.Code != http.StatusInternalServerError {
		t.Errorf("sign-out without a write = %d, want 500", answer.Code)
	}
}
