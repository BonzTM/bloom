package http

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

func TestSetPersonExpiryDefaultsToDisableAndAudits(t *testing.T) {
	h := newAuthHarness(t, nil)
	status, body := h.sendPerson(t, http.MethodPut, peopleUser+"/expiry", `{"expires_at":"2026-12-01T00:00:00+01:00"}`)
	if status != http.StatusNoContent {
		t.Fatalf("set = %d: %s", status, body)
	}
	want := time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)
	if len(h.people.expires) != 1 || !h.people.expires[0].Equal(want) || h.people.actions[0] != core.MediaUserExpiryDisable {
		t.Fatalf("expiry = %v %v", h.people.expires, h.people.actions)
	}
	if status, body = h.sendPerson(t, http.MethodDelete, peopleUser+"/expiry", ""); status != http.StatusNoContent {
		t.Fatalf("clear = %d: %s", status, body)
	}
	audits := h.personAudits()
	if len(audits) != 2 || audits[0].Action != "media_user.expiry.set" || audits[1].Action != "media_user.expiry.clear" ||
		audits[0].Resource != peopleAuditResource || audits[0].Result != telemetry.AuditSuccess {
		t.Fatalf("audits = %+v", audits)
	}
}

func TestPersonExpiryRefusals(t *testing.T) {
	document := loadOpenAPI(t)
	for name, testCase := range map[string]struct{ body, field string }{
		"missing date":   {`{}`, "expires_at"},
		"past date":      {`{"expires_at":"2020-01-01T00:00:00Z"}`, "expires_at"},
		"too far away":   {`{"expires_at":"2099-01-01T00:00:00Z"}`, "expires_at"},
		"unknown action": {`{"expires_at":"2026-12-01T00:00:00Z","action":"suspend"}`, "action"},
	} {
		h := newAuthHarness(t, nil)
		status, body := h.sendPerson(t, http.MethodPut, peopleUser+"/expiry", testCase.body)
		if status != http.StatusUnprocessableEntity || !strings.Contains(body, `"field":"`+testCase.field+`"`) || len(h.people.refs) != 0 {
			t.Errorf("%s = %d: %s", name, status, body)
		}
	}
	for method, body := range map[string]string{http.MethodPut: `{"expires_at":"2026-12-01T00:00:00Z"}`, http.MethodDelete: ""} {
		h := newAuthHarness(t, nil)
		h.people.err = core.ErrMediaUserExpiryLeased
		status, response := h.sendPerson(t, method, peopleUser+"/expiry", body)
		if status != http.StatusConflict || !strings.Contains(response, codeMediaUserExpiryLeased) {
			t.Errorf("%s under a lease = %d: %s", method, status, response)
		}
		assertJSONMatchesSchema(t, document, []byte(response), errorSchema)
		assertStatusDocumented(t, document, method, peopleSpecUser+"/expiry", status)
		if audits := h.personAudits(); len(audits) != 1 || audits[0].Reason != "expiry_in_progress" {
			t.Errorf("%s audits = %+v", method, audits)
		}
	}
}
