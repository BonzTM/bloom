package http

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const definitionsPath = "/api/v1/indexers/definitions"

// fakeDefinitionSets answers every call with its state, or fails.
type fakeDefinitionSets struct {
	state   sets.State
	err     error
	address string
	hosts   []string
	changes int
}

func (f *fakeDefinitionSets) State(context.Context) (sets.State, error) { return f.state, f.err }

func (f *fakeDefinitionSets) SetSource(_ context.Context, address string, hosts []string) (sets.State, error) {
	f.address, f.hosts = address, hosts
	f.changes++
	return f.state, f.err
}

func (f *fakeDefinitionSets) Retry(context.Context) (sets.State, error) {
	f.changes++
	return f.state, f.err
}

func (f *fakeDefinitionSets) UseBefore(_ context.Context, setID string) (sets.State, error) {
	f.address = setID
	f.changes++
	return f.state, f.err
}

func (f *fakeDefinitionSets) Upload(_ context.Context, receive func() ([]byte, error)) (sets.State, error) {
	if _, err := receive(); err != nil {
		return sets.State{}, err
	}
	f.changes++
	return f.state, f.err
}

func TestDefinitionStateHasItsContract(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	summary := &core.DefinitionSetSummary{
		Set:         core.DefinitionSet{Address: "https://sets.test/set.zip", Version: "abc", SHA256: strings.Repeat("a", 64), AddedAt: at},
		Definitions: 2, Unreadable: 1, Problems: []core.DefinitionProblem{{SiteID: "broken", Problem: "line 1, file: the file is not valid YAML"}},
	}
	uploaded := *summary
	uploaded.Set.Address, uploaded.Set.Date, uploaded.Set.License = "", &at, "The Test License"
	public := *summary
	public.Set.Address = sets.DefaultAddress
	for name, test := range map[string]struct {
		state      sets.State
		want, deny string
	}{
		"before the first set": {
			sets.State{Source: core.DefinitionSourceState{Address: "https://sets.test/set.zip", Wanted: true}, IsDefault: true},
			`"is_default":true},"loading":true,"looking":false}`, `"set"`,
		},
		"the source is away": {
			sets.State{Source: core.DefinitionSourceState{Wanted: true, Failures: 2, Failure: "the source cannot be reached", RetryAt: &at}},
			`"failure":{"message":"the source cannot be reached","tries":2,"retry_at":"2027-01-01T12:00:00Z"}`, `"set"`,
		},
		"a look for a newer one": {sets.State{Set: summary, IsLooking: true}, `"loading":false,"looking":true`, `"failure"`},
		"one to go back to": {
			sets.State{Set: summary, Before: &core.DefinitionSetBefore{Set: core.DefinitionSet{ID: testSetID, Version: "abb", AddedAt: at}, Sites: 3}},
			`"before":{"id":"` + testSetID + `","uploaded":true,"is_default":false,"version":"abb","added_at":"2027-01-01T12:00:00Z","sites":3}`, `"failure"`,
		},
		"a download":                {sets.State{Set: summary}, `"uploaded":false,"is_default":false,"address":"https://sets.test/set.zip"`, `"license"`},
		"an upload":                 {sets.State{Set: &uploaded}, `"uploaded":true,"is_default":false,"version":"abc"`, `"failure"`},
		"a file that is unreadable": {sets.State{Set: summary}, `"definitions":2,"unreadable":1,"problems":[{"site_id":"broken",`, `"published_at"`},
		// The operator named another source, and its set is not there yet.
		"the public set after a change": {
			sets.State{Source: core.DefinitionSourceState{Address: "https://sets.test/set.zip", Wanted: true}, Set: &public},
			`"uploaded":false,"is_default":true,`, `"failure"`,
		},
	} {
		h.definitionSets.state = test.state
		response := h.request(t, http.MethodGet, definitionsPath, "", cookie)
		if body := response.Body.String(); response.Code != http.StatusOK || !strings.Contains(body, test.want) || strings.Contains(body, test.deny) {
			t.Errorf("%s = %d %s, want %s and no %s", name, response.Code, body, test.want, test.deny)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/DefinitionState")
	}
}

func TestDefinitionChanges(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	source, upload := definitionsPath+"/source", definitionsPath+"/set"
	for name, test := range map[string]struct {
		path, body, contentType string
		err                     error
		status                  int
		want                    string
		result                  telemetry.AuditResult
	}{
		"another source":             {source, `{"address":"https://sets.test/a.zip","allowed_hosts":["files.test"]}`, "application/json", nil, 200, `"loading"`, telemetry.AuditSuccess},
		"the public source":          {source, `{"address":null}`, "application/json", nil, 200, `"loading"`, telemetry.AuditSuccess},
		"an empty address":           {source, `{"address":""}`, "application/json", nil, 422, `"field":"address"`, ""},
		"a form without the address": {source, `{"allowed_hosts":[]}`, "application/json", nil, 422, `"field":"address"`, ""},
		"nothing":                    {source, `{}`, "application/json", nil, 422, `"field":"address"`, ""},
		"Indexers went off":          {upload, "PK", "application/zip", core.ErrModuleOff, 404, `"code":"module_disabled"`, telemetry.AuditFailure},
		"a refused address":          {source, `{"address":"http://127.0.0.1/a.zip"}`, "application/json", &core.InvalidArgumentError{Field: "address", Code: "invalid", Message: "m"}, 422, `"field":"address"`, telemetry.AuditFailure},
		"a lost database":            {source, `{"address":null}`, "application/json", errors.New("connection refused"), 500, `"code":"internal"`, telemetry.AuditFailure},
		"an archive":                 {upload, "PK", "application/zip", nil, 200, `"loading"`, telemetry.AuditSuccess},
		"no definitions":             {upload, "PK", "application/octet-stream", &core.InvalidArgumentError{Field: "file", Code: "invalid", Message: "the archive has no definitions"}, 422, `"message":"the archive has no definitions"`, telemetry.AuditFailure},
		"a form":                     {upload, "PK", "multipart/form-data; boundary=x", nil, 415, `"code":"unsupported_media_type"`, telemetry.AuditFailure},
		"a large archive":            {upload, string(bytes.Repeat([]byte("x"), definition.MaxSetBytes+1)), "application/zip", nil, 422, `"code":"too_large"`, telemetry.AuditFailure},
		"the largest allowed":        {upload, string(bytes.Repeat([]byte("x"), definition.MaxSetBytes)), "application/zip", nil, 200, `"loading"`, telemetry.AuditSuccess},
	} {
		h.definitionSets.err = test.err
		h.audit.reset()
		response := h.requestWithContentType(t, http.MethodPut, test.path, test.body, cookie, test.contentType)
		if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) {
			t.Errorf("%s = %d %s, want %d %s", name, response.Code, response.Body, test.status, test.want)
		}
		events := h.audit.snapshot()
		if test.result == "" && len(events) == 0 {
			continue
		}
		if len(events) != 1 || events[0].Result != test.result || events[0].Resource != "definitions" ||
			events[0].Action != map[string]string{source: "definition_source.update", upload: "definition_set.upload"}[test.path] {
			t.Errorf("%s: the security log has %+v", name, events)
		}
	}
	h.definitionSets.err = nil
	h.sendJSON(t, http.MethodPut, source, `{"address":"https://sets.test/a.zip","allowed_hosts":["files.test"]}`, cookie)
	if got := h.definitionSets; got.address != "https://sets.test/a.zip" || len(got.hosts) != 1 || got.hosts[0] != "files.test" {
		t.Errorf("the source arrived as %q with %q", got.address, got.hosts)
	}
}

