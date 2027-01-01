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

const (
	ownSignupHelpPath  = "/api/v1/me/signup-help"
	signupHelpPath     = "/api/v1/media-servers/" + authorityServerID + "/signup-help"
	otherHelpServerID  = "33333333-3333-4333-8333-333333333334"
	otherHelpPath      = "/api/v1/media-servers/" + otherHelpServerID + "/signup-help"
	livingRoomHelpText = "Install the *living room* app."
)

type ownHelpItem struct {
	MediaServerID   string `json:"media_server_id"`
	MediaServerName string `json:"media_server_name"`
	MediaServerURL  string `json:"media_server_url"`
	Username        string `json:"username"`
	Text            string `json:"text"`
}

// signupHelpHarness has a help text on each of two servers. Mia is linked to the
// first one, noah to none, and the owner has admin.settings without a link.
func signupHelpHarness(t *testing.T) (h *authorityHarness, owner, mia, noah *http.Cookie) {
	t.Helper()
	h = newAuthorityHarness(t)
	h.addServer(otherHelpServerID, "Cabin")
	h.addAccount("owner", "owner")
	linked := h.addAccount("mia", "member")
	h.addAccount("noah", "member")
	owner, mia, noah = h.login("owner"), h.login("mia"), h.login("noah")
	h.want(h.call(http.MethodPut, "/api/v1/accounts/"+linked.ID+"/media-users/"+authorityServerID,
		setAccountMediaUserRequest{MediaUserID: "media-mia"}, owner), http.StatusOK, "")
	h.want(h.call(http.MethodPut, signupHelpPath, map[string]any{"text": livingRoomHelpText}, owner), http.StatusOK, "")
	h.want(h.call(http.MethodPut, otherHelpPath, map[string]any{"text": "Help for the cabin."}, owner), http.StatusOK, "")
	return h, owner, mia, noah
}

func (h *authorityHarness) ownHelp(cookie *http.Cookie) []ownHelpItem {
	h.t.Helper()
	recorder := h.want(h.call(http.MethodGet, ownSignupHelpPath, nil, cookie), http.StatusOK, "")
	return decodeBody[struct {
		Items []ownHelpItem `json:"items"`
	}](h.t, recorder).Items
}

// AC-10: only an account with a link to the server reads its text, and the answer
// to everyone else is the same whether a text exists or not.
func TestAC10OnlyLinkedAccountsReadSignupHelp(t *testing.T) {
	h, owner, mia, noah := signupHelpHarness(t)
	items := h.ownHelp(mia)
	want := ownHelpItem{
		MediaServerID: authorityServerID, MediaServerName: "Living Room", Username: "name-media-mia", Text: livingRoomHelpText,
	}
	if len(items) != 1 || items[0] != want {
		t.Fatalf("linked account reads %+v, want %+v", items, want)
	}
	if items = h.ownHelp(noah); len(items) != 0 {
		t.Fatalf("account without a link reads %+v", items)
	}
	h.want(h.call(http.MethodGet, ownSignupHelpPath, nil, nil), http.StatusUnauthorized, codeUnauthorized)
	withText := h.want(h.call(http.MethodGet, signupHelpPath, nil, mia), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodPut, signupHelpPath, map[string]any{"text": ""}, owner), http.StatusOK, "")
	without := h.want(h.call(http.MethodGet, signupHelpPath, nil, mia), http.StatusForbidden, codeForbidden)
	if decodeEnvelope(t, withText).Message != decodeEnvelope(t, without).Message {
		t.Fatal("the refusal tells whether a text exists")
	}
	if items = h.ownHelp(mia); len(items) != 0 {
		t.Fatalf("a removed text is still listed: %+v", items)
	}
}

// AC-10: a link that no longer counts gives no help.
func TestAC10RemovedLinkEndsSignupHelp(t *testing.T) {
	h, _, mia, _ := signupHelpHarness(t)
	h.want(h.call(http.MethodDelete, "/api/v1/me/media-users/"+authorityServerID, nil, mia), http.StatusNoContent, "")
	if items := h.ownHelp(mia); len(items) != 0 {
		t.Fatalf("account without its link reads %+v", items)
	}
}

