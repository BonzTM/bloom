package http

import (
	"net/http"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// The owner reacts while a request from another browser waits for the media
// server. The request must not leave a way in behind.
func TestLinkIsRefusedWhenItsSessionEndsMeanwhile(t *testing.T) {
	const link = "/api/v1/me/media-users/" + authorityServerID
	for name, react := range map[string]func(*authorityHarness, *http.Cookie){
		"password change": func(h *authorityHarness, owner *http.Cookie) {
			h.want(h.call(http.MethodPut, "/api/v1/me/password",
				changePasswordRequest{CurrentPassword: authorityPassword, NewPassword: replacementPassword}, owner), http.StatusNoContent, "")
		},
		"sign out everywhere else": func(h *authorityHarness, owner *http.Cookie) {
			h.want(h.call(http.MethodDelete, "/api/v1/me/sessions", nil, owner), http.StatusNoContent, "")
		},
		"sign out that browser": func(h *authorityHarness, owner *http.Cookie) {
			for _, session := range h.ownSessions(owner) {
				if !session.Current {
					h.want(h.call(http.MethodDelete, "/api/v1/me/sessions/"+session.ID, nil, owner), http.StatusNoContent, "")
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAuthorityHarness(t)
			h.addAccount("owner", "owner")
			h.enableMediaSignIn(h.login("owner"), authorityMember)
			mia := h.addAccount("mia", "member")
			intruder, owner := h.login("mia"), h.login("mia")
			h.media.users["intruder"] = core.MediaUser{ID: "u9", Name: "intruder"}
			h.media.during = func() {
				h.media.during = nil
				react(h, owner)
			}
			h.want(h.call(http.MethodPut, link, linkOwnMediaUserRequest{
				Username: "intruder", Password: authorityPassword, CurrentPassword: authorityPassword,
			}, intruder), http.StatusUnauthorized, codeUnauthorized)
			var links int
			if err := h.pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM account_media_users WHERE account_id = $1", mia.ID).Scan(&links); err != nil || links != 0 {
				t.Fatalf("%d links left behind, %v", links, err)
			}
		})
	}
}

func TestOperatorLinkIsRefusedAfterSigningOut(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	mia := h.addAccount("mia", "member")
	session, elsewhere := h.login("owner"), h.login("owner")
	h.duringLookup = func() {
		h.want(h.call(http.MethodDelete, "/api/v1/me/sessions", nil, elsewhere), http.StatusNoContent, "")
	}
	h.want(h.call(http.MethodPut, accountPath(mia)+"/media-users/"+authorityServerID,
		setAccountMediaUserRequest{MediaUserID: "u1"}, session), http.StatusUnauthorized, codeUnauthorized)
}
