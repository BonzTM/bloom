package http

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const helperAddress = "http://10.0.0.5:8191"

// fakeIndexerHelper keeps one helper, or fails.
type fakeIndexerHelper struct {
	stored  *core.IndexerHelper
	err     error
	changes int
}

func (f *fakeIndexerHelper) Get(context.Context) (core.IndexerHelper, error) {
	if f.err != nil {
		return core.IndexerHelper{}, f.err
	}
	if f.stored == nil {
		return core.IndexerHelper{}, core.ErrNotFound
	}
	return *f.stored, nil
}

func (f *fakeIndexerHelper) Save(_ context.Context, address string) (core.IndexerHelper, string, error) {
	f.changes++
	if f.err != nil {
		return core.IndexerHelper{}, "", f.err
	}
	f.stored = &core.IndexerHelper{ID: testSetID, Address: address, ChangedAt: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)}
	return *f.stored, "3.5.2", nil
}

func (f *fakeIndexerHelper) Remove(context.Context) error {
	f.changes++
	if f.err == nil {
		f.stored = nil
	}
	return f.err
}

func TestTheHelperForBotChecks(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	for _, step := range []struct {
		method, body, want, action string
		status                     int
	}{
		{http.MethodGet, "", `{}`, "", http.StatusOK},
		{http.MethodPut, `{"address":"` + helperAddress + `"}`, `"version":"3.5.2"`, "indexer_helper.update", http.StatusOK},
		{http.MethodGet, "", `"address":"` + helperAddress + `"`, "", http.StatusOK},
		{http.MethodDelete, "", "", "indexer_helper.delete", http.StatusNoContent},
		{http.MethodGet, "", `{}`, "", http.StatusOK},
	} {
		h.audit.reset()
		response := h.sendJSON(t, step.method, indexerHelperRoute, step.body, cookie)
		if response.Code != step.status || !strings.Contains(response.Body.String(), step.want) {
			t.Fatalf("%s = %d %s, want %d with %s", step.method, response.Code, response.Body, step.status, step.want)
		}
		if response.Code == http.StatusOK {
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/IndexerHelperState")
		}
		events := h.audit.snapshot()
		if step.action == "" && len(events) == 0 {
			continue
		}
		if len(events) != 1 || events[0].Action != step.action || events[0].Result != telemetry.AuditSuccess || strings.Contains(fmt.Sprint(events), "10.0.0.5") {
			t.Errorf("%s: the security log has %+v", step.method, events)
		}
	}
}

func TestAHelperThatIsNotSaved(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	for name, test := range map[string]struct {
		err          error
		status       int
		want, reason string
	}{
		"something else answers": {&core.IndexerHelperError{Reason: core.HelperOther}, 422, `"reason":"not_a_helper"`, "not_a_helper"},
		"a wrong address":        {&core.InvalidArgumentError{Field: "address", Code: "forbidden_address", Message: "leads to Bloom"}, 422, `"code":"forbidden_address"`, "failed"},
		"the module goes off":    {core.ErrModuleOff, 404, `"code":"module_disabled"`, "failed"},
		"a lost database":        {fmt.Errorf("connect to %s", helperAddress), 500, `"code":"internal"`, "failed"},
	} {
		h.indexerHelper.err = test.err
		h.audit.reset()
		response := h.sendJSON(t, http.MethodPut, indexerHelperRoute, `{"address":"`+helperAddress+`"}`, cookie)
		if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) {
			t.Errorf("%s = %d %s", name, response.Code, response.Body)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Result != telemetry.AuditFailure || events[0].Reason != test.reason || strings.Contains(fmt.Sprint(events), "10.0.0.5") {
			t.Errorf("%s: the security log has %+v", name, events)
		}
	}
}

// SD-11 for the helper: somebody without the permission, and a visitor.
func TestSD11TheHelperNeedsThePermission(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionRequestsApprove}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		h.audit.reset()
		if got := h.sendJSON(t, method, indexerHelperRoute, `{"address":"`+helperAddress+`"}`, cookie); got.Code != http.StatusForbidden {
			t.Errorf("%s without the permission = %d", method, got.Code)
		}
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Resource != auditResourceIndexerHelper || events[0].Result != telemetry.AuditDenied {
			t.Errorf("%s: the security log has %+v", method, events)
		}
		if got := h.sendJSON(t, method, indexerHelperRoute, `{"address":"`+helperAddress+`"}`, nil); got.Code != http.StatusUnauthorized {
			t.Errorf("%s as a visitor = %d", method, got.Code)
		}
	}
	if h.indexerHelper.changes != 0 {
		t.Errorf("%d changes arrived", h.indexerHelper.changes)
	}
}

// SD-9 in the API: a site uses the helper only when somebody says so. A change that does not
// mention it changes nothing, and a pass that takes long is no failure.
func TestSD9SiteThatUsesTheHelper(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.indexerSites.definition = &core.IndexerSiteDefinition{ID: "alpha", Version: "v1", UsesHelper: true}
	yes, no := true, false
	for text, want := range map[string]*bool{"": nil, `,"use_helper":true`: &yes, `,"use_helper":false`: &no} {
		body := `{"definition_id":"alpha","definition_checksum":"c0ffee","name":"Alpha","address":"https://alpha.test/"` + text + `}`
		response := h.sendJSON(t, http.MethodPost, indexerSitesPath, body, cookie)
		if got := h.indexerSites.settings.UseHelper; response.Code != http.StatusCreated || (got == nil) != (want == nil) || got != nil && *got != *want || !strings.Contains(response.Body.String(), `"uses_helper":true`) {
			t.Errorf("%q = %d %s, and the service got %v", text, response.Code, response.Body, got)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/IndexerSite")
	}
	for name, test := range map[string]struct {
		err    error
		status int
		want   string
	}{
		"the pass takes long": {core.ErrIndexerPassing, 409, `"code":"indexer_bot_check_running"`},
		"the check stays":     {&core.IndexerError{Operation: "pass the bot check", Kind: core.IndexerCheckStays}, 422, `"reason":"bot_check_stays"`},
		"the helper is away":  {&core.IndexerError{Operation: "pass the bot check", Kind: core.IndexerHelperAway}, 422, `"reason":"helper_unreachable"`},
		"the helper failed":   {&core.IndexerError{Operation: "pass the bot check", Kind: core.IndexerHelperFailed}, 422, `"reason":"helper_failed"`},
		"there is no helper":  {&core.IndexerError{Operation: "call", Kind: core.IndexerNeedsHelper}, 422, `"reason":"needs_helper"`},
	} {
		h.indexerSites.err = test.err
		response := h.sendJSON(t, http.MethodPost, indexerSitePath+"/test", "", cookie)
		if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) {
			t.Errorf("%s = %d %s", name, response.Code, response.Body)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
	}
}