// AC-13: only admin.settings opens or changes the setting.
func TestAC13SignupHelpNeedsAdminSettings(t *testing.T) {
	h, owner, mia, _ := signupHelpHarness(t)
	h.want(h.call(http.MethodGet, signupHelpPath, nil, mia), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodPut, signupHelpPath, map[string]any{"text": "changed"}, mia), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodGet, signupHelpPath, nil, nil), http.StatusUnauthorized, codeUnauthorized)
	h.want(h.call(http.MethodPut, signupHelpPath, map[string]any{"text": "changed"}, nil), http.StatusUnauthorized, codeUnauthorized)
	if text := h.storedHelp(owner); text != livingRoomHelpText {
		t.Fatalf("text after refused changes = %q", text)
	}
	if event := h.findAudit("media_server.signup_help.set"); event.Resource == "" || event.Reason != "updated" {
		t.Fatalf("audit = %+v", event)
	}
	h.assertNoSecrets(livingRoomHelpText)
}

func (h *authorityHarness) storedHelp(cookie *http.Cookie) string {
	h.t.Helper()
	recorder := h.want(h.call(http.MethodGet, signupHelpPath, nil, cookie), http.StatusOK, "")
	return decodeBody[struct {
		Text string `json:"text"`
	}](h.t, recorder).Text
}

func TestSignupHelpIsCheckedOnTheServer(t *testing.T) {
	h, owner, _, _ := signupHelpHarness(t)
	for name, body := range map[string]any{
		"missing": map[string]any{}, "null": map[string]any{"text": nil}, "number": map[string]any{"text": 1},
		"unknown field": map[string]any{"text": "x", "html": true},
		"too long":      map[string]any{"text": strings.Repeat("é", 10_001)},
		"control":       map[string]any{"text": "a\x00b"},
	} {
		recorder := h.call(http.MethodPut, signupHelpPath, body, owner)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d: %s", name, recorder.Code, recorder.Body)
		}
	}
	if text := h.storedHelp(owner); text != livingRoomHelpText {
		t.Fatalf("text after invalid changes = %q", text)
	}
	longest := strings.Repeat("é", 10_000)
	h.want(h.call(http.MethodPut, signupHelpPath, map[string]any{"text": longest}, owner), http.StatusOK, "")
	if text := h.storedHelp(owner); text != longest {
		t.Fatal("the longest text was not stored whole")
	}
	h.want(h.call(http.MethodPut, signupHelpPath, map[string]any{"text": " \r\n a\r\nb \n"}, owner), http.StatusOK, "")
	if text := h.storedHelp(owner); text != "a\nb" {
		t.Fatalf("normalized text = %q", text)
	}
	missing := strings.Replace(signupHelpPath, authorityServerID, "33333333-3333-4333-8333-33333333333f", 1)
	h.want(h.call(http.MethodGet, missing, nil, owner), http.StatusNotFound, codeNotFound)
	h.want(h.call(http.MethodPut, missing, map[string]any{"text": "x"}, owner), http.StatusNotFound, codeNotFound)
}

// The contract must accept every text that the server accepts. The limit counts the
// text after the server trimmed it and gave it one form of line break.
func TestSignupHelpContractAllowsWhatTheServerStores(t *testing.T) {
	h, owner, _, _ := signupHelpHarness(t)
	operation := h.document.validator.Paths.Find("/api/v1/media-servers/{id}/signup-help").Put
	schema := operation.RequestBody.Value.Content.Get("application/json").Schema.Ref
	stored := strings.TrimSuffix(strings.Repeat("a\n", core.MaxSignupHelpCharacters/2), "\n") + "b"
	for name, text := range map[string]string{
		"exact": stored, "line breaks of Windows": strings.ReplaceAll(stored, "\n", "\r\n"),
		"surrounding whitespace": strings.Repeat(" \n", 6_000) + stored + "\t \n", "tab": "a\tb", "removed": "",
	} {
		body, err := json.Marshal(map[string]any{"text": text})
		h.must(err)
		h.want(h.call(http.MethodPut, signupHelpPath, json.RawMessage(body), owner), http.StatusOK, "")
		value, err := decodeContractJSON(body)
		h.must(err)
		if err = validateOpenAPIValue(h.document, schema, value); err != nil {
			t.Errorf("%s: the server accepts a text that the contract refuses: %.120v", name, err)
		}
	}
	for _, rule := range []string{"after", "10,000", "line breaks and tabs", "422"} {
		if !strings.Contains(operation.Description, rule) {
			t.Errorf("the contract does not mention %q", rule)
		}
	}
}

