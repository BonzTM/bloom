package http

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const ownLinkPath = "/api/v1/me/media-users/" + authorityServerID

func (h *authorityHarness) linkOwn(cookie *http.Cookie, currentPassword string) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.call(http.MethodPut, ownLinkPath, linkOwnMediaUserRequest{
		Username: "attacker", Password: authorityPassword, CurrentPassword: currentPassword,
	}, cookie)
}

// A stolen session must not become a lasting way to sign in.
func TestLinkOwnMediaUserNeedsMoreThanASession(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.enableMediaSignIn(owner, authorityMember)
	h.media.users["attacker"] = core.MediaUser{ID: "attacker", Name: "attacker"}
	for _, password := range []string{"", "a guess"} {
		h.want(h.linkOwn(owner, password), http.StatusUnprocessableEntity, codeValidationFailed)
	}
	if h.media.calls != 0 {
		t.Fatal("the media server was asked before the holder proved the Bloom password")
	}
	h.want(h.linkOwn(owner, authorityPassword), http.StatusOK, "")
}

func TestLinkOwnMediaUserWithoutPasswordNeedsARecentSignIn(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	const second = "44444444-4444-4444-8444-444444444444"
	h.addServer(second, "Cabin")
	h.enableMediaSignIn(h.login("owner"), authorityMember)
	h.want(h.call(http.MethodPut, "/api/v1/media-servers/"+second+"/sign-in",
		map[string]any{"enabled": true, "match_usernames": false}, h.login("owner")), http.StatusOK, "")
	h.media.users["mia"] = core.MediaUser{ID: "user-1", Name: "mia"}
	h.media.users["attacker"] = core.MediaUser{ID: "attacker", Name: "attacker"}
	mia := sessionCookie(t, h.want(h.mediaLogin("mia", authorityPassword), http.StatusOK, ""))
	link := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		return h.call(http.MethodPut, "/api/v1/me/media-users/"+second,
			linkOwnMediaUserRequest{Username: "attacker", Password: authorityPassword}, cookie)
	}
	h.clock.Advance(recentSignIn + time.Second)
	h.want(link(mia), http.StatusForbidden, codeRecentSignInRequired)
	renewed := sessionCookie(t, h.want(h.call(http.MethodDelete, "/api/v1/me/sessions", nil, mia), http.StatusNoContent, ""))
	h.want(link(renewed), http.StatusForbidden, codeRecentSignInRequired)

	again := sessionCookie(t, h.want(h.mediaLogin("mia", authorityPassword), http.StatusOK, ""))
	h.want(link(again), http.StatusOK, "")
}

func TestUnlinkOwnMediaUserAndPasswordChangeRemoveLinks(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.enableMediaSignIn(owner, authorityMember)
	h.media.users["attacker"] = core.MediaUser{ID: "attacker", Name: "attacker"}
	signedInAsOwner := func() bool {
		recorder := h.want(h.mediaLogin("attacker", authorityPassword), http.StatusOK, "")
		return decodeBody[currentAccountResponse](t, recorder).Account.Username == "owner"
	}
	h.want(h.linkOwn(owner, authorityPassword), http.StatusOK, "")
	if !signedInAsOwner() {
		t.Fatal("seed link does not sign in")
	}
	throughLink := sessionCookie(t, h.mediaLogin("attacker", authorityPassword))
	renewed := sessionCookie(t, h.want(h.call(http.MethodPut, "/api/v1/me/password", changePasswordRequest{
		CurrentPassword: authorityPassword, NewPassword: replacementPassword, UnlinkMediaServerIDs: []string{authorityServerID},
	}, throughLink), http.StatusNoContent, ""))
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, renewed), http.StatusOK, "")
	if signedInAsOwner() {
		t.Fatal("the link survived a password change that removed it")
	}
	owner = sessionCookie(t, h.want(h.call(http.MethodPost, "/api/v1/auth/login",
		loginRequest{Username: "owner", Password: replacementPassword}, nil), http.StatusOK, ""))
	h.want(h.call(http.MethodDelete, ownLinkPath, nil, owner), http.StatusNotFound, codeNotFound)
	h.media.users["den"] = core.MediaUser{ID: "den", Name: "den"}
	h.want(h.call(http.MethodPut, ownLinkPath, linkOwnMediaUserRequest{
		Username: "den", Password: authorityPassword, CurrentPassword: replacementPassword,
	}, owner), http.StatusOK, "")
	h.want(h.call(http.MethodDelete, ownLinkPath, nil, owner), http.StatusNoContent, "")
	h.findAudit("account_media_user.unlink")
}

func TestUnlinkOwnMediaUserKeepsTheOnlySignIn(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	h.enableMediaSignIn(h.login("owner"), authorityMember)
	h.media.users["mia"] = core.MediaUser{ID: "user-1", Name: "mia"}
	mia := sessionCookie(t, h.want(h.mediaLogin("mia", authorityPassword), http.StatusOK, ""))
	h.want(h.call(http.MethodDelete, ownLinkPath, nil, mia), http.StatusConflict, codeLastSignInMethod)
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, mia), http.StatusOK, "")
}

