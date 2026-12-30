package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
)

const (
	peopleServerID = "33333333-3333-4333-8333-333333333333"
	peopleUserID   = "55555555-5555-4555-8555-555555555555"
	peopleUsers    = "/api/v1/people/servers/" + peopleServerID + "/users"
)

type fakePeople struct {
	servers   []mediauser.Server
	person    mediauser.Person
	err       error
	refs      []mediauser.Ref
	changes   []core.MediaUserPolicyChange
	expires   []time.Time
	actions   []core.MediaUserExpiryAction
	password  string
	createdBy string
}

func newFakePeople() *fakePeople {
	seen := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	return &fakePeople{
		servers: []mediauser.Server{{ID: peopleServerID, Name: "Home", ManageUsers: true, SetPassword: true}},
		person: mediauser.Person{
			User: core.ManagedMediaUser{
				ID: peopleUserID, Name: "sam", LastSeenAt: &seen, AllowDownloads: true,
				Libraries: core.MediaUserLibraryAccess{IDs: []string{"f137a2dd21bbc1b99aa5c0f6bf02a805"}}, MaxActiveSessions: 2,
				BlockedLibraryIDs: []string{"a656b907eb3a73532e40e44b968d0225"},
			},
			Account: &core.MediaServerAccountLink{AccountID: "11111111-1111-4111-8111-111111111111", Username: "alice", MediaUserID: peopleUserID},
			Expiry: &core.MediaUserExpiry{
				ExpiresAt: seen.AddDate(1, 0, 0), Action: core.MediaUserExpiryDisable,
				State: core.MediaUserExpiryScheduled, LastError: "media server get_user: unavailable",
			},
		},
	}
}

func (f *fakePeople) ListServers(context.Context, string, int) ([]mediauser.Server, error) {
	return f.servers, f.err
}

func (f *fakePeople) Libraries(context.Context, string) ([]core.Library, error) {
	return []core.Library{{ID: "f137a2dd21bbc1b99aa5c0f6bf02a805", Name: "Movies"}}, f.err
}

func (f *fakePeople) List(context.Context, string) (mediauser.People, error) {
	return mediauser.People{Items: []mediauser.Person{f.person}, Skipped: 1}, f.err
}

func (f *fakePeople) Update(_ context.Context, _ string, ref mediauser.Ref, change core.MediaUserPolicyChange) error {
	f.refs, f.changes = append(f.refs, ref), append(f.changes, change)
	return f.err
}

func (f *fakePeople) Delete(_ context.Context, _ string, ref mediauser.Ref) error {
	f.refs = append(f.refs, ref)
	return f.err
}

func (f *fakePeople) SetExpiry(_ context.Context, _ string, ref mediauser.Ref, at time.Time, action core.MediaUserExpiryAction) error {
	f.refs, f.expires, f.actions = append(f.refs, ref), append(f.expires, at), append(f.actions, action)
	return f.err
}

func (f *fakePeople) ClearExpiry(_ context.Context, ref mediauser.Ref) error {
	f.refs = append(f.refs, ref)
	return f.err
}

func (f *fakePeople) CreatePasswordReset(_ context.Context, ref mediauser.Ref, operator core.SessionProof) (mediauser.CreatedReset, error) {
	f.refs, f.createdBy = append(f.refs, ref), operator.AccountID
	return mediauser.CreatedReset{Code: testInviteCode, ExpiresAt: *f.person.User.LastSeenAt}, f.err
}

func (f *fakePeople) PreviewPasswordReset(context.Context, string) (mediauser.ResetPreview, error) {
	return mediauser.ResetPreview{ServerName: "Home", ServerURL: "https://watch.example.test", Username: "sam"}, f.err
}

func (f *fakePeople) RedeemPasswordReset(_ context.Context, _, password string) (mediauser.Ref, error) {
	f.password = password
	return mediauser.Ref{ServerID: peopleServerID, UserID: peopleUserID}, f.err
}

func (h authHarness) setPermissions(username string, permissions ...core.Permission) {
	h.authorization.mu.Lock()
	defer h.authorization.mu.Unlock()
	h.authorization.permissions[h.store.accounts[username].ID] = permissions
}

type peopleRoute struct {
	method, path, specPath, body, schema string
	status                               int
}

const (
	peopleUser      = peopleUsers + "/" + peopleUserID
	peopleSpecUsers = "/api/v1/people/servers/{media_server_id}/users"
	peopleSpecUser  = peopleSpecUsers + "/{media_user_id}"
)