func TestDefinitionRetryKeepsTheSource(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.definitionSets.address = "https://sets.test/somebody-else.zip"
	h.audit.reset()
	// What the page knows does not matter, also when it sends it.
	response := h.sendJSON(t, http.MethodPost, definitionsPath+"/retry", `{"address":"https://sets.test/old.zip"}`, cookie)
	if response.Code != http.StatusOK || h.definitionSets.changes != 1 || h.definitionSets.address != "https://sets.test/somebody-else.zip" {
		t.Errorf("%d %s, %+v", response.Code, response.Body, h.definitionSets)
	}
	if events := h.audit.snapshot(); len(events) != 1 || events[0].Action != "definition_source.retry" || events[0].Result != telemetry.AuditSuccess {
		t.Errorf("the security log has %+v", events)
	}
	h.definitionSets.err = errors.New("connection refused")
	if response = h.sendJSON(t, http.MethodPost, definitionsPath+"/retry", "", cookie); response.Code != http.StatusInternalServerError {
		t.Errorf("a lost database = %d", response.Code)
	}
}

const testSetID = "00000000-0000-4000-8000-0000000000aa"

func TestGoingBackToTheSetBefore(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	for name, test := range map[string]struct {
		body   string
		err    error
		status int
		want   string
		result telemetry.AuditResult
	}{
		"the set before":      {`{"id":"` + testSetID + `"}`, nil, 200, `"loading"`, telemetry.AuditSuccess},
		"somebody was faster": {`{"id":"` + testSetID + `"}`, core.ErrDefinitionSetChanged, 409, `"code":"definition_set_changed"`, telemetry.AuditFailure},
		"no set":              {`{}`, nil, 422, `"field":"id"`, ""},
	} {
		h.definitionSets.err, h.definitionSets.address = test.err, ""
		h.audit.reset()
		response := h.sendJSON(t, http.MethodPost, definitionsPath+"/before", test.body, cookie)
		if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) || test.status != 422 && h.definitionSets.address != testSetID {
			t.Errorf("%s = %d %s", name, response.Code, response.Body)
		}
		if events := h.audit.snapshot(); test.result == "" && len(events) != 0 ||
			test.result != "" && (len(events) != 1 || events[0].Action != "definition_set.restore" || events[0].Result != test.result) {
			t.Errorf("%s: the security log has %+v", name, events)
		}
	}
}

// SD-11 for sets: a change by somebody without the permission, or by a visitor.
func TestSD11DefinitionsNeedThePermission(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionRequestsApprove}
	for _, call := range [][2]string{{http.MethodGet, definitionsPath}, {http.MethodPut, definitionsPath + "/source"}, {http.MethodPut, definitionsPath + "/set"}, {http.MethodPost, definitionsPath + "/retry"}, {http.MethodPost, definitionsPath + "/before"}} {
		h.audit.reset()
		if got := h.sendJSON(t, call[0], call[1], `{"address":null}`, cookie); got.Code != http.StatusForbidden {
			t.Errorf("%s %s without the permission = %d", call[0], call[1], got.Code)
		}
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Resource != auditResourceDefinitions || events[0].Result != telemetry.AuditDenied {
			t.Errorf("%s %s: the security log has %+v", call[0], call[1], events)
		}
		if got := h.sendJSON(t, call[0], call[1], `{"address":null}`, nil); got.Code != http.StatusUnauthorized {
			t.Errorf("%s %s as a visitor = %d", call[0], call[1], got.Code)
		}
	}
	if h.definitionSets.changes != 0 {
		t.Errorf("%d changes arrived", h.definitionSets.changes)
	}
}
