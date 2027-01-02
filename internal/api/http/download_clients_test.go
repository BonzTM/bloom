package http

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader/registry"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	downloadClientSecret = "leaky0123456789"
	downloadClientBody   = `{"kind":"qbittorrent","name":"Client","address":"http://10.0.0.5:8080","username":"bloom","credential":"` + downloadClientSecret + `","category":"tv"}`
)

var downloadClientPath = downloadClientsRoute + "/" + strings.ReplaceAll("nnnnnnnn-nnnn-4nnn-8nnn-nnnnnnnnnnnn", "n", "5")

// fakeDownloadClients answers every call with one client, or fails.
type fakeDownloadClients struct {
	settings registry.Settings
	revision int64
	err      error
	calls    []string
	pages    int
	checked  string
}

func (*fakeDownloadClients) client() core.RegisteredDownloadClient {
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	return core.RegisteredDownloadClient{
		ID: strings.TrimPrefix(downloadClientPath, downloadClientsRoute+"/"), Kind: core.DownloadClientQBittorrent, Name: "Client", Address: "http://10.0.0.5:8080",
		Username: "bloom", Category: "tv", HasCredential: true, LoginRefused: true, StalledAfter: 90 * time.Minute, Revision: 1, CreatedAt: at, UpdatedAt: at,
	}
}

func (f *fakeDownloadClients) List(_ context.Context, after string, pageSize int) ([]core.RegisteredDownloadClient, error) {
	if f.err != nil || after != "" {
		return nil, f.err
	}
	clients := make([]core.RegisteredDownloadClient, min(f.pages, pageSize))
	for index := range clients {
		clients[index] = f.client()
	}
	return clients, nil
}

func (f *fakeDownloadClients) answer(call string) (core.RegisteredDownloadClient, error) {
	f.calls = append(f.calls, call)
	if f.err != nil {
		return core.RegisteredDownloadClient{}, f.err
	}
	return f.client(), nil
}

func (f *fakeDownloadClients) info(call string) (core.DownloadClientInfo, error) {
	_, err := f.answer(call)
	return core.DownloadClientInfo{Version: "5.3.2", Categories: []string{"tv"}, Refuses: core.DownloadClientMergesTrackers}, err
}

func (f *fakeDownloadClients) Check(_ context.Context, id string, settings registry.Settings) (core.DownloadClientInfo, error) {
	f.settings, f.checked = settings, id
	return f.info("check")
}

func (f *fakeDownloadClients) Create(_ context.Context, settings registry.Settings) (core.RegisteredDownloadClient, error) {
	f.settings = settings
	return f.answer("create")
}

func (f *fakeDownloadClients) Update(_ context.Context, _ string, revision int64, settings registry.Settings) (core.RegisteredDownloadClient, error) {
	f.settings, f.revision = settings, revision
	return f.answer("update")
}

func (f *fakeDownloadClients) Delete(context.Context, string) error {
	_, err := f.answer("delete")
	return err
}

func (f *fakeDownloadClients) Test(context.Context, string) (core.DownloadClientInfo, error) {
	return f.info("test")
}

// newDownloadClientHarness has the routes of a module that is on.
func newDownloadClientHarness(t *testing.T) (authHarness, *http.Cookie) {
	t.Helper()
	h := newAuthHarness(t, nil)
	return h, sessionCookie(t, h.login(t, "alice", "secret-password"))
}

func TestDownloadClientRoutes(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	h.downloadClients.pages = 2
	change := strings.TrimSuffix(strings.Replace(downloadClientBody, `"credential":"`+downloadClientSecret+`",`, "", 1), "}") + `,"revision":4}`
	for _, call := range []struct {
		method, path, body, schema, action, resource string
		status                                       int
	}{
		{http.MethodPost, downloadClientsRoute + "/check", downloadClientBody, "DownloadClientCheck", "check", "unresolved", http.StatusOK},
		{http.MethodPost, downloadClientsRoute, downloadClientBody, "DownloadClient", "create", "5", http.StatusCreated},
		{http.MethodPut, downloadClientPath, change, "DownloadClient", "update", "5", http.StatusOK},
		{http.MethodPost, downloadClientPath + "/test", "", "DownloadClientCheck", "test", "5", http.StatusOK},
		{http.MethodGet, downloadClientsRoute + "?page_size=1", "", "DownloadClientsResponse", "", "", http.StatusOK},
		{http.MethodDelete, downloadClientPath, "", "", "delete", "5", http.StatusNoContent},
	} {
		h.audit.reset()
		response := h.sendJSON(t, call.method, call.path, call.body, cookie)
		if response.Code != call.status || strings.Contains(response.Body.String(), downloadClientSecret) {
			t.Errorf("%s %s = %d %s, want %d", call.method, call.path, response.Code, response.Body, call.status)
			continue
		}
		if call.schema != "" {
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/"+call.schema)
		}
		events := h.audit.snapshot()
		if call.action == "" && len(events) == 0 {
			continue
		}
		if len(events) != 1 || events[0].Action != "download_client."+call.action || events[0].Result != telemetry.AuditSuccess ||
			!strings.HasPrefix(events[0].Resource, "download_client:"+call.resource) || strings.Contains(fmt.Sprint(events), downloadClientSecret) {
			t.Errorf("%s %s: the security log has %+v", call.method, call.path, events)
		}
	}
	if got := h.downloadClients; got.settings.Credential != (core.SecretText{}) || got.settings.RemoveCredential || got.revision != 4 || got.settings.Username != "bloom" || got.settings.Category != "tv" {
		t.Errorf("the change without a credential arrived as %+v for revision %d", got.settings, got.revision)
	}
	list := h.request(t, http.MethodGet, downloadClientsRoute+"?page_size=1", "", cookie).Body.String()
	if !strings.Contains(list, `"login_refused":true,"stalled_after_minutes":90`) || strings.Contains(list, `"next_cursor":""`) || strings.Count(list, `"revision"`) != 1 {
		t.Errorf("the first page of two = %s", list)
	}
}

