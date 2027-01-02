package http

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	indexerSitesPath = "/api/v1/indexers/sites"
	indexerSiteKey   = "leaky0123456789"
	indexerSiteBody  = `{"protocol":"newznab","name":"Site","address":"https://site.test/api","api_key":"` + indexerSiteKey + `","allowed_hosts":["files.test"],"searches_per_day":5}`
)

var indexerSitePath = indexerSitesPath + "/" + strings.ReplaceAll("nnnnnnnn-nnnn-4nnn-8nnn-nnnnnnnnnnnn", "n", "5")

// fakeIndexerSites answers every call with one site, or fails.
type fakeIndexerSites struct {
	settings indexer.Settings
	revision int64
	err      error
	calls    []string
	pages    int
	// definition makes it a site without an API.
	definition *core.IndexerSiteDefinition
	form       sets.SiteForm
	picture    indexer.PictureWish
}

func (f *fakeIndexerSites) site() core.IndexerSite {
	limit := 5
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	return core.IndexerSite{
		ID: strings.TrimPrefix(indexerSitePath, indexerSitesPath+"/"), Protocol: core.IndexerNewznab, Name: "Site", Address: "https://site.test/api",
		HasAPIKey: true, Definition: f.definition, SearchesPerDay: &limit, Revision: 1, CreatedAt: at, UpdatedAt: at,
		Capabilities: core.IndexerCapabilities{Categories: []int{2000, 2040, 5000}},
		Failure:      &core.IndexerFailure{Count: 2, Reason: "host_not_allowed", Host: "files.test", Since: at, WaitUntil: at.Add(5 * time.Minute)},
	}
}

func (f *fakeIndexerSites) List(_ context.Context, after string, pageSize int) ([]core.IndexerSite, error) {
	if f.err != nil || after != "" {
		return nil, f.err
	}
	sites := make([]core.IndexerSite, min(f.pages, pageSize))
	for index := range sites {
		sites[index] = f.site()
	}
	return sites, nil
}

func (f *fakeIndexerSites) answer(call string) (core.IndexerSite, error) {
	f.calls = append(f.calls, call)
	if f.err != nil {
		return core.IndexerSite{}, f.err
	}
	return f.site(), nil
}

func (f *fakeIndexerSites) Create(_ context.Context, settings indexer.Settings) (core.IndexerSite, error) {
	f.settings, f.picture = settings, settings.Picture
	return f.answer("create")
}

func (f *fakeIndexerSites) Update(_ context.Context, _ string, revision int64, settings indexer.Settings) (core.IndexerSite, error) {
	f.settings, f.revision, f.picture = settings, revision, settings.Picture
	return f.answer("update")
}

func (f *fakeIndexerSites) Delete(context.Context, string) error {
	_, err := f.answer("delete")
	return err
}

func (f *fakeIndexerSites) TestWithPicture(_ context.Context, _ string, confirmed bool, wish indexer.PictureWish) (core.IndexerSite, error) {
	f.picture = wish
	if confirmed {
		return f.answer("confirmed test")
	}
	return f.answer("test")
}

func (f *fakeIndexerSites) Switch(_ context.Context, _ string, on bool) (core.IndexerSite, error) {
	site, err := f.answer("switch")
	site.Off = !on
	return site, err
}

func (f *fakeIndexerSites) Form(_ context.Context, _ string, newer bool) (sets.SiteForm, error) {
	f.calls = append(f.calls, map[bool]string{false: "form", true: "newer form"}[newer])
	return f.form, f.err
}

func (f *fakeIndexerSites) TryUpdateAgain(context.Context, string) (core.IndexerSite, error) {
	f.calls = append(f.calls, "try update")
	if f.err != nil {
		return core.IndexerSite{}, f.err
	}
	return f.site(), nil
}