// AC-10: a link alone is not enough. Every route of a person needs a permission.
func TestAC10LinkedAccountWithoutPermissionGetsNoSignupHelp(t *testing.T) {
	h, _, mia, _ := signupHelpHarness(t)
	if items := h.ownHelp(mia); len(items) != 1 {
		t.Fatalf("with a role mia reads %+v, want one text", items)
	}
	if _, err := h.pool.ExecContext(t.Context(), "DELETE FROM account_roles WHERE account_id = (SELECT id FROM accounts WHERE username = 'mia')"); err != nil {
		t.Fatalf("take every role away: %v", err)
	}
	var links int
	h.must(h.pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM account_media_users AS l JOIN accounts AS a ON a.id = l.account_id WHERE a.username = 'mia'").Scan(&links))
	if links != 1 {
		t.Fatalf("mia has %d links, want 1", links)
	}
	recorder := h.want(h.call(http.MethodGet, ownSignupHelpPath, nil, mia), http.StatusForbidden, codeForbidden)
	if strings.Contains(recorder.Body.String(), livingRoomHelpText) {
		t.Fatalf("the refusal holds the text: %s", recorder.Body)
	}
}

type fakeSignupHelp struct {
	text string
	err  error
}

func (f fakeSignupHelp) GetSignupHelp(_ context.Context, id string) (core.SignupHelp, error) {
	if id != authorityServerID {
		return core.SignupHelp{}, core.ErrNotFound
	}
	return core.SignupHelp{MediaServerName: "Living Room", Text: f.text}, f.err
}

func (fakeSignupHelp) SetSignupHelp(context.Context, string, string, time.Time) error { return nil }

// AC-10: a guest gets the text with the answer of a finished signup, and not before.
func TestAC10GuestGetsSignupHelpAfterSignupOnly(t *testing.T) {
	document := loadOpenAPI(t)
	for name, test := range map[string]struct {
		help fakeSignupHelp
		want bool
	}{
		"with a text":    {help: fakeSignupHelp{text: livingRoomHelpText}, want: true},
		"without a text": {},
		// A failed read must not turn a finished signup into an error.
		"read fails": {help: fakeSignupHelp{text: livingRoomHelpText, err: errors.New("database down")}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAuthHarness(t, nil)
			h.server.signupHelp = test.help
			preview := h.requestWithContentType(t, http.MethodGet, "/api/v1/invite/"+testInviteCode, "", nil, "")
			if preview.Code != http.StatusOK || strings.Contains(preview.Body.String(), "help") {
				t.Fatalf("preview = %d %s", preview.Code, preview.Body)
			}
			recorder := h.requestWithContentType(t, http.MethodPost, "/api/v1/invite/"+testInviteCode+"/accept",
				`{"username":"new-user","password":"Th1s-is-a-unique-password!"}`, nil, "application/json")
			if recorder.Code != http.StatusCreated {
				t.Fatalf("accept = %d %s", recorder.Code, recorder.Body)
			}
			assertJSONMatchesSchema(t, document, recorder.Body.Bytes(), "#/components/schemas/AcceptInviteResponse")
			offered := strings.Contains(recorder.Body.String(), `"signup_help":"`+livingRoomHelpText+`"`)
			if offered != test.want || !test.want && strings.Contains(recorder.Body.String(), "signup_help") {
				t.Fatalf("accept = %s, want help %t", recorder.Body, test.want)
			}
		})
	}
}