// An operator opens the form of a stored client and asks for its categories.
func TestACheckCanNameAStoredClient(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	id := strings.TrimPrefix(downloadClientPath, downloadClientsRoute+"/")
	withID := func(id string) string { return `{"id":"` + id + `",` + downloadClientBody[1:] }
	response := h.sendJSON(t, http.MethodPost, downloadClientsRoute+"/check", withID(id), cookie)
	if events := h.audit.snapshot(); response.Code != http.StatusOK || h.downloadClients.checked != id || events[len(events)-1].Resource != "download_client:"+id {
		t.Errorf("the check = %d %s for %q, and the security log has %+v", response.Code, response.Body, h.downloadClients.checked, events)
	}
	h.downloadClients.calls = nil
	for path, body := range map[string]string{downloadClientsRoute + "/check": withID("5"), downloadClientsRoute: withID(id)} {
		if response := h.sendJSON(t, http.MethodPost, path, body, cookie); response.Code/100 != 4 || len(h.downloadClients.calls) != 0 {
			t.Errorf("%s with a wrong ID = %d, and %v ran", path, response.Code, h.downloadClients.calls)
		}
	}
}

// A form sends an empty credential with a new category. That must not remove the stored one.
func TestOnlyNullRemovesTheCredentialOfAClient(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	for name, test := range map[string]struct {
		credential, want string
		remove           bool
	}{
		"empty": {`""`, "", false}, "null": {"null", "", true}, "a password with spaces": {`" my pass word "`, " my pass word ", false},
	} {
		body := `{"kind":"qbittorrent","name":"Client","address":"http://10.0.0.5:8080","revision":4,"credential":` + test.credential + `}`
		if status := h.sendJSON(t, http.MethodPut, downloadClientPath, body, cookie).Code; status != http.StatusOK {
			t.Errorf("%s: %d", name, status)
		}
		if got := h.downloadClients.settings; got.Credential.Reveal() != test.want || got.RemoveCredential != test.remove {
			t.Errorf("%s: credential %q, remove %t", name, got.Credential.Reveal(), got.RemoveCredential)
		}
	}
}

func TestDownloadClientRefusals(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	const plain = `{"kind":"sabnzbd","name":"a","address":"http://a.test"`
	for name, test := range map[string]struct{ method, path, body, field string }{
		"no body":                      {http.MethodPost, downloadClientsRoute, ``, "body"},
		"a key with a line break":      {http.MethodPost, downloadClientsRoute, plain + `,"credential":"a\nb"}`, "credential"},
		"a very long key":              {http.MethodPost, downloadClientsRoute, plain + `,"credential":"` + strings.Repeat("k", 1025) + `"}`, "credential"},
		"a new client with a revision": {http.MethodPost, downloadClientsRoute, plain + `,"revision":1}`, "revision"},
		"a check with a revision":      {http.MethodPost, downloadClientsRoute + "/check", plain + `,"revision":1}`, "revision"},
		"a change without one":         {http.MethodPut, downloadClientPath, plain + `}`, "revision"},
		"no identifier":                {http.MethodPut, downloadClientsRoute + "/nonsense", `{}`, "id"},
		"no identifier for a test":     {http.MethodPost, downloadClientsRoute + "/nonsense/test", ``, "id"},
		"no identifier to delete":      {http.MethodDelete, downloadClientsRoute + "/nonsense", ``, "id"},
	} {
		response := h.sendJSON(t, test.method, test.path, test.body, cookie)
		if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), `"field":"`+test.field+`"`) {
			t.Errorf("%s = %d %s, want 422 for %s", name, response.Code, response.Body, test.field)
		}
	}
	if len(h.downloadClients.calls) != 0 {
		t.Errorf("the service got %q", h.downloadClients.calls)
	}
}

