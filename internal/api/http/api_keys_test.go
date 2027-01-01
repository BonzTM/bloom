package http

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

func byKey(key string) http.Header { return http.Header{"X-Api-Key": {key}} }

func (h *authorityHarness) createKey(cookie *http.Cookie, name, lifetime string) createdAPIKeyResponse {
	h.t.Helper()
	recorder := h.call(http.MethodPost, "/api/v1/me/api-keys", createAPIKeyRequest{Name: name, Lifetime: lifetime}, cookie)
	return decodeBody[createdAPIKeyResponse](h.t, h.want(recorder, http.StatusCreated, ""))
}

func (h *authorityHarness) get(path string, header http.Header) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.callWith(http.MethodGet, path, nil, header)
}

// reasons returns why keys were refused, from the security log.
func (h *authorityHarness) reasons() []string {
	var reasons []string
	for _, event := range h.audit.snapshot() {
		if event.Action == "auth.api_key" {
			reasons = append(reasons, event.Reason)
		}
	}
	return reasons
}

func (h *authorityHarness) lastReason(want string) {
	h.t.Helper()
	if reasons := h.reasons(); len(reasons) == 0 || reasons[len(reasons)-1] != want {
		h.t.Errorf("the security log has %q, want %q at the end", reasons, want)
	}
}

func TestOP8AKeyIsShownOnce(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	created := h.createKey(owner, "Nightly report", "")
	if want := h.clock.Now().AddDate(1, 0, 0); created.APIKey.ExpiresAt == nil || !created.APIKey.ExpiresAt.Equal(want) {
		t.Errorf("the key ends at %v, want %v", created.APIKey.ExpiresAt, want)
	}
	for _, header := range []http.Header{byKey(created.Key), {"Authorization": {"Bearer " + created.Key}}, {"Authorization": {"bearer  " + created.Key}, "X-Api-Key": {created.Key}}} {
		h.want(h.get("/api/v1/accounts", header), http.StatusOK, "")
	}
	list := h.want(h.call(http.MethodGet, "/api/v1/me/api-keys", nil, owner), http.StatusOK, "")
	if body := list.Body.String(); strings.Contains(body, created.Key) || !strings.Contains(body, created.APIKey.ID) {
		t.Errorf("the list is %s", body)
	}
	// A wrong call with the key must not write it down either.
	h.want(h.get("/api/v1/accounts/"+strings.Repeat("0", 8), byKey(created.Key)), http.StatusUnprocessableEntity, codeValidationFailed)
	h.want(h.get("/api/v1/accounts", http.Header{"X-Api-Key": {created.Key, created.Key + "x"}}), http.StatusUnauthorized, codeUnauthorized)
	h.assertNoSecrets(created.Key, strings.TrimPrefix(created.Key, core.APIKeyPrefix))
	if h.inDatabase(created.Key) || !h.inDatabase("Nightly report") {
		t.Error("the database has the key, or the search does not find what is there")
	}
}

