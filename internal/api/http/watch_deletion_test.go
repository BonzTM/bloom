package http

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type fakeWatchDeleter struct {
	result core.WatchDeletionResult
	err    error
	calls  [][]string
}

func (f *fakeWatchDeleter) Delete(_ context.Context, ids []string) (core.WatchDeletionResult, error) {
	f.calls = append(f.calls, ids)
	return f.result, f.err
}

const (
	deletePath = "/api/v1/playback/watches/delete"
	watchOne   = "66666666-6666-4666-8666-666666666661"
	watchTwo   = "66666666-6666-4666-8666-666666666662"
)

func TestDeleteWatchesReportsAndAuditsEachRow(t *testing.T) {
	h := newAuthHarness(t, nil)
	deleter := &fakeWatchDeleter{result: core.WatchDeletionResult{
		Deleted: []core.DeletedWatch{{ID: watchOne, MediaServerID: playbackTestServerID}}, Active: []string{watchTwo},
	}}
	h.server.watchDeleter = deleter
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	recorder := h.requestWithContentType(t, http.MethodPost, deletePath,
		`{"watch_ids":["`+watchOne+`","`+watchTwo+`"]}`, cookie, "application/json")
	var response deleteWatchesResponse
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &response) != nil {
		t.Fatalf("delete = %d: %s", recorder.Code, recorder.Body.String())
	}
	if !slices.Equal(response.Deleted, []string{watchOne}) || !slices.Equal(response.StillActive, []string{watchTwo}) ||
		response.NotFound == nil {
		t.Fatalf("response = %s", recorder.Body.String())
	}
	event := h.audit.last(t)
	if event.Action != "playback.watch.delete" || event.Resource != "watch:"+watchOne || event.Result != telemetry.AuditSuccess {
		t.Fatalf("audit = %+v", event)
	}
}

func TestDeleteWatchesRejectsBadRequestsAndReaders(t *testing.T) {
	h := newAuthHarness(t, nil)
	deleter := &fakeWatchDeleter{}
	h.server.watchDeleter = deleter
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	many := `{"watch_ids":["` + strings.Repeat(watchOne+`","`, 100) + watchOne + `"]}`
	for _, body := range []string{`{}`, `{"watch_ids":[]}`, `{"watch_ids":["x"]}`, `{"watch_ids":["` + watchOne + `","` + watchOne + `"]}`, many} {
		recorder := h.requestWithContentType(t, http.MethodPost, deletePath, body, cookie, "application/json")
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("delete %.60s = %d, want 422", body, recorder.Code)
		}
	}
	h.authorization.mu.Lock()
	h.authorization.permissions["11111111-1111-4111-8111-111111111111"] = []core.Permission{core.PermissionStatsReadAll}
	h.authorization.mu.Unlock()
	recorder := h.requestWithContentType(t, http.MethodPost, deletePath, `{"watch_ids":["`+watchOne+`"]}`, cookie, "application/json")
	if recorder.Code != http.StatusForbidden || len(deleter.calls) != 0 {
		t.Fatalf("reader delete = %d with %d calls, want 403 and none", recorder.Code, len(deleter.calls))
	}
}

func TestDeleteWatchesAuditsAFailure(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.server.watchDeleter = &fakeWatchDeleter{err: core.ErrPlaybackStore}
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	recorder := h.requestWithContentType(t, http.MethodPost, deletePath, `{"watch_ids":["`+watchOne+`"]}`, cookie, "application/json")
	if event := h.audit.last(t); recorder.Code != http.StatusInternalServerError || event.Result != telemetry.AuditFailure {
		t.Fatalf("failed delete = %d, audit %+v", recorder.Code, event)
	}
}
