package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type fakeConnections struct {
	states []core.ConnectionState
	err    error
}

func (f *fakeConnections) States(context.Context) ([]core.ConnectionState, error) {
	return f.states, f.err
}

func connectionState(number string, health core.ConnectionHealth) core.ConnectionState {
	return core.ConnectionState{
		Kind: core.ConnectionDownloadManager, Name: "Radarr " + number, Health: health,
		ID: strings.ReplaceAll("nnnnnnnn-nnnn-4nnn-8nnn-nnnnnnnnnnnn", "n", number),
	}
}

func TestListConnectionsShowsOnlyCountedFailures(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 1, 0, 0, time.UTC)
	first, second := now.Add(-30*time.Second), now.Add(-time.Minute)
	h := newAuthHarness(t, nil)
	h.connections.states = []core.ConnectionState{
		connectionState("1", core.ConnectionHealth{}),
		connectionState("2", core.ConnectionHealth{CheckedAt: now, AnsweredAt: &now}),
		connectionState("3", core.ConnectionHealth{CheckedAt: now, AnsweredAt: &first, FailedSince: &now, Failure: core.ConnectionUnreachable}),
		connectionState("4", core.ConnectionHealth{CheckedAt: now, FailedSince: &now, Failure: core.ConnectionUnreachable}),
		connectionState("5", core.ConnectionHealth{CheckedAt: now, AnsweredAt: &second, FailedSince: &first, Failure: core.ConnectionUnauthorized}),
	}
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	response := h.request(t, http.MethodGet, "/api/v1/connections", "", cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("list = %d %s", response.Code, response.Body)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ConnectionsResponse")
	var body struct{ Items []map[string]string }
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	const at, since = "2026-12-31T12:01:00Z", "2026-12-31T12:00:30Z"
	want := []map[string]string{
		{"status": "unchecked"},
		{"status": "ok", "checked_at": at},
		{"status": "ok", "checked_at": at},
		{"status": "unchecked"},
		{"status": "failed", "checked_at": at, "failed_since": since, "failure": "unauthorized"},
	}
	if len(body.Items) != len(want) {
		t.Fatalf("items = %v, want %d", body.Items, len(want))
	}
	for index, item := range body.Items {
		for _, field := range []string{"status", "checked_at", "failed_since", "failure"} {
			if item[field] != want[index][field] {
				t.Errorf("item %d: %s = %q, want %q", index+1, field, item[field], want[index][field])
			}
		}
	}
}

func TestListConnectionsIsEmptyArrayAndHidesStoreErrors(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	if got := h.request(t, http.MethodGet, "/api/v1/connections", "", cookie); strings.TrimSpace(got.Body.String()) != `{"items":[]}` {
		t.Errorf("without connections = %d %s", got.Code, got.Body)
	}
	h.connections.err = errors.New("table is locked")
	got := h.request(t, http.MethodGet, "/api/v1/connections", "", cookie)
	if got.Code != http.StatusInternalServerError || strings.Contains(got.Body.String(), "locked") {
		t.Errorf("with a broken store = %d %s", got.Code, got.Body)
	}
}

func TestListConnectionsNeedsSettingsPermission(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	if got := h.request(t, http.MethodGet, "/api/v1/connections", "", cookie); got.Code != http.StatusOK {
		t.Fatalf("with admin.settings = %d", got.Code)
	}
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionRequestsApprove, core.PermissionStatsReadAll}
	if got := h.request(t, http.MethodGet, "/api/v1/connections", "", cookie); got.Code != http.StatusForbidden {
		t.Errorf("without admin.settings = %d, want 403", got.Code)
	}
	if got := h.request(t, http.MethodGet, "/api/v1/connections", "", nil); got.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d, want 401", got.Code)
	}
}
