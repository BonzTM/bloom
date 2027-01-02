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

type fakeAlerts struct {
	open []core.Alert
	err  error
}

func (f *fakeAlerts) ListOpenAlerts(context.Context) ([]core.Alert, error) { return f.open, f.err }

func TestOP6ListsOpenAlerts(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	if got := h.request(t, http.MethodGet, "/api/v1/alerts", "", cookie); strings.TrimSpace(got.Body.String()) != `{"items":[]}` {
		t.Errorf("without alerts = %d %s", got.Code, got.Body)
	}
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	h.alerts.open = []core.Alert{{
		ID: "00000000-0000-4000-8000-000000000001", Kind: core.AlertServiceFails, Subject: "download_manager 1", Name: "Films",
		Reason: "unreachable", Since: at, OpenedAt: new(at.Add(10 * time.Minute)), Quiet: true,
	}}
	got := h.request(t, http.MethodGet, "/api/v1/alerts", "", cookie)
	assertJSONMatchesSchema(t, loadOpenAPI(t), got.Body.Bytes(), "#/components/schemas/AlertsResponse")
	const want = `{"items":[{"id":"00000000-0000-4000-8000-000000000001","kind":"service_fails","name":"Films","reason":"unreachable",` +
		`"since":"2027-01-01T12:00:00Z","opened_at":"2027-01-01T12:10:00Z","quiet":true}]}`
	if got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != want {
		t.Errorf("alerts = %d %s", got.Code, got.Body)
	}
	h.alerts.err = errors.New("table is locked")
	if got := h.request(t, http.MethodGet, "/api/v1/alerts", "", cookie); got.Code != http.StatusInternalServerError || strings.Contains(got.Body.String(), "locked") {
		t.Errorf("after a failed read = %d %s", got.Code, got.Body)
	}
}

func TestTheDeliveryLogNamesTheServiceOfAnAlert(t *testing.T) {
	t.Parallel()
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	payload := core.NotificationPayload{AlertID: "00000000-0000-4000-8000-000000000001", Title: "Films"}
	got := notificationDeliveryDTO(core.NotificationDelivery{
		ID: "00000000-0000-4000-8000-000000000002", EventType: core.NotificationEventAlertOpened, Payload: payload,
		Status: core.NotificationSent, NextAttemptAt: at, CreatedAt: at, UpdatedAt: at,
	})
	body, err := json.Marshal(got)
	if err != nil || got.AlertName != "Films" {
		t.Fatalf("alert name = %q, %v", got.AlertName, err)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), body, "#/components/schemas/NotificationDelivery")
	payload = core.NotificationPayload{Title: "A film"}
	if other := notificationDeliveryDTO(core.NotificationDelivery{EventType: core.RequestEventCreated, Payload: payload}); other.AlertName != "" {
		t.Errorf("a request has the alert name %q", other.AlertName)
	}
}
