package http

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// fakeDefinitionCatalog has one site, or fails.
type fakeDefinitionCatalog struct {
	form sets.SiteForm
	err  error
}

func (f *fakeDefinitionCatalog) Sites(context.Context) ([]sets.AvailableSite, error) {
	return []sets.AvailableSite{f.form.AvailableSite, {ID: "redacted", Name: "Redacted", Problem: "not yet"}}, f.err
}

func (f *fakeDefinitionCatalog) Form(_ context.Context, siteID string) (sets.SiteForm, error) {
	if f.err == nil && siteID != f.form.ID {
		return sets.SiteForm{}, core.ErrNotFound
	}
	return f.form, f.err
}

func TestAvailableSitesHaveTheirContract(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.definitionCatalog.form = sets.SiteForm{
		ID: "alpha", Name: "Alpha", Type: "private", Language: "en-US", MediaKinds: []core.IndexerMediaKind{"movies"},
		Checksum:  "c0ffee",
		Addresses: []string{"https://alpha.test/"},
		Settings: []definition.Setting{
			{Name: "apikey", Type: "text", Label: "API key"},
			{Name: "help", Type: "info", Label: "Help", Default: `Read <b>this</b>: <a href="https://alpha.test/help">help</a><script>alert(1)</script>`},
			{Name: "empty", Type: "info", Label: "Empty", Default: `<img src="https://alpha.test/x.png"><br>`},
			{Name: "sort", Type: "select", Label: "Sort", Default: "new", Options: []definition.Option{{Value: "new", Label: "Newest"}}},
		},
	}
	const site = `"id":"alpha","name":"Alpha","type":"private","language":"en-US","media_kinds":["movies"]`
	for path, want := range map[string]struct{ schema, body string }{
		"/sites": {"AvailableSitesResponse", `{"items":[{` + site + `},{"id":"redacted","name":"Redacted","media_kinds":[],"problem":"not yet"}]}`},
		"/sites/alpha": {"SiteForm", `{` + site + `,"definition_checksum":"c0ffee","addresses":["https://alpha.test/"],"settings":[{"name":"apikey","type":"text","label":"API key","secret":true},` +
			`{"name":"help","type":"info","label":"Help","secret":false,"note":[{"text":"Read this: "},{"text":"help","url":"https://alpha.test/help","host":"alpha.test"}]},` +
			`{"name":"empty","type":"info","label":"Empty","secret":false},` +
			`{"name":"sort","type":"select","label":"Sort","secret":false,"default":"new","options":[{"value":"new","label":"Newest"}]}]}`},
	} {
		response := h.request(t, http.MethodGet, definitionsPath+path, "", cookie)
		if got := strings.TrimSpace(response.Body.String()); response.Code != http.StatusOK || got != want.body {
			t.Errorf("%s = %d\n%s\nwant\n%s", path, response.Code, got, want.body)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/"+want.schema)
	}
	// The form of a stored site has the same contract.
	h.indexerSites.form = h.definitionCatalog.form
	if got := h.request(t, http.MethodGet, indexerSitePath+"/form", "", cookie); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), site) {
		t.Errorf("the form of a stored site = %d %s", got.Code, got.Body)
	}
	h.indexerSites.err = core.ErrNotFound
	if got := h.request(t, http.MethodGet, indexerSitePath+"/form", "", cookie); got.Code != http.StatusNotFound {
		t.Errorf("a site with an API = %d %s", got.Code, got.Body)
	}
	if got := h.request(t, http.MethodGet, definitionsPath+"/sites/gone", "", cookie); got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), `"code":"not_found"`) {
		t.Errorf("a site that nobody describes = %d %s", got.Code, got.Body)
	}
	h.definitionCatalog.err = errors.New("connection refused")
	for _, path := range []string{"/sites", "/sites/alpha"} {
		if got := h.request(t, http.MethodGet, definitionsPath+path, "", cookie); got.Code != http.StatusInternalServerError || strings.Contains(got.Body.String(), "refused") {
			t.Errorf("%s with a lost database = %d %s", path, got.Code, got.Body)
		}
	}
}

// SD-10: a site that can need the helper says so in the list and in its form.
func TestAvailableSitesNameTheHelper(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.definitionCatalog.form = sets.SiteForm{
		ID: "alpha", Name: "Alpha", MayNeedHelper: true, Checksum: "c0ffee", TakesHelper: true,
	}
	for path, schema := range map[string]string{"/sites": "AvailableSitesResponse", "/sites/alpha": "SiteForm"} {
		response := h.request(t, http.MethodGet, definitionsPath+path, "", cookie)
		if got := response.Body.String(); strings.Count(got, `"may_need_helper":true`) != 1 || strings.Contains(got, `"may_need_helper":false`) {
			t.Errorf("%s = %d %s", path, response.Code, got)
		}
		if got := strings.Count(response.Body.String(), `"takes_helper":true`); (got == 1) != (schema == "SiteForm") {
			t.Errorf("%s says %d times that the site takes the helper", path, got)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/"+schema)
	}
}

// SD-11: somebody without the permission, and a visitor.
func TestSD11AvailableSitesNeedThePermission(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionRequestsApprove}
	for _, path := range []string{definitionsPath + "/sites", definitionsPath + "/sites/alpha", indexerSitePath + "/form"} {
		h.audit.reset()
		if got := h.request(t, http.MethodGet, path, "", cookie); got.Code != http.StatusForbidden {
			t.Errorf("%s without the permission = %d", path, got.Code)
		}
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Resource == "" || events[0].Result != telemetry.AuditDenied {
			t.Errorf("%s: the security log has %+v", path, events)
		}
		if got := h.request(t, http.MethodGet, path, "", nil); got.Code != http.StatusUnauthorized {
			t.Errorf("%s as a visitor = %d", path, got.Code)
		}
	}
}
