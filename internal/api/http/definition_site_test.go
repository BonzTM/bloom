package http

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/sets"
)

// SD-3 and SD-11 in the API: what goes in, and that no secret comes out.
func TestSiteWithADefinitionHasItsContract(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.indexerSites.definition = &core.IndexerSiteDefinition{
		ID: "alpha", Version: "v1", Settings: map[string]string{"sort": "new"}, SecretNames: []string{"apikey"},
	}
	body := `{"definition_id":"alpha","definition_checksum":"c0ffee","name":"Alpha","address":"https://alpha.test/","settings":{"apikey":"` + indexerSiteKey + `","sort":"new","free":null}}`
	response := h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie)
	got := response.Body.String()
	if response.Code != http.StatusCreated || !strings.Contains(got, `"definition":{"id":"alpha","version":"v1","settings":{"sort":"new"},"stored_settings":["apikey"],"uses_helper":false}`) || strings.Contains(got, indexerSiteKey) {
		t.Errorf("create = %d %s", response.Code, got)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/IndexerSite")
	settings := h.indexerSites.settings
	if free, asked := settings.Values["free"]; settings.DefinitionID != "alpha" || settings.DefinitionChecksum != "c0ffee" || *settings.Values["apikey"] != indexerSiteKey || !asked || free != nil || len(settings.Values) != 3 {
		t.Errorf("the service got %+v", settings)
	}
	if text := h.logs.String(); strings.Contains(text, indexerSiteKey) {
		t.Errorf("the log has the key: %s", text)
	}

	// An older page knows nothing of definitions, and changes only the name.
	h.sendJSON(t, http.MethodPut, indexerSitePath, `{"protocol":"torznab","name":"Other","address":"https://alpha.test/","revision":1}`, cookie)
	if settings = h.indexerSites.settings; settings.DefinitionID != "" || settings.Values != nil {
		t.Errorf("the service got %+v", settings)
	}

	// After one step back, only a later version can use it.
	h.indexerSites.definition = &core.IndexerSiteDefinition{ID: "alpha", Version: "v1", NeedsNewer: true}
	if got = h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie).Body.String(); !strings.Contains(got, `"needs_newer_version":true`) {
		t.Errorf("a site of a later version: %s", got)
	}

	// It works with its copy, and a newer definition did not.
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	h.indexerSites.definition = &core.IndexerSiteDefinition{ID: "alpha", Version: "v1", Update: core.DefinitionUpdate{
		State: core.DefinitionBroken, Checksum: "c0ffee", Version: "v2", Source: "https://sets.test/set.zip", Reason: "host_not_allowed", Host: "new.test", NextAt: &at,
	}}
	response = h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie)
	if got = response.Body.String(); !strings.Contains(got, `"update":{"state":"broken","version":"v2","source":"https://sets.test/set.zip","reason":"host_not_allowed","host":"new.test","next_at":"2027-01-01T12:00:00Z"}`) {
		t.Errorf("a newer definition that does not work: %s", got)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/IndexerSite")

	// The new address of a site that has moved has its own field.
	h.indexerSites.definition.Update = core.DefinitionUpdate{State: core.DefinitionMoved, Version: "v2", Host: "https://beta.test/"}
	response = h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie)
	if got = response.Body.String(); !strings.Contains(got, `"update":{"state":"moved","version":"v2","address":"https://beta.test/"}`) {
		t.Errorf("a site that has moved: %s", got)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/IndexerSite")

	// A site without any setting.
	h.indexerSites.definition = &core.IndexerSiteDefinition{ID: "alpha", Version: "v1"}
	if got = h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie).Body.String(); !strings.Contains(got, `"settings":{},"stored_settings":[]`) {
		t.Errorf("without settings: %s", got)
	}

	for code, want := range map[string]string{"not_supported": "cannot use yet", "required": "must be entered again", "repeats_key": "must not have the key"} {
		h.indexerSites.err = &core.IndexerSiteFieldError{Field: "settings.apikey", Code: code}
		response = h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie)
		if got = response.Body.String(); response.Code != http.StatusUnprocessableEntity || !strings.Contains(got, `"field":"settings.apikey"`) || !strings.Contains(got, want) {
			t.Errorf("%s = %d %s", code, response.Code, got)
		}
	}
	h.indexerSites.err = &core.IndexerSiteFieldError{Field: "definition_checksum", Code: "required"}
	if got = h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie).Body.String(); !strings.Contains(got, "must be the one of the form that you read") {
		t.Errorf("without a form: %s", got)
	}
	h.indexerSites.err = &core.IndexerSiteFieldError{Field: "use_helper", Code: "not_supported"}
	if got = h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie).Body.String(); !strings.Contains(got, `"field":"use_helper"`) || !strings.Contains(got, "not possible for this site") {
		t.Errorf("a site that takes no helper: %s", got)
	}
	h.indexerSites.err = core.ErrIndexerDefinitionChanged
	if response = h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie); response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"indexer_definition_changed"`) {
		t.Errorf("another definition = %d %s", response.Code, response.Body)
	}
	h.indexerSites.err = &core.IndexerError{Operation: "read", Kind: core.IndexerUnreadable}
	if got = h.sendJSON(t, http.MethodPost, indexerSitePath+"/test", "", cookie).Body.String(); !strings.Contains(got, `"reason":"unreadable_definition"`) {
		t.Errorf("a copy that Bloom cannot read: %s", got)
	}
}

func TestTheNewerDefinitionOfASite(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.indexerSites.form = sets.SiteForm{ID: "alpha", Name: "Alpha", Checksum: "c0ffee"}
	for path, want := range map[string]int{"/form?version=newer": 200, "/form": 200, "/form?version=oldest": 422} {
		if got := h.request(t, http.MethodGet, indexerSitePath+path, "", cookie); got.Code != want {
			t.Errorf("%s = %d %s", path, got.Code, got.Body)
		}
	}
	if calls := h.indexerSites.calls; len(calls) != 2 || !slices.Contains(calls, "newer form") || !slices.Contains(calls, "form") {
		t.Errorf("the service got %q", calls)
	}
	h.audit.reset()
	if got := h.sendJSON(t, http.MethodPost, indexerSitePath+"/definition/retry", "", cookie); got.Code != http.StatusOK {
		t.Errorf("another try = %d %s", got.Code, got.Body)
	}
	if events := h.audit.snapshot(); len(events) != 1 || events[0].Action != "indexer_site.retry_definition" {
		t.Errorf("the security log has %+v", events)
	}
	h.indexerSites.err = core.ErrNotFound
	if got := h.sendJSON(t, http.MethodPost, indexerSitePath+"/definition/retry", "", cookie); got.Code != http.StatusNotFound {
		t.Errorf("a site with an API = %d", got.Code)
	}
}
