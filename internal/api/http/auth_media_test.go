package http

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

func TestMediaServerSignInCreatesAccountAndAuditsWithoutSecrets(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	h.media.users["Mia Wong"] = core.MediaUser{ID: "user-1", Name: "Mia Wong"}
	h.want(h.mediaLogin("Mia Wong", authorityPassword), http.StatusNotFound, codeNotFound)
	if h.media.calls != 0 {
		t.Fatal("a password was sent to a server that does not offer sign-in")
	}
	h.enableMediaSignIn(h.login("owner"), authorityMember)

	providers := decodeBody[authProviderResponse](t, h.call(http.MethodGet, "/api/v1/auth/providers", nil, nil))
	want := authProvider{ID: "media_server", DisplayName: "Living Room", MediaServerID: authorityServerID}
	if !slices.Contains(providers.Providers, want) {
		t.Fatalf("providers = %+v", providers)
	}
	h.audit.reset()
	recorder := h.want(h.mediaLogin("Mia Wong", authorityPassword), http.StatusOK, "")
	body := decodeBody[currentAccountResponse](t, recorder)
	if !strings.HasPrefix(body.Account.Username, "mia-wong-") || !slices.Equal(body.Roles, []string{"member"}) ||
		slices.Contains(body.Permissions, core.PermissionAdminSettings) {
		t.Fatalf("signed-in account = %+v", body)
	}
	cookie := sessionCookie(t, recorder)
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, cookie), http.StatusOK, "")
	links := decodeBody[accountMediaUsersResponse](t, h.call(http.MethodGet, "/api/v1/me/media-users", nil, cookie))
	if len(links.Items) != 1 || links.Items[0].MediaUserID != "user-1" || !links.Items[0].SignInAuthorized || !links.Items[0].Active {
		t.Fatalf("own media users = %+v", links)
	}
	login := h.findAudit("auth.login")
	if login.Provider != telemetry.AuditProviderMediaServer || login.Actor != body.Account.ID {
		t.Fatalf("login audit = %+v", login)
	}
	if role := h.findAudit(telemetry.AuditActionRoleAssign); role.Role != "member" {
		t.Fatalf("role audit = %+v", role)
	}
	h.findAudit("account.create")
	h.assertNoSecrets(authorityPassword, "Mia Wong")
}

func TestMediaServerSignInRegeneratesTheSession(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.enableMediaSignIn(owner, authorityMember)
	h.media.users["mia"] = core.MediaUser{ID: "user-1", Name: "mia"}
	recorder := h.call(http.MethodPost, "/api/v1/auth/media-servers/"+authorityServerID+"/login",
		loginRequest{Username: "mia", Password: authorityPassword}, owner)
	replacement := sessionCookie(t, h.want(recorder, http.StatusOK, ""))
	if replacement.Value == owner.Value {
		t.Fatal("sign-in kept the inbound session token")
	}
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, owner), http.StatusUnauthorized, codeUnauthorized)
}

func TestMediaServerSignInFailuresAreDistinct(t *testing.T) {
	h := newAuthorityHarness(t)
	owner := h.addAccount("owner", "owner")
	h.enableMediaSignIn(h.login("owner"), "")
	h.media.users["owner"] = core.MediaUser{ID: "attacker", Name: "owner"}
	h.media.users["mia"] = core.MediaUser{ID: "user-1", Name: "mia"}

	h.want(h.mediaLogin("mia", "wrong password"), http.StatusUnauthorized, codeLoginRejected)
	takeover := h.want(h.mediaLogin("owner", authorityPassword), http.StatusConflict, codeAccountConflict)
	if len(takeover.Result().Cookies()) != 0 || strings.Contains(takeover.Body.String(), owner.ID) {
		t.Fatalf("refused takeover leaked a session or account: %s", takeover.Body)
	}
	h.want(h.mediaLogin("mia", authorityPassword), http.StatusForbidden, codeProvisioningDisabled)

	h.media.err = &core.CredentialFailure{Reason: core.CredentialDisabled}
	h.want(h.mediaLogin("mia", authorityPassword), http.StatusUnauthorized, codeLoginRejected)
	h.media.err = &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "verify_password", Retryable: true}
	down := h.want(h.mediaLogin("mia", authorityPassword), http.StatusBadGateway, codeMediaServerFailure)
	if decodeEnvelope(t, down).Reason != reasonUnreachable || down.Header().Get("Retry-After") == "" {
		t.Fatalf("unreachable server = %s", down.Body)
	}
	reasons := make([]string, 0, 8)
	for _, event := range h.audit.snapshot() {
		if event.Action == "auth.login" && event.Provider == telemetry.AuditProviderMediaServer {
			reasons = append(reasons, event.Reason)
			if event.Actor != "anonymous" || !strings.HasPrefix(event.SubjectID, "username:") {
				t.Errorf("failure audit = %+v", event)
			}
		}
	}
	if want := []string{"bad_password", codeAccountConflict, codeProvisioningDisabled, "disabled", "provider_unavailable"}; !slices.Equal(reasons, want) {
		t.Fatalf("audit reasons = %v, want %v", reasons, want)
	}
	h.assertNoSecrets(authorityPassword, "wrong password")
}

func TestMediaServerSignInIsRateLimited(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	h.enableMediaSignIn(h.login("owner"), authorityMember)
	for range 19 { // The owner's sign-in used one of the 20 tokens of this address.
		h.want(h.mediaLogin("mia", "wrong password"), http.StatusUnauthorized, codeLoginRejected)
	}
	calls := h.media.calls
	limited := h.want(h.mediaLogin("mia", "wrong password"), http.StatusTooManyRequests, codeRateLimited)
	if limited.Header().Get("Retry-After") == "" || h.media.calls != calls {
		t.Fatal("a limited attempt reached the media server or has no Retry-After")
	}
}

func TestMediaServerSignInSettingsRules(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	h.addAccount("member", "member")
	owner, member := h.login("owner"), h.login("member")
	path := "/api/v1/media-servers/" + authorityServerID + "/sign-in"
	h.want(h.call(http.MethodGet, path, nil, member), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodPut, path, map[string]any{"enabled": true, "match_usernames": false}, member), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodPut, path, map[string]any{}, owner), http.StatusUnprocessableEntity, codeValidationFailed)
	h.want(h.call(http.MethodPut, path, map[string]any{"enabled": true, "match_usernames": false, "default_role_id": authorityServerID}, owner),
		http.StatusUnprocessableEntity, codeValidationFailed)
	settings := decodeBody[mediaServerSignInResponse](t, h.want(h.call(http.MethodGet, path, nil, owner), http.StatusOK, ""))
	if settings.Enabled || len(settings.AvailableRoles) != 2 {
		t.Fatalf("default settings = %+v", settings)
	}
	h.enableMediaSignIn(owner, authorityMember)
	if event := h.findAudit("media_server.sign_in.set"); event.Reason != "enabled" || event.Role != "member" {
		t.Fatalf("settings audit = %+v", event)
	}
}
