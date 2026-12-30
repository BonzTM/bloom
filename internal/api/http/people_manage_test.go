package http

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const peopleAuditResource = "media_server:" + peopleServerID + "/media_user:55555555555545558555555555555555"

func (h authHarness) sendPerson(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	contentType := ""
	if body != "" {
		contentType = "application/json"
	}
	response := h.requestWithContentType(t, method, path, body, cookie, contentType)
	return response.Code, response.Body.String()
}

// personAudits returns the events about people, without the sign-in before them.
func (h authHarness) personAudits() []telemetry.AuditEvent {
	h.audit.mu.Lock()
	defer h.audit.mu.Unlock()
	events := slices.Clone(h.audit.events)
	return slices.DeleteFunc(events, func(event telemetry.AuditEvent) bool {
		return !strings.HasPrefix(event.Action, "media_user.")
	})
}

func TestUpdatePersonPassesAPartialChangeAndAuditsEachEffect(t *testing.T) {
	h := newAuthHarness(t, nil)
	status, body := h.sendPerson(t, http.MethodPatch, peopleUser,
		`{"disabled":false,"library_access":{"all":false,"library_ids":["f137a2dd21bbc1b99aa5c0f6bf02a805"]},"max_active_sessions":0}`)
	if status != http.StatusNoContent {
		t.Fatalf("status = %d: %s", status, body)
	}
	if len(h.people.changes) != 1 || h.people.refs[0] != (mediauser.Ref{ServerID: peopleServerID, UserID: peopleUserID}) {
		t.Fatalf("changes = %+v on %+v", h.people.changes, h.people.refs)
	}
	change := h.people.changes[0]
	if change.Disabled == nil || *change.Disabled || change.Libraries == nil || change.Libraries.All ||
		len(change.Libraries.IDs) != 1 || change.Limits.MaxActiveSessions == nil || *change.Limits.MaxActiveSessions != 0 ||
		change.Limits.AllowDownloads != nil || change.Limits.AllowLiveTV != nil || change.Limits.RemoteBitrateLimit != nil {
		t.Fatalf("change = %+v", change)
	}
	actions := make([]string, 0, 3)
	for _, event := range h.personAudits() {
		if event.Actor != h.store.accounts["alice"].ID || event.Resource != peopleAuditResource || event.Result != telemetry.AuditSuccess {
			t.Errorf("audit event = %+v", event)
		}
		actions = append(actions, event.Action)
	}
	if !slices.Equal(actions, []string{"media_user.enable", "media_user.library_access.set", "media_user.limits.set"}) {
		t.Fatalf("audited actions = %v", actions)
	}
}

func TestPersonChangeRefusalsAreAuditedAndDocumented(t *testing.T) {
	document := loadOpenAPI(t)
	for name, testCase := range map[string]struct {
		err         error
		status      int
		code        string
		auditResult telemetry.AuditResult
		auditReason string
	}{
		"administrator": {core.ErrMediaUserAdministrator, http.StatusConflict, codeMediaUserAdministrator, telemetry.AuditDenied, "administrator"},
		"unsupported":   {core.ErrMediaUserManagementUnsupported, http.StatusConflict, codeMediaUserUnsupported, telemetry.AuditFailure, "unsupported"},
		"unconfirmed":   {core.ErrMediaUserRemovalUnconfirmed, http.StatusBadGateway, codeMediaServerFailure, telemetry.AuditFailure, "not_confirmed"},
		"blocked":       {core.ErrMediaUserLibrariesBlocked, http.StatusConflict, codeMediaUserBlocked, telemetry.AuditFailure, "libraries_blocked"},
		"busy":          {core.NewMediaUserBusyError(), http.StatusServiceUnavailable, codeUnavailable, telemetry.AuditFailure, "busy"},
		"gone":          {core.ErrNotFound, http.StatusNotFound, codeNotFound, telemetry.AuditFailure, "not_found"},
		"server down": {
			&core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "set_user_policy"},
			http.StatusBadGateway, codeMediaServerFailure, telemetry.AuditFailure, "media_server_failure",
		},
	} {
		for method, body := range map[string]string{http.MethodPatch: `{"disabled":true}`, http.MethodDelete: ""} {
			t.Run(method+" "+name, func(t *testing.T) {
				h := newAuthHarness(t, nil)
				h.people.err = testCase.err
				status, response := h.sendPerson(t, method, peopleUser, body)
				if status != testCase.status || !strings.Contains(response, `"code":"`+testCase.code+`"`) {
					t.Fatalf("response = %d: %s", status, response)
				}
				assertJSONMatchesSchema(t, document, []byte(response), errorSchema)
				assertStatusDocumented(t, document, method, peopleSpecUser, status)
				audits := h.personAudits()
				if len(audits) != 1 || audits[0].Result != testCase.auditResult || audits[0].Reason != testCase.auditReason {
					t.Fatalf("audit = %+v", audits)
				}
			})
		}
	}
}

func TestUpdatePersonRejectsInvalidBodies(t *testing.T) {
	for name, testCase := range map[string]struct{ path, body, field string }{
		"empty change":     {peopleUser, `{}`, "body"},
		"unknown field":    {peopleUser, `{"administrator":true}`, "body"},
		"not JSON":         {peopleUser, `{`, "body"},
		"all with a list":  {peopleUser, `{"library_access":{"all":true,"library_ids":["a"]}}`, "library_access"},
		"sessions too big": {peopleUser, `{"max_active_sessions":101}`, "max_active_sessions"},
		"tiny bitrate":     {peopleUser, `{"remote_bitrate_limit":8}`, "remote_bitrate_limit"},
		"user id":          {peopleUsers + "/nope", `{"disabled":true}`, "media_user_id"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAuthHarness(t, nil)
			status, body := h.sendPerson(t, http.MethodPatch, testCase.path, testCase.body)
			if status != http.StatusUnprocessableEntity || !strings.Contains(body, `"field":"`+testCase.field+`"`) {
				t.Fatalf("response = %d: %s", status, body)
			}
			if len(h.people.refs) != 0 {
				t.Fatalf("service called with %+v", h.people.refs)
			}
		})
	}
	h := newAuthHarness(t, nil)
	h.people.err = mediauser.ErrUnknownLibrary
	status, body := h.sendPerson(t, http.MethodPatch, peopleUser, `{"library_access":{"all":false,"library_ids":["a"]}}`)
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, `"field":"library_access"`) {
		t.Fatalf("unknown library = %d: %s", status, body)
	}
}