// newIndexerHarness has the routes of a module that is on.
func newIndexerHarness(t *testing.T) (authHarness, *http.Cookie) {
	t.Helper()
	h := newAuthHarness(t, nil)
	return h, sessionCookie(t, h.login(t, "alice", "secret-password"))
}

func (h authHarness) sendJSON(t *testing.T, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return h.requestWithContentType(t, method, path, body, cookie, "application/json")
}

func TestIndexerSiteRoutes(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.indexerSites.pages = 2
	change := strings.TrimSuffix(strings.Replace(indexerSiteBody, `"api_key":"`+indexerSiteKey+`",`, "", 1), "}") + `,"revision":4}`
	for _, call := range []struct {
		method, path, body, schema, action string
		status                             int
	}{
		{http.MethodPost, indexerSitesPath, indexerSiteBody, "IndexerSite", "indexer_site.create", http.StatusCreated},
		{http.MethodPut, indexerSitePath, change, "IndexerSite", "indexer_site.update", http.StatusOK},
		{http.MethodPost, indexerSitePath + "/test", "", "IndexerSite", "indexer_site.test", http.StatusOK},
		{http.MethodPut, indexerSitePath + "/enabled", `{"enabled":false}`, "IndexerSite", "indexer_site.disable", http.StatusOK},
		{http.MethodPut, indexerSitePath + "/enabled", `{"enabled":true}`, "IndexerSite", "indexer_site.enable", http.StatusOK},
		{http.MethodGet, indexerSitesPath + "?page_size=1", "", "IndexerSitesResponse", "", http.StatusOK},
		{http.MethodDelete, indexerSitePath, "", "", "indexer_site.delete", http.StatusNoContent},
	} {
		h.audit.reset()
		response := h.sendJSON(t, call.method, call.path, call.body, cookie)
		if response.Code != call.status || strings.Contains(response.Body.String(), indexerSiteKey) {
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
		if len(events) != 1 || events[0].Action != call.action || events[0].Result != telemetry.AuditSuccess ||
			!strings.HasPrefix(events[0].Resource, "indexer_site:5") || strings.Contains(fmt.Sprint(events), indexerSiteKey) {
			t.Errorf("%s %s: the security log has %+v", call.method, call.path, events)
		}
	}
	if got := h.indexerSites; got.settings.APIKey != (core.SecretText{}) || got.settings.RemoveKey || got.revision != 4 || *got.settings.SearchesPerDay != 5 || got.settings.FetchesPerDay != nil {
		t.Errorf("the change without a key arrived as %+v for revision %d", got.settings, got.revision)
	}
	list := h.request(t, http.MethodGet, indexerSitesPath+"?page_size=1", "", cookie).Body.String()
	if !strings.Contains(list, `"failure":{"reason":"host_not_allowed","host":"files.test","since":"2027-01-01T12:00:00Z","wait_until":"2027-01-01T12:05:00Z"}`) || !strings.Contains(list, `"enabled":true`) {
		t.Errorf("the list hides the failure or the switch: %s", list)
	}
	if !strings.Contains(list, `"media_kinds":["movies","series"]`) || strings.Contains(list, `"next_cursor":""`) || strings.Count(list, `"revision"`) != 1 {
		t.Errorf("the first page of two = %s", list)
	}
}

// A form sends an empty key with a new limit. That must not remove the stored one.
func TestOnlyNullRemovesTheKeyOfASite(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	for name, test := range map[string]struct {
		key    string
		want   string
		remove bool
	}{
		"empty": {`""`, "", false}, "null": {"null", "", true}, "another": {`"another-key"`, "another-key", false},
	} {
		body := `{"protocol":"newznab","name":"Site","address":"https://site.test/api","revision":4,"searches_per_day":6,"api_key":` + test.key + `}`
		if status := h.sendJSON(t, http.MethodPut, indexerSitePath, body, cookie).Code; status != http.StatusOK {
			t.Errorf("%s: %d", name, status)
		}
		if got := h.indexerSites.settings; got.APIKey.Reveal() != test.want || got.RemoveKey != test.remove {
			t.Errorf("%s: key %q, remove %t", name, got.APIKey.Reveal(), got.RemoveKey)
		}
	}
}

func TestIndexerSiteRefusals(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	for name, test := range map[string]struct{ method, path, body, field string }{
		"no body":                    {http.MethodPost, indexerSitesPath, ``, "body"},
		"a limit that is a text":     {http.MethodPost, indexerSitesPath, `{"protocol":"newznab","name":"a","address":"https://a.test","searches_per_day":"5"}`, "body"},
		"a key with spaces":          {http.MethodPost, indexerSitesPath, `{"protocol":"newznab","name":"a","address":"https://a.test","api_key":" key "}`, "api_key"},
		"a new site with a revision": {http.MethodPost, indexerSitesPath, `{"protocol":"newznab","name":"a","address":"https://a.test","revision":1}`, "revision"},
		"a change without one":       {http.MethodPut, indexerSitePath, `{"protocol":"newznab","name":"a","address":"https://a.test"}`, "revision"},
		"no identifier":              {http.MethodPut, indexerSitesPath + "/nonsense", `{}`, "id"},
		"no identifier for a test":   {http.MethodPost, indexerSitesPath + "/nonsense/test", ``, "id"},
		"no identifier to delete":    {http.MethodDelete, indexerSitesPath + "/nonsense", ``, "id"},
	} {
		response := h.sendJSON(t, test.method, test.path, test.body, cookie)
		if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), `"field":"`+test.field+`"`) {
			t.Errorf("%s = %d %s, want 422 for %s", name, response.Code, response.Body, test.field)
		}
	}
	if len(h.indexerSites.calls) != 0 {
		t.Errorf("the service got %q", h.indexerSites.calls)
	}
}