// inDatabase looks for a text in every column of every table.
func (h *authorityHarness) inDatabase(text string) bool {
	h.t.Helper()
	tables, err := h.pool.QueryContext(h.t.Context(), `SELECT m.name, c.name FROM sqlite_master AS m, pragma_table_info(m.name) AS c WHERE m.type = 'table'`)
	h.must(err)
	defer func() { h.must(tables.Close()) }()
	var columns [][2]string
	for tables.Next() {
		var column [2]string
		h.must(tables.Scan(&column[0], &column[1]))
		columns = append(columns, column)
	}
	h.must(tables.Err())
	for _, column := range columns {
		var found int
		query := fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE instr(CAST("%s" AS TEXT), ?) > 0`, column[0], column[1])
		h.must(h.pool.QueryRowContext(h.t.Context(), query, text).Scan(&found))
		if found > 0 {
			return true
		}
	}
	return false
}

func TestOP8AKeyEndsWithItsTimeAndItsAccount(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	second := h.addAccount("second", "owner")
	cookie := h.login("second")
	short, endless := h.createKey(cookie, "Short", "30d"), h.createKey(cookie, "Endless", "never")
	if endless.APIKey.ExpiresAt != nil {
		t.Errorf("the endless key ends at %v", endless.APIKey.ExpiresAt)
	}
	h.clock.Advance(30*24*time.Hour - time.Second)
	h.want(h.get("/api/v1/auth/me", byKey(short.Key)), http.StatusOK, "")
	h.clock.Advance(time.Second)
	h.want(h.get("/api/v1/auth/me", byKey(short.Key)), http.StatusUnauthorized, codeUnauthorized)
	h.lastReason("key_expired")

	// The lost role counts for the next call.
	h.want(h.get("/api/v1/roles", byKey(endless.Key)), http.StatusOK, "")
	owner := h.login("owner")
	h.want(h.call(http.MethodDelete, "/api/v1/accounts/"+second.ID+"/roles/"+authorityOwnerRole, nil, owner), http.StatusNoContent, "")
	h.want(h.get("/api/v1/roles", byKey(endless.Key)), http.StatusForbidden, codeForbidden)
	h.want(h.get("/api/v1/auth/me", byKey(endless.Key)), http.StatusOK, "")

	// The role comes back, and so does what the key may do.
	h.want(h.call(http.MethodPut, "/api/v1/accounts/"+second.ID+"/roles/"+authorityOwnerRole, nil, owner), http.StatusNoContent, "")
	h.want(h.get("/api/v1/roles", byKey(endless.Key)), http.StatusOK, "")

	third := h.addAccount("third", "owner")
	last := h.createKey(h.login("third"), "Last", "90d")
	h.want(h.call(http.MethodDelete, "/api/v1/accounts/"+third.ID, nil, owner), http.StatusNoContent, "")
	h.want(h.get("/api/v1/auth/me", byKey(last.Key)), http.StatusUnauthorized, codeUnauthorized)
}

// A key follows its account at each call, as a password does. The clock stands still, so
// an answer that Bloom remembers would show.
func TestOP8AKeyStopsWhileItsAccountIsDisabled(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	second := h.addAccount("second", "owner")
	owner, cookie := h.login("owner"), h.login("second")
	created := h.createKey(cookie, "Kept", "")
	for range 2 {
		h.want(h.get("/api/v1/roles", byKey(created.Key)), http.StatusOK, "")
		h.want(h.call(http.MethodPatch, "/api/v1/accounts/"+second.ID, map[string]bool{"disabled": true}, owner), http.StatusOK, "")
		for _, path := range []string{"/api/v1/auth/me", "/api/v1/roles", "/api/v1/me/api-keys"} {
			h.want(h.get(path, byKey(created.Key)), http.StatusUnauthorized, codeUnauthorized)
			h.lastReason("account_disabled")
		}
		h.want(h.call(http.MethodPatch, "/api/v1/accounts/"+second.ID, map[string]bool{"disabled": false}, owner), http.StatusOK, "")
	}
	h.want(h.get("/api/v1/auth/me", byKey(created.Key)), http.StatusOK, "")
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, cookie), http.StatusUnauthorized, codeUnauthorized) // The session is gone for good.
}

func TestOP8AKeyEndsWithTheMediaUser(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	role := h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{
		Name: "scripts", Permissions: []core.Permission{core.PermissionAPIKeysManageOwn},
	}, owner), http.StatusCreated, "")
	h.enableMediaSignIn(owner, decodeBody[roleResponse](t, role).ID)
	h.media.users["Mia"] = core.MediaUser{ID: "media-mia", Name: "Mia"}
	cookie := sessionCookie(t, h.want(h.mediaLogin("Mia", authorityPassword), http.StatusOK, ""))
	created := h.createKey(cookie, "Report", "")
	h.clock.Advance(2 * time.Minute)
	h.want(h.get("/api/v1/auth/me", byKey(created.Key)), http.StatusOK, "")

	h.media.disabled = map[string]bool{"media-mia": true}
	h.clock.Advance(5 * time.Minute)
	h.want(h.get("/api/v1/auth/me", byKey(created.Key)), http.StatusUnauthorized, codeUnauthorized)
	h.lastReason("media_sign_in_ended")
	h.media.disabled = nil
	h.clock.Advance(5 * time.Minute)
	h.want(h.get("/api/v1/auth/me", byKey(created.Key)), http.StatusOK, "")
	h.want(h.call(http.MethodPut, "/api/v1/media-servers/"+authorityServerID+"/sign-in",
		map[string]any{"enabled": false, "match_usernames": false}, owner), http.StatusOK, "")
	h.want(h.get("/api/v1/auth/me", byKey(created.Key)), http.StatusUnauthorized, codeUnauthorized)
}

// parameters fills each placeholder with an ID that no record has.
var parameters = regexp.MustCompile(`\{\w+\}`)

func TestOP9AKeyCannotChangeHowPeopleSignIn(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	cookie := h.login("owner")
	key := h.createKey(cookie, "Owner", "").Key
	refused := 0
	for _, route := range apiRouteInventory {
		if !route.sessionOnly {
			continue
		}
		refused++
		path := parameters.ReplaceAllString(route.path, authorityServerID)
		if slices.ContainsFunc([]string{"people/", "password-reset/", "invite/", "auth/oidc/"}, func(part string) bool { return strings.HasPrefix(route.path, "/api/v1/"+part) }) {
			continue // The harness has no people, invites, or single sign-on. The access matrix calls them.
		}
		h.want(h.callWith(route.method, path, map[string]any{}, byKey(key)), http.StatusForbidden, codeSessionRequired)
		h.lastReason(codeSessionRequired)
	}
	if refused < 26 {
		t.Errorf("only %d routes need a session", refused)
	}
	h.want(h.get("/api/v1/auth/me", http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}}), http.StatusOK, "")
	h.createKey(cookie, "A session can", "")
}

func TestOP10AKeyHasItsOwnLimit(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	cookie := h.login("owner")
	busy, calm := h.createKey(cookie, "Busy", ""), h.createKey(cookie, "Calm", "")
	passed := 0
	for range 700 {
		recorder := h.get("/api/v1/auth/me", byKey(busy.Key))
		if recorder.Code == http.StatusOK {
			passed++
			continue
		}
		h.want(recorder, http.StatusTooManyRequests, codeRateLimited)
		if retry := recorder.Header().Get("Retry-After"); retry != "60" || passed != 600 {
			t.Fatalf("refused after %d calls for %q seconds, want 600 and 60", passed, retry)
		}
	}
	h.want(h.get("/api/v1/auth/me", byKey(calm.Key)), http.StatusOK, "")
	h.lastReason("rate_limited")
	h.clock.Advance(time.Minute)
	h.want(h.get("/api/v1/auth/me", byKey(busy.Key)), http.StatusOK, "")
}

func TestOP10WrongKeysSlowOnlyThemselves(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	right := h.createKey(h.login("owner"), "Right", "").Key
	codes := map[int]int{}
	for range 40 {
		wrong, _, err := core.NewAPIKeySecret()
		h.must(err)
		recorder := h.get("/api/v1/auth/me", byKey(wrong))
		codes[recorder.Code]++
		if recorder.Code == http.StatusTooManyRequests && recorder.Header().Get("Retry-After") == "" {
			t.Error("429 without Retry-After")
		}
		h.assertNoSecrets(wrong)
	}
	burst := newAuthHarnessConfig(nil).LoginRateBurst
	if codes[http.StatusUnauthorized] != burst || codes[http.StatusTooManyRequests] != 40-burst {
		t.Errorf("answers %v, want %d refusals and then 429", codes, burst)
	}
	h.want(h.get("/api/v1/auth/me", byKey(right)), http.StatusOK, "")
	if h.login("owner") == nil {
		t.Error("wrong keys stop a sign-in")
	}
}

func TestOneKeyDecidesAlone(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	cookie := h.login("owner")
	first, second := h.createKey(cookie, "First", ""), h.createKey(cookie, "Second", "")
	h.want(h.get("/api/v1/auth/me", http.Header{"X-Api-Key": {first.Key}, "Authorization": {"Bearer " + second.Key}}), http.StatusUnauthorized, codeUnauthorized)
	h.lastReason("several_keys")
	session := cookie.Name + "=" + cookie.Value
	h.want(h.call(http.MethodDelete, "/api/v1/me/api-keys/"+first.APIKey.ID, nil, cookie), http.StatusNoContent, "")
	if event := h.findAudit("api_key.revoke"); event.Resource != "api_key:"+first.APIKey.ID || event.Result != telemetry.AuditSuccess {
		t.Errorf("the revocation is logged as %+v", event)
	}
	revoked := byKey(first.Key)
	revoked.Set("Cookie", session)
	recorder := h.want(h.get("/api/v1/auth/me", revoked), http.StatusUnauthorized, codeUnauthorized)
	if recorder.Header().Get("Set-Cookie") != "" {
		t.Error("a key touches the session of the browser")
	}
	h.want(h.get("/api/v1/auth/me", http.Header{"X-Api-Key": {""}, "Cookie": {session}}), http.StatusUnauthorized, codeUnauthorized)

	// A sign-in proxy adds its own token, and a browser goes on with its session.
	for _, foreign := range []string{"Bearer eyJhbGciOi.J9.x", "Basic Ymxvb21fOng=", "Bearer"} {
		h.want(h.get("/api/v1/auth/me", http.Header{"Authorization": {foreign}, "Cookie": {session}}), http.StatusOK, "")
		h.want(h.get("/api/v1/auth/me", http.Header{"Authorization": {foreign}}), http.StatusUnauthorized, codeUnauthorized)
	}
	h.want(h.get("/api/v1/auth/me?api_key="+second.Key, http.Header{}), http.StatusUnauthorized, codeUnauthorized)
	sessions := decodeBody[ownSessionsResponse](t, h.want(h.get("/api/v1/me/sessions", byKey(second.Key)), http.StatusOK, ""))
	if len(sessions.Items) != 1 || sessions.Items[0].Current {
		t.Errorf("a key sees %+v, want one session that is not its own", sessions.Items)
	}
}

func TestOP17KeysOfOthers(t *testing.T) {
	h := newAuthorityHarness(t)
	owner := h.addAccount("owner", "owner")
	cookie := h.login("owner")
	for name, permission := range map[string]core.Permission{"settings": core.PermissionAdminSettings, "manager": core.PermissionUsersManage} {
		h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{Name: name, Permissions: []core.Permission{permission}}, cookie), http.StatusCreated, "")
		h.addAccount(name, name)
	}
	h.addAccount("member", "member")
	key := h.createKey(cookie, "Owner", "").APIKey
	keys := "/api/v1/accounts/" + owner.ID + "/api-keys"
	for name, code := range map[string]string{"member": codeForbidden, "settings": codeForbidden, "manager": codePermissionNotHeld} {
		other := h.login(name)
		h.want(h.call(http.MethodGet, keys, nil, other), http.StatusForbidden, code)
		h.want(h.call(http.MethodDelete, keys+"/"+key.ID, nil, other), http.StatusForbidden, code)
	}
	refusals := 0
	for _, event := range h.audit.snapshot() {
		if event.Result != telemetry.AuditSuccess && (event.Reason == "permission_missing" || event.Reason == codePermissionNotHeld) {
			refusals++
		}
	}
	if refusals != 6 {
		t.Errorf("the security log has %d refusals, want 6", refusals)
	}
	if body := h.want(h.call(http.MethodGet, keys, nil, cookie), http.StatusOK, "").Body.String(); !strings.Contains(body, key.ID) {
		t.Errorf("the owner sees %s", body)
	}
	h.want(h.call(http.MethodDelete, keys+"/"+key.ID, nil, cookie), http.StatusNoContent, "")
	h.want(h.call(http.MethodDelete, keys+"/"+key.ID, nil, cookie), http.StatusNotFound, codeNotFound)
}

func TestCreateAPIKeyRefusesBadInput(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	cookie := h.login("owner")
	for _, body := range []createAPIKeyRequest{{Name: ""}, {Name: " a"}, {Name: strings.Repeat("a", 101)}, {Name: "a", Lifetime: "2y"}} {
		h.want(h.call(http.MethodPost, "/api/v1/me/api-keys", body, cookie), http.StatusUnprocessableEntity, codeValidationFailed)
	}
	for index := range core.MaxAccountAPIKeys {
		h.createKey(cookie, fmt.Sprint("Key ", index), "")
	}
	h.want(h.call(http.MethodPost, "/api/v1/me/api-keys", createAPIKeyRequest{Name: "More"}, cookie), http.StatusConflict, codeAPIKeyLimit)
}