// DL-3: each failure has its own reason.
func TestDL3EachFailedCheckHasItsReason(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	failed := func(reason core.DownloadClientReason, detail string, cause error) error {
		return fmt.Errorf("check: %w", &core.DownloadClientError{Kind: core.DownloadClientSABnzbd, Operation: "test", Reason: reason, Detail: detail, Err: cause})
	}
	for name, test := range map[string]struct {
		err    error
		status int
		want   string
	}{
		"a wrong key":          {failed(core.DownloadClientWrongKey, "", nil), 422, `"reason":"wrong_key"`},
		"the NZB key":          {failed(core.DownloadClientAddOnlyKey, "", nil), 422, `"reason":"add_only_key"`},
		"an old version":       {failed(core.DownloadClientOldVersion, "before 4.2.0, it deletes", nil), 422, `before 4.2.0, it deletes","reason":"old_version"`},
		"an unknown category":  {failed(core.DownloadClientUnknownCategory, "", nil), 422, `"reason":"unknown_category"`},
		"a wrong password":     {failed(core.DownloadClientWrongLogin, "", nil), 422, `"reason":"wrong_login"`},
		"a refused address":    {failed(core.DownloadClientBlocked, "forbidden_address", nil), 422, `"reason":"blocked_address"`},
		"a bad certificate":    {failed(core.DownloadClientUnreachable, "certificate", nil), 422, `"reason":"certificate"`},
		"the password again":   {&core.DownloadClientFieldError{Field: "credential", Code: "required"}, 422, `"field":"credential","code":"required"`},
		"somebody else":        {core.ErrDownloadClientChanged, 409, `"code":"download_client_changed"`},
		"open downloads":       {core.ErrDownloadClientInUse, 409, `"code":"download_client_in_use"`},
		"the same name":        {core.ErrAlreadyExists, 409, `"code":"already_exists"`},
		"a deleted client":     {core.ErrNotFound, 404, `"code":"not_found"`},
		"off during the check": {failed(core.DownloadClientUnreachable, "stopped", core.ErrModuleOff), 404, `"code":"module_disabled"`},
		"an unreadable key":    {errors.New("decrypt the credential of download client 5"), 500, `"code":"internal"`},
	} {
		h.downloadClients.err = test.err
		h.audit.reset()
		for _, call := range [][3]string{{http.MethodPost, downloadClientsRoute, downloadClientBody}, {http.MethodPost, downloadClientPath + "/test", ""}} {
			response := h.sendJSON(t, call[0], call[1], call[2], cookie)
			if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) {
				t.Errorf("%s = %d %s, want %d %s", name, response.Code, response.Body, test.status, test.want)
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
		}
		if events := h.audit.snapshot(); len(events) != 2 || events[0].Result != telemetry.AuditFailure || events[0].Resource != "download_client:unresolved" {
			t.Errorf("%s: the security log has %+v", name, events)
		}
	}
}

// IX-3 and IX-1 for the clients, as DL-1 asks.
func TestDL1DownloadClientsNeedThePermissionAndTheModule(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionRequestsApprove}
	calls := [][2]string{
		{http.MethodGet, downloadClientsRoute},
		{http.MethodPost, downloadClientsRoute},
		{http.MethodPost, downloadClientsRoute + "/check"},
		{http.MethodPut, downloadClientPath},
		{http.MethodDelete, downloadClientPath},
		{http.MethodPost, downloadClientPath + "/test"},
	}
	for _, call := range calls {
		for name, test := range map[string]struct {
			cookie *http.Cookie
			status int
		}{"a member": {cookie, http.StatusForbidden}, "a visitor": {nil, http.StatusUnauthorized}} {
			h.audit.reset()
			response := h.sendJSON(t, call[0], call[1], downloadClientBody, test.cookie)
			events := h.audit.snapshot()
			if response.Code != test.status || len(events) != 1 || events[0].Result == telemetry.AuditSuccess || events[0].Resource != auditResourceDownloadClients {
				t.Errorf("%s: %s %s = %d, and the security log has %+v", name, call[0], call[1], response.Code, events)
			}
		}
	}
	if len(h.downloadClients.calls) != 0 {
		t.Errorf("the service got %q", h.downloadClients.calls)
	}
	for _, route := range SwitchedRoutes("downloaders", DownloadersRoutes()) {
		if _, err := route.validate(); err != nil || route.module != "downloaders" {
			t.Errorf("%s: %v", route, err)
		}
	}
}
