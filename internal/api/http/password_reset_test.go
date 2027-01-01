package http

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	resetAPIPath     = "/api/v1/password-reset/" + testInviteCode
	resetSpecPath    = "/api/v1/password-reset/{code}"
	resetNewPassword = "Th1s-is-a-unique-password!"
)

func (h authHarness) redeemReset(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	return h.requestWithContentType(t, http.MethodPost, resetAPIPath, body, nil, "application/json")
}

func TestPasswordResetIsPublicAndNeverRepeatsSecrets(t *testing.T) {
	document := loadOpenAPI(t)
	h := newAuthHarness(t, nil)
	preview := h.request(t, http.MethodGet, resetAPIPath, "", nil)
	if preview.Code != http.StatusOK || preview.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("preview = %d %v: %s", preview.Code, preview.Header(), preview.Body.String())
	}
	assertJSONMatchesSchema(t, document, preview.Body.Bytes(), "#/components/schemas/PasswordResetPreview")
	redeemed := h.redeemReset(t, `{"password":"`+resetNewPassword+`"}`)
	if redeemed.Code != http.StatusNoContent || h.people.password != resetNewPassword {
		t.Fatalf("redeem = %d: %s", redeemed.Code, redeemed.Body.String())
	}
	audits := h.personAudits()
	if len(audits) != 1 || audits[0].Actor != "anonymous" || audits[0].Action != auditResetRedeem ||
		audits[0].Resource != peopleAuditResource || audits[0].Result != telemetry.AuditSuccess {
		t.Fatalf("audits = %+v", audits)
	}
	h.people.err = errors.New("upstream said " + resetNewPassword)
	failed := h.redeemReset(t, `{"password":"`+resetNewPassword+`"}`)
	if failed.Code != http.StatusInternalServerError {
		t.Fatalf("failure = %d", failed.Code)
	}
	for name, output := range map[string]string{"log": h.logs.String(), "response": failed.Body.String()} {
		if strings.Contains(output, resetNewPassword) || strings.Contains(output, testInviteCode) {
			t.Errorf("%s contains a secret: %s", name, output)
		}
	}
}

func TestPasswordResetFailuresAreDocumented(t *testing.T) {
	document := loadOpenAPI(t)
	for name, testCase := range map[string]struct {
		body   string
		err    error
		status int
		reason string
	}{
		"dead link": {`{"password":"` + resetNewPassword + `"}`, core.ErrPasswordResetUnavailable, http.StatusNotFound, "unavailable"},
		"promoted since": {
			`{"password":"` + resetNewPassword + `"}`, errors.Join(core.ErrPasswordResetUnavailable, core.ErrMediaUserAdministrator),
			http.StatusNotFound, "administrator",
		},
		"server down": {
			`{"password":"` + resetNewPassword + `"}`, &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "set_user_password"},
			http.StatusBadGateway, "media_server_failure",
		},
		"weak password": {`{"password":"short"}`, nil, http.StatusUnprocessableEntity, "invalid_input"},
		"not JSON":      {`{`, nil, http.StatusUnprocessableEntity, "invalid_input"},
	} {
		h := newAuthHarness(t, nil)
		h.people.err = testCase.err
		response := h.redeemReset(t, testCase.body)
		if response.Code != testCase.status || strings.Contains(response.Body.String(), "administrator") {
			t.Errorf("%s = %d: %s", name, response.Code, response.Body.String())
		}
		assertJSONMatchesSchema(t, document, response.Body.Bytes(), errorSchema)
		assertStatusDocumented(t, document, http.MethodPost, resetSpecPath, response.Code)
		if audits := h.personAudits(); len(audits) != 1 || audits[0].Reason != testCase.reason {
			t.Errorf("%s audits = %+v", name, audits)
		}
	}
}

func TestPasswordResetIsRateLimited(t *testing.T) {
	h := newAuthHarness(t, func(cfg *config.AuthConfig) { cfg.LoginRateBurst = 2 })
	h.people.err = core.ErrPasswordResetUnavailable
	for range 2 {
		if response := h.request(t, http.MethodGet, resetAPIPath, "", nil); response.Code != http.StatusNotFound {
			t.Fatalf("attempt = %d", response.Code)
		}
	}
	limited := h.redeemReset(t, `{"password":"`+resetNewPassword+`"}`)
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") == "" || h.people.password != "" {
		t.Fatalf("limited = %d %v", limited.Code, limited.Header())
	}
	assertStatusDocumented(t, loadOpenAPI(t), http.MethodPost, resetSpecPath, limited.Code)
}

func TestPasswordResetRejectsOverloadAndCrossSitePosts(t *testing.T) {
	h := newAuthHarness(t, func(cfg *config.AuthConfig) { cfg.LoginMaxConcurrent = 1 })
	h.server.resetSlots <- struct{}{}
	if busy := h.redeemReset(t, `{"password":"`+resetNewPassword+`"}`); busy.Code != http.StatusServiceUnavailable {
		t.Fatalf("busy = %d", busy.Code)
	}
	crossSite := crossOriginRequest(h, http.MethodPost, resetAPIPath, `{"password":"`+resetNewPassword+`"}`)
	if crossSite.Code != http.StatusForbidden || h.people.password != "" {
		t.Fatalf("cross-site = %d", crossSite.Code)
	}
}

func TestOneTimeCodesStayOutOfTraces(t *testing.T) {
	for path, traced := range map[string]bool{
		"/api/v1/invite/CODE": false, "/api/v1/password-reset/CODE": false, "/invite/CODE": false, "/reset/CODE": false,
		"/confirm-email/CODE": false, "/Confirm-Email/CODE": false, "/INVITE/CODE": false, "/Reset/CODE": false,
		"//reset/CODE": false, "/reset/CODE/%2e%2e/%2e%2e/foo": false, "/./invite/CODE/../../foo": false, "/api//v1/password-reset/CODE/../..": false,
		"/API/v1/Password-Reset/CODE": false, "/api/v1/Invite/CODE": false,
		"/resets": true, "/requests/movies/949": true,
		"/api/v1/invites": true, "/api/v1/people/servers": true, "/": true,
	} {
		if got := traceGeneralAPIRequest(httptest.NewRequest(http.MethodGet, path, nil)); got != traced {
			t.Errorf("trace %s = %t, want %t", path, got, traced)
		}
	}
}