func TestMediaSessionEndsWithItsLinkAndItsMediaUser(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.enableMediaSignIn(owner, authorityMember)
	h.media.users["mia"] = core.MediaUser{ID: "user-1", Name: "mia"}
	h.media.disabled = map[string]bool{}
	signIn := func() (*http.Cookie, string) {
		recorder := h.want(h.mediaLogin("mia", authorityPassword), http.StatusOK, "")
		return sessionCookie(t, recorder), decodeBody[currentAccountResponse](t, recorder).Account.ID
	}
	me := func(cookie *http.Cookie, status int, code string) {
		t.Helper()
		h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, cookie), status, code)
	}
	mia, accountID := signIn()
	me(mia, http.StatusOK, "")

	h.media.disabled["user-1"], h.media.statusErr = true, errors.New("down")
	h.clock.Advance(core.MediaSessionRecheckInterval)
	me(mia, http.StatusOK, "")
	h.media.statusErr = nil
	h.clock.Advance(core.MediaSessionRecheckInterval)
	me(mia, http.StatusUnauthorized, codeUnauthorized)
	me(owner, http.StatusOK, "")

	h.media.disabled["user-1"] = false
	mia, _ = signIn()
	me(mia, http.StatusOK, "")
	h.want(h.call(http.MethodDelete, "/api/v1/accounts/"+accountID+"/media-users/"+authorityServerID, nil, owner), http.StatusNoContent, "")
	me(mia, http.StatusUnauthorized, codeUnauthorized)
	h.want(h.mediaLogin("mia", authorityPassword), http.StatusForbidden, codeMediaUserUnlinked)
}

// The personal routes and the operator's view of one dormant username match.
func TestDormantMatchIsHiddenFromTheHolder(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	bob := h.addAccount("bob", "member")
	owner, session := h.login("owner"), h.login("bob")
	settings := func(match bool) {
		h.want(h.call(http.MethodPut, "/api/v1/media-servers/"+authorityServerID+"/sign-in",
			map[string]any{"enabled": false, "match_usernames": match}, owner), http.StatusOK, "")
	}
	settings(true)
	now := h.clock.Now().UTC().Format("2006-01-02T15:04:05.000000Z")
	if _, err := h.pool.ExecContext(t.Context(), `INSERT INTO account_media_users
        (account_id, media_server_id, media_user_id, username, source, created_at, updated_at)
        VALUES ($1, $2, 'namesake', 'bob', 'match', $3, $3)`, bob.ID, authorityServerID, now); err != nil {
		t.Fatalf("seed match: %v", err)
	}
	for _, match := range []bool{true, false, true} {
		settings(match)
		own := decodeBody[adminAccountResponse](t, h.want(h.call(http.MethodGet, "/api/v1/me/account", nil, session), http.StatusOK, ""))
		links := decodeBody[accountMediaUsersResponse](t, h.want(h.call(http.MethodGet, "/api/v1/me/media-users", nil, session), http.StatusOK, ""))
		if (len(own.MediaUsers) == 1) != match || (len(links.Items) == 1) != match {
			t.Fatalf("matching %v: own links = %+v and %+v", match, own.MediaUsers, links.Items)
		}
		admin := decodeBody[adminAccountResponse](t, h.want(h.call(http.MethodGet, accountPath(bob), nil, owner), http.StatusOK, ""))
		if len(admin.MediaUsers) != 1 || admin.MediaUsers[0].Active != match || admin.MediaUsers[0].SignInAuthorized {
			t.Fatalf("matching %v: operator sees %+v", match, admin.MediaUsers)
		}
	}
}

func TestOperatorAuthorizesAnOlderLink(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	mia := h.addAccount("mia", "member")
	owner := h.login("owner")
	h.enableMediaSignIn(owner, authorityMember)
	h.media.users["mia-tv"] = core.MediaUser{ID: "u1", Name: "mia-tv"}
	now := h.clock.Now().UTC().Format("2006-01-02T15:04:05.000000Z")
	if _, err := h.pool.ExecContext(t.Context(), `INSERT INTO account_media_users
        (account_id, media_server_id, media_user_id, username, source, created_at, updated_at)
        VALUES ($1, $2, 'u1', 'mia-tv', 'admin', $3, $3)`, mia.ID, authorityServerID, now); err != nil {
		t.Fatalf("seed older link: %v", err)
	}
	h.want(h.mediaLogin("mia-tv", authorityPassword), http.StatusConflict, codeAccountConflict)
	account := decodeBody[adminAccountResponse](t, h.call(http.MethodGet, accountPath(mia), nil, owner))
	if !account.MediaUsers[0].Active || account.MediaUsers[0].SignInAuthorized ||
		slices.Contains(account.SignInMethods, core.AccountSignInMediaServer) {
		t.Fatalf("older link = %+v, methods %v", account.MediaUsers, account.SignInMethods)
	}
	link := decodeBody[accountMediaUserResponse](t, h.want(h.call(http.MethodPut, accountPath(mia)+"/media-users/"+authorityServerID,
		setAccountMediaUserRequest{MediaUserID: "u1"}, owner), http.StatusOK, ""))
	if !link.SignInAuthorized {
		t.Fatalf("authorized link = %+v", link)
	}
	h.want(h.mediaLogin("mia-tv", authorityPassword), http.StatusOK, "")
}

// The upstream lookup is slow. A permission that is taken away meanwhile must
// count.
func TestLinkIsAuthorizedAfterTheUpstreamLookup(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	helper, mia := h.addAccount("helper", "owner"), h.addAccount("mia", "member")
	owner, session := h.login("owner"), h.login("helper")
	h.duringLookup = func() {
		h.want(h.call(http.MethodDelete, ownerRolePath(helper), nil, owner), http.StatusNoContent, "")
	}
	h.want(h.call(http.MethodPut, accountPath(mia)+"/media-users/"+authorityServerID,
		setAccountMediaUserRequest{MediaUserID: "u1"}, session), http.StatusForbidden, codeForbidden)
	account := decodeBody[adminAccountResponse](t, h.call(http.MethodGet, accountPath(mia), nil, owner))
	if len(account.MediaUsers) != 0 {
		t.Fatalf("a refused link was stored: %+v", account.MediaUsers)
	}
}
