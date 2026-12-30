package http

import (
	"net/http"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const replacementPassword = "another long passphrase"

func TestChangeOwnPasswordEndsOtherSessions(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("mia", "member")
	here, elsewhere := h.login("mia"), h.login("mia")
	wrong := changePasswordRequest{CurrentPassword: "not my password", NewPassword: replacementPassword}
	refused := h.want(h.call(http.MethodPut, "/api/v1/me/password", wrong, here), http.StatusUnprocessableEntity, codeValidationFailed)
	if fields := decodeEnvelope(t, refused).Fields; len(fields) != 1 || fields[0].Field != "current_password" {
		t.Fatalf("fields = %+v", fields)
	}
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, elsewhere), http.StatusOK, "")

	change := changePasswordRequest{CurrentPassword: authorityPassword, NewPassword: replacementPassword}
	recorder := h.want(h.call(http.MethodPut, "/api/v1/me/password", change, here), http.StatusNoContent, "")
	renewed := sessionCookie(t, recorder)
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, renewed), http.StatusOK, "")
	for name, old := range map[string]*http.Cookie{"old token": here, "other browser": elsewhere} {
		if got := h.call(http.MethodGet, "/api/v1/auth/me", nil, old); got.Code != http.StatusUnauthorized {
			t.Fatalf("%s still works: %d", name, got.Code)
		}
	}
	h.want(h.call(http.MethodPost, "/api/v1/auth/login", loginRequest{Username: "mia", Password: authorityPassword}, nil),
		http.StatusUnauthorized, codeLoginRejected)
	h.want(h.call(http.MethodPost, "/api/v1/auth/login", loginRequest{Username: "mia", Password: replacementPassword}, nil), http.StatusOK, "")
	h.findAudit("account.password_change")
	h.assertNoSecrets(authorityPassword, replacementPassword, "not my password")
}

func TestChangeOwnPasswordRules(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.want(h.call(http.MethodPut, "/api/v1/me/password",
		changePasswordRequest{CurrentPassword: authorityPassword, NewPassword: "short"}, owner), http.StatusUnprocessableEntity, codeValidationFailed)
	h.enableMediaSignIn(owner, authorityMember)
	h.media.users["mia"] = core.MediaUser{ID: "user-1", Name: "mia"}
	mia := sessionCookie(t, h.want(h.mediaLogin("mia", authorityPassword), http.StatusOK, ""))
	h.want(h.call(http.MethodPut, "/api/v1/me/password",
		changePasswordRequest{CurrentPassword: authorityPassword, NewPassword: replacementPassword}, mia), http.StatusConflict, codeNoLocalPassword)
	h.want(h.call(http.MethodPut, "/api/v1/me/password", nil, nil), http.StatusUnauthorized, codeUnauthorized)
}

func (h *authorityHarness) ownSessions(cookie *http.Cookie) []ownSessionResponse {
	h.t.Helper()
	recorder := h.want(h.call(http.MethodGet, "/api/v1/me/sessions", nil, cookie), http.StatusOK, "")
	return decodeBody[ownSessionsResponse](h.t, recorder).Items
}

func TestOwnSessionsListAndEnd(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("mia", "member")
	h.addAccount("noah", "member")
	here, elsewhere, stranger := h.login("mia"), h.login("mia"), h.login("noah")
	sessions := h.ownSessions(here)
	if len(sessions) != 2 {
		t.Fatalf("sessions = %+v", sessions)
	}
	index := slices.IndexFunc(sessions, func(session ownSessionResponse) bool { return !session.Current })
	other := sessions[index]
	if !sessions[1-index].Current || other.UserAgent != "Test Browser" || other.StartedAt == nil {
		t.Fatalf("sessions = %+v", sessions)
	}
	h.want(h.call(http.MethodDelete, "/api/v1/me/sessions/"+other.ID, nil, stranger), http.StatusNotFound, codeNotFound)
	h.want(h.call(http.MethodDelete, "/api/v1/me/sessions/bad", nil, here), http.StatusUnprocessableEntity, codeValidationFailed)
	h.want(h.call(http.MethodDelete, "/api/v1/me/sessions/"+other.ID, nil, here), http.StatusNoContent, "")
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, elsewhere), http.StatusUnauthorized, codeUnauthorized)

	third := h.login("mia")
	renewed := sessionCookie(t, h.want(h.call(http.MethodDelete, "/api/v1/me/sessions", nil, here), http.StatusNoContent, ""))
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, third), http.StatusUnauthorized, codeUnauthorized)
	if left := h.ownSessions(renewed); len(left) != 1 || !left[0].Current {
		t.Fatalf("sessions after ending the others = %+v", left)
	}
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, stranger), http.StatusOK, "")
}

// The way out of a refused takeover: sign in to Bloom, prove the media-server
// password once, and use either sign-in from then on.
func TestLinkOwnMediaUserResolvesAUsernameConflict(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.enableMediaSignIn(owner, authorityMember)
	h.media.users["owner"] = core.MediaUser{ID: "user-1", Name: "owner"}
	h.want(h.mediaLogin("owner", authorityPassword), http.StatusConflict, codeAccountConflict)

	path := "/api/v1/me/media-users/" + authorityServerID
	h.want(h.call(http.MethodPut, path, linkOwnMediaUserRequest{Username: "owner", Password: "wrong", CurrentPassword: authorityPassword}, owner), http.StatusUnauthorized, codeLoginRejected)
	linked := decodeBody[adminAccountResponse](t, h.want(
		h.call(http.MethodPut, path, linkOwnMediaUserRequest{Username: "owner", Password: authorityPassword, CurrentPassword: authorityPassword}, owner), http.StatusOK, ""))
	if len(linked.MediaUsers) != 1 || !linked.MediaUsers[0].SignInAuthorized ||
		!slices.Contains(linked.SignInMethods, core.AccountSignInMediaServer) {
		t.Fatalf("linked account = %+v", linked)
	}
	body := decodeBody[currentAccountResponse](t, h.want(h.mediaLogin("owner", authorityPassword), http.StatusOK, ""))
	if body.Account.Username != "owner" || !slices.Contains(body.Roles, "owner") {
		t.Fatalf("media sign-in after linking = %+v", body)
	}
	own := decodeBody[adminAccountResponse](t, h.want(h.call(http.MethodGet, "/api/v1/me/account", nil, owner), http.StatusOK, ""))
	if !own.IsSelf || own.Username != "owner" {
		t.Fatalf("own account = %+v", own)
	}
	h.findAudit("account_media_user.link")
	h.assertNoSecrets(authorityPassword)
}

// A session from before the account column is not listed until its next use, but
// signing out everywhere else must reach it.
func TestEndOtherSessionsReachesUnlistedSessions(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("mia", "member")
	older := h.login("mia")
	if _, err := h.pool.ExecContext(t.Context(), "UPDATE sessions SET account_id = NULL"); err != nil {
		t.Fatalf("age session: %v", err)
	}
	here := h.login("mia")
	if listed := h.ownSessions(here); len(listed) != 1 {
		t.Fatalf("sessions = %+v", listed)
	}
	h.want(h.call(http.MethodDelete, "/api/v1/me/sessions", nil, here), http.StatusNoContent, "")
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, older), http.StatusUnauthorized, codeUnauthorized)
}
