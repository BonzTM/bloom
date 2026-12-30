package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type fakeSessionController struct {
	err      error
	stopped  []core.PlaybackSessionTarget
	messages []string
}

func (f *fakeSessionController) StopSession(_ context.Context, _ string, target core.PlaybackSessionTarget) error {
	f.stopped = append(f.stopped, target)
	return f.err
}

func (f *fakeSessionController) MessageSession(_ context.Context, _ string, _ core.PlaybackSessionTarget, text string) error {
	f.messages = append(f.messages, text)
	return f.err
}

func sessionControlHarness(t *testing.T, state core.WatchState) (authHarness, *fakeSessionController, string, *http.Cookie) {
	t.Helper()
	h := newAuthHarness(t, nil)
	controller := &fakeSessionController{}
	h.server.sessionController = controller
	watch := playbackHTTPWatch(h.clock.Now(), state)
	watch.ServerSessionID = "session-1"
	h.playback.watches = []core.PlaybackWatch{watch}
	return h, controller, "/api/v1/playback/watches/" + watch.ID, sessionCookie(t, h.login(t, "alice", "secret-password"))
}

func errorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v: %s", err, recorder.Body.String())
	}
	return body.Code
}

func TestStopWatchSendsOneAuditedCommand(t *testing.T) {
	h, controller, path, cookie := sessionControlHarness(t, core.WatchPlaying)
	recorder := h.request(t, http.MethodPost, path+"/stop", "", cookie)
	if recorder.Code != http.StatusNoContent || len(controller.stopped) != 1 ||
		controller.stopped[0].SessionID != "session-1" {
		t.Fatalf("stop = %d %s, sent %+v", recorder.Code, recorder.Body.String(), controller.stopped)
	}
	event := h.audit.last(t)
	if event.Action != "playback.session.stop" || event.Result != telemetry.AuditSuccess ||
		!strings.HasPrefix(event.Resource, "watch:") || event.Actor == "" {
		t.Fatalf("audit = %+v", event)
	}
}

func TestStopWatchReportsWhyNothingWasStopped(t *testing.T) {
	tests := []struct {
		name  string
		state core.WatchState
		err   error
		code  string
		sent  int
	}{
		{"watch already finished", core.WatchStopped, nil, codeSessionEnded, 0},
		{"session ended upstream", core.WatchPlaying, core.ErrPlaybackSessionEnded, codeSessionEnded, 1},
		{"player refuses control", core.WatchPaused, core.ErrPlaybackSessionNotControllable, codeSessionNotControllable, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h, controller, path, cookie := sessionControlHarness(t, test.state)
			controller.err = test.err
			recorder := h.request(t, http.MethodPost, path+"/stop", "", cookie)
			if recorder.Code != http.StatusConflict || errorCode(t, recorder) != test.code || len(controller.stopped) != test.sent {
				t.Fatalf("stop = %d %s, sent %d", recorder.Code, recorder.Body.String(), len(controller.stopped))
			}
			if event := h.audit.last(t); event.Result != telemetry.AuditFailure || event.Reason != test.code {
				t.Fatalf("audit = %+v", event)
			}
		})
	}
}

func TestMessageWatchValidatesAndNeverAuditsTheText(t *testing.T) {
	h, controller, path, cookie := sessionControlHarness(t, core.WatchPlaying)
	for _, body := range []string{`{"text":""}`, `{"text":"a\nb"}`, `{"text":"` + strings.Repeat("x", 501) + `"}`, `{`} {
		recorder := h.requestWithContentType(t, http.MethodPost, path+"/message", body, cookie, "application/json")
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("message %q = %d, want 422", body, recorder.Code)
		}
	}
	if len(controller.messages) != 0 {
		t.Fatalf("invalid messages were sent: %q", controller.messages)
	}
	recorder := h.requestWithContentType(t, http.MethodPost, path+"/message", `{"text":"dinner is ready"}`, cookie, "application/json")
	if recorder.Code != http.StatusNoContent || len(controller.messages) != 1 {
		t.Fatalf("message = %d %s", recorder.Code, recorder.Body.String())
	}
	encoded, err := json.Marshal(h.audit.last(t))
	if err != nil || strings.Contains(string(encoded), "dinner") {
		t.Fatalf("audit leaks the message: %s, %v", encoded, err)
	}
}

func TestSessionControlNeedsAdminSettings(t *testing.T) {
	h, controller, path, cookie := sessionControlHarness(t, core.WatchPlaying)
	h.authorization.mu.Lock()
	h.authorization.permissions["11111111-1111-4111-8111-111111111111"] = []core.Permission{core.PermissionStatsReadAll}
	h.authorization.mu.Unlock()
	for _, action := range []string{"/stop", "/message"} {
		recorder := h.requestWithContentType(t, http.MethodPost, path+action, `{"text":"hi"}`, cookie, "application/json")
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s with stats.read.all = %d, want 403", action, recorder.Code)
		}
	}
	if len(controller.stopped)+len(controller.messages) != 0 {
		t.Fatal("a command was sent without permission")
	}
}