// IX-4: each failure has its own reason.
func TestEachFailedCheckHasItsReason(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	failed := func(kind core.IndexerErrorKind, reason, host string) error {
		return fmt.Errorf("check: %w", &core.IndexerError{Operation: "search", Kind: kind, Reason: reason, Host: host})
	}
	for name, test := range map[string]struct {
		err    error
		status int
		want   string
	}{
		"a wrong key":          {failed(core.IndexerUnauthorized, "", ""), 422, `"code":"indexer_check_failed","message":*,"reason":"unauthorized"`},
		"a web page":           {failed(core.IndexerMalformed, "", ""), 422, `"reason":"malformed"`},
		"the wrong protocol":   {failed(core.IndexerWrongProtocol, "", ""), 422, `"reason":"wrong_protocol"`},
		"no connection":        {failed(core.IndexerUnavailable, "unreachable", ""), 422, `"reason":"unavailable"`},
		"a bad certificate":    {failed(core.IndexerUnavailable, "certificate", ""), 422, `"reason":"certificate"`},
		"HTTPS needed":         {failed(core.IndexerBlocked, "use_https_address", "site.test"), 422, `"reason":"use_https_address","host":"site.test"`},
		"another host":         {failed(core.IndexerBlocked, "host_not_allowed", "cdn.test"), 422, `"reason":"host_not_allowed","host":"cdn.test"`},
		"the key again":        {&core.IndexerSiteFieldError{Field: "api_key", Code: "required"}, 422, `"field":"api_key","code":"required"`},
		"somebody else":        {core.ErrIndexerSiteChanged, 409, `"code":"indexer_site_changed"`},
		"another call runs":    {core.ErrIndexerBusy, 409, `"code":"indexer_site_busy"`},
		"a slow sign-in":       {core.ErrIndexerSignedInAgain, 409, `"code":"indexer_signed_in_again"`},
		"a refused login":      {failed(core.IndexerLoginRefused, "", ""), 422, `"reason":"login_refused"`},
		"too many sign-ins":    {fmt.Errorf("check: %w", &core.IndexerError{Operation: "login", Kind: core.IndexerLoginPaused, RetryAfter: time.Hour}), 422, `"reason":"login_paused","until":"2`},
		"refused before":       {core.ErrIndexerLoginWasRefused, 409, `"code":"login_was_refused"`},
		"the same name":        {core.ErrAlreadyExists, 409, `"code":"already_exists"`},
		"a deleted site":       {core.ErrNotFound, 404, `"code":"not_found"`},
		"off during the check": {stoppedBy(core.ErrModuleOff), 404, `"code":"module_disabled"`},
		"an unreadable key":    {errors.New("decrypt the key of indexer site 5"), 500, `"code":"internal"`},
	} {
		h.indexerSites.err = test.err
		h.audit.reset()
		for _, call := range [][3]string{{http.MethodPost, indexerSitesPath, indexerSiteBody}, {http.MethodPost, indexerSitePath + "/test", ""}} {
			response := h.sendJSON(t, call[0], call[1], call[2], cookie)
			want := strings.Split(test.want, "*")
			if response.Code != test.status || !strings.Contains(response.Body.String(), want[0]) || !strings.Contains(response.Body.String(), want[len(want)-1]) {
				t.Errorf("%s = %d %s, want %d %s", name, response.Code, response.Body, test.status, test.want)
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
		}
		if events := h.audit.snapshot(); len(events) != 2 || events[0].Result != telemetry.AuditFailure || events[0].Resource != "indexer_site:unresolved" {
			t.Errorf("%s: the security log has %+v", name, events)
		}
	}
}

// stoppedBy is how a call ends when the gate stops a redirect.
func stoppedBy(cause error) error {
	return &core.IndexerError{Operation: "search", Kind: core.IndexerBlocked, Reason: "stopped", Err: cause}
}

// IX-3 for sites, and IX-1 for the routes of the module.
func TestIndexerSitesNeedThePermissionAndTheModule(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionRequestsApprove}
	calls := [][2]string{
		{http.MethodGet, indexerSitesPath},
		{http.MethodPost, indexerSitesPath},
		{http.MethodPut, indexerSitePath},
		{http.MethodDelete, indexerSitePath},
		{http.MethodPost, indexerSitePath + "/test"},
		{http.MethodPut, indexerSitePath + "/enabled"},
	}
	for _, call := range calls {
		h.audit.reset()
		if got := h.sendJSON(t, call[0], call[1], indexerSiteBody, cookie); got.Code != http.StatusForbidden {
			t.Errorf("%s %s without the permission = %d", call[0], call[1], got.Code)
		}
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Resource != auditResourceIndexerSites || events[0].Result != telemetry.AuditDenied {
			t.Errorf("%s %s: the security log has %+v", call[0], call[1], events)
		}
		if got := h.sendJSON(t, call[0], call[1], indexerSiteBody, nil); got.Code != http.StatusUnauthorized {
			t.Errorf("%s %s as a visitor = %d", call[0], call[1], got.Code)
		}
	}
	if len(h.indexerSites.calls) != 0 {
		t.Errorf("the service got %q", h.indexerSites.calls)
	}
}

// A refused login goes out again only for a person who says so.
func TestConfirmedLoginOfASite(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	for query, want := range map[string]string{"": "test", "?confirm_login=false": "test", "?confirm_login=true": "confirmed test"} {
		if response := h.sendJSON(t, http.MethodPost, indexerSitePath+"/test"+query, "", cookie); response.Code != http.StatusOK || h.indexerSites.calls[len(h.indexerSites.calls)-1] != want {
			t.Errorf("%q = %d after %q, want %q", query, response.Code, h.indexerSites.calls, want)
		}
	}
	if response := h.sendJSON(t, http.MethodPost, indexerSitePath+"/test?confirm_login=yes", "", cookie); response.Code != http.StatusUnprocessableEntity {
		t.Errorf("yes = %d %s", response.Code, response.Body)
	}
}