func peopleRoutes() []peopleRoute {
	return []peopleRoute{
		{http.MethodGet, "/api/v1/people/servers", "/api/v1/people/servers", "", "PeopleServersResponse", http.StatusOK},
		{
			http.MethodGet, "/api/v1/people/servers/" + peopleServerID + "/libraries",
			"/api/v1/people/servers/{media_server_id}/libraries", "", "LibraryChoicesResponse", http.StatusOK,
		},
		{http.MethodGet, peopleUsers, peopleSpecUsers, "", "PeopleResponse", http.StatusOK},
		{http.MethodPatch, peopleUser, peopleSpecUser, `{"disabled":true}`, "", http.StatusNoContent},
		{http.MethodDelete, peopleUser, peopleSpecUser, "", "", http.StatusNoContent},
		{http.MethodPut, peopleUser + "/expiry", peopleSpecUser + "/expiry", `{"expires_at":"2026-12-01T00:00:00Z"}`, "", http.StatusNoContent},
		{http.MethodDelete, peopleUser + "/expiry", peopleSpecUser + "/expiry", "", "", http.StatusNoContent},
		{http.MethodPost, peopleUser + "/password-reset", peopleSpecUser + "/password-reset", "", "PasswordResetLink", http.StatusCreated},
	}
}

func (r peopleRoute) send(t *testing.T, h authHarness, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	contentType := ""
	if r.body != "" {
		contentType = "application/json"
	}
	return h.requestWithContentType(t, r.method, r.path, r.body, cookie, contentType)
}

func TestPeopleRoutesMatchOpenAPIAndNeedOnlyUsersManage(t *testing.T) {
	document := loadOpenAPI(t)
	for _, route := range peopleRoutes() {
		t.Run(route.method+" "+route.specPath, func(t *testing.T) {
			h := newAuthHarness(t, nil)
			h.setPermissions("alice", core.PermissionUsersManage)
			cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
			response := route.send(t, h, cookie)
			assertStatusDocumented(t, document, route.method, route.specPath, route.status)
			if response.Code != route.status {
				t.Fatalf("status = %d: %s", response.Code, response.Body.String())
			}
			if route.schema != "" {
				assertJSONMatchesSchema(t, document, response.Body.Bytes(), "#/components/schemas/"+route.schema)
			}
			if anonymous := route.send(t, h, nil); anonymous.Code != http.StatusUnauthorized {
				t.Fatalf("anonymous status = %d", anonymous.Code)
			}
			h.setPermissions("alice", core.PermissionUsersInvite, core.PermissionUsersRead, core.PermissionStatsReadAll)
			if denied := route.send(t, h, cookie); denied.Code != http.StatusForbidden {
				t.Fatalf("status without users.manage = %d", denied.Code)
			}
		})
	}
}

func TestPeopleErrorsAreDocumented(t *testing.T) {
	document := loadOpenAPI(t)
	for name, testCase := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"unreachable":   {&core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "list_users"}, http.StatusBadGateway, codeMediaServerFailure},
		"saturated":     {&core.MediaServerError{Kind: core.MediaServerSaturated, Operation: "list_users", Retryable: true}, http.StatusServiceUnavailable, codeUnavailable},
		"unsupported":   {core.ErrMediaUserManagementUnsupported, http.StatusConflict, codeMediaUserUnsupported},
		"missing":       {core.ErrNotFound, http.StatusNotFound, codeNotFound},
		"store failure": {errors.New("disk"), http.StatusInternalServerError, codeInternal},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAuthHarness(t, nil)
			h.people.err = testCase.err
			cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
			response := h.request(t, http.MethodGet, peopleUsers, "", cookie)
			if response.Code != testCase.status || !strings.Contains(response.Body.String(), `"code":"`+testCase.code+`"`) {
				t.Fatalf("response = %d: %s", response.Code, response.Body.String())
			}
			assertJSONMatchesSchema(t, document, response.Body.Bytes(), errorSchema)
			assertStatusDocumented(t, document, http.MethodGet, peopleSpecUsers, response.Code)
		})
	}
}

func assertStatusDocumented(t *testing.T, document openAPIDocument, method, specPath string, status int) {
	t.Helper()
	operation := document.validator.Paths.Value(specPath).GetOperation(method)
	if operation == nil || operation.Responses.Status(status) == nil {
		t.Fatalf("%s %s does not document %d", method, specPath, status)
	}
}

func TestPeopleServersPageThroughOpaqueCursor(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.people.servers = append(h.people.servers, mediauser.Server{ID: peopleUserID, Name: "Other"})
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	response := h.request(t, http.MethodGet, "/api/v1/people/servers?page_size=1", "", cookie)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "Other") ||
		!strings.Contains(response.Body.String(), `"next_cursor":"aG9tZQ"`) {
		t.Fatalf("first page = %d: %s", response.Code, response.Body.String())
	}
	if invalid := h.request(t, http.MethodGet, "/api/v1/people/servers?page_size=0", "", cookie); invalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid page size = %d", invalid.Code)
	}
	if invalid := h.request(t, http.MethodGet, "/api/v1/people/servers/nope/users", "", cookie); invalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid server id = %d", invalid.Code)
	}
}
