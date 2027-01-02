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
	"github.com/BonzTM/bloom/internal/moduleswitch"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	testSettle    = 200 * time.Millisecond
	modulesPath   = "/api/v1/modules"
	indexersPath  = "/api/v1/modules/indexers"
	trialReadPath = "/api/v1/trial/things"
)

// trialModuleRoutes belong to a module that exists only in tests.
var trialModuleRoutes = SwitchedRoutes("trial", []Route{
	{method: http.MethodGet, path: trialReadPath, access: routePermission, permission: core.PermissionRequestsApprove, authRequired: true, handler: (*Server).handleVersion},
	{method: http.MethodPost, path: trialReadPath, access: routeAuthenticated, authRequired: true, handler: (*Server).handleVersion},
})

// fakeModuleStore keeps the switches in memory. Each test has one request at a time.
type fakeModuleStore struct {
	rows            map[string]core.ModuleSwitch
	readErr, setErr error
	// switchAgain makes somebody else switch the module after each change.
	switchAgain bool
}

func (s *fakeModuleStore) ModuleState(_ context.Context, name string) (core.ModuleState, error) {
	return s.rows[name].State, s.readErr
}

func (s *fakeModuleStore) ListModuleSwitches(context.Context) ([]core.ModuleSwitch, error) {
	if s.switchAgain {
		for name, row := range s.rows {
			row.State = core.ModuleState{On: !row.State.On, Change: row.State.Change + 1}
			s.rows[name] = row
		}
	}
	rows := make([]core.ModuleSwitch, 0, len(s.rows))
	for _, row := range s.rows {
		rows = append(rows, row)
	}
	return rows, s.readErr
}

func (s *fakeModuleStore) SwitchModule(_ context.Context, change core.ModuleChange) (core.ModuleState, bool, error) {
	row := s.rows[change.Name]
	if s.setErr != nil || row.State.On == change.On {
		return row.State, false, s.setErr
	}
	for _, other := range change.Others {
		if s.rows[other].State.On != change.On {
			return core.ModuleState{}, false, &core.ModuleDependencyError{On: change.On, Modules: []string{other}}
		}
	}
	s.rows[change.Name] = core.ModuleSwitch{Name: change.Name, State: core.ModuleState{On: change.On, Change: row.State.Change + 1}, ChangedAt: change.At}
	return s.rows[change.Name].State, true, nil
}

func newTestModules(t *testing.T, clock core.Clock) (*moduleswitch.Service, *fakeModuleStore) {
	t.Helper()
	store := &fakeModuleStore{rows: make(map[string]core.ModuleSwitch)}
	period := func(name string) func() moduleswitch.Period {
		return func() moduleswitch.Period {
			state := store.rows[name].State
			if !state.On {
				return moduleswitch.Period{}
			}
			return moduleswitch.Period{Change: state.Change, Open: true}
		}
	}
	service, err := moduleswitch.New(store, clock, []moduleswitch.Module{
		{Name: "indexers", Period: period("indexers")},
		{Name: "trial", Period: period("trial")},
		{Name: "needy", Needs: []string{"indexers"}, Period: period("needy")},
	}, moduleswitch.Timings{Settle: testSettle, Finish: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return service, store
}

func (h authHarness) putJSON(t *testing.T, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return h.requestWithContentType(t, http.MethodPut, path, body, cookie, "application/json")
}

func TestSwitchModuleAnswersAfterEveryProcessKnows(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	const at = `"changed_at":"2026-09-22T12:00:00Z"`
	for _, step := range []struct{ body, want, action, reason string }{
		{`{"enabled":true}`, `{"name":"indexers","enabled":true,"status":"on",` + at + `}`, "module.enable", "changed"},
		{`{"enabled":true}`, `{"name":"indexers","enabled":true,"status":"on",` + at + `}`, "module.enable", "unchanged"},
		{`{"enabled":false}`, `{"name":"indexers","enabled":false,"status":"stopping",` + at + `}`, "module.disable", "changed"},
	} {
		h.audit.reset()
		began := time.Now()
		response := h.putJSON(t, indexersPath, step.body, cookie)
		if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != step.want {
			t.Errorf("%s = %d %s, want %s", step.body, response.Code, response.Body, step.want)
		}
		if took := time.Since(began); took < testSettle {
			t.Errorf("%s answered after %s, want at least %s", step.body, took, testSettle)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/Module")
		events := h.audit.snapshot()
		if len(events) != 1 || events[0].Action != step.action || events[0].Resource != "module:indexers" ||
			events[0].Result != telemetry.AuditSuccess || events[0].Reason != step.reason || events[0].Actor != h.store.accounts["alice"].ID {
			t.Errorf("%s: the security log has %+v", step.body, events)
		}
	}
	list := h.request(t, http.MethodGet, modulesPath, "", cookie)
	assertJSONMatchesSchema(t, loadOpenAPI(t), list.Body.Bytes(), "#/components/schemas/ModulesResponse")
	want := `{"items":[{"name":"indexers","enabled":false,"status":"stopping",` + at + `},{"name":"trial","enabled":false,"status":"off"},{"name":"needy","enabled":false,"status":"off"}]}`
	if list.Code != http.StatusOK || strings.TrimSpace(list.Body.String()) != want {
		t.Errorf("list = %d %s, want %s", list.Code, list.Body, want)
	}
}

// IX-3: each attempt without the permission is refused, logged once, and changes nothing.
func TestModulesNeedTheSettingsPermission(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionRequestsApprove, core.PermissionUsersManage}
	for name, test := range map[string]struct {
		cookie *http.Cookie
		status int
	}{"a member": {cookie, http.StatusForbidden}, "a visitor": {nil, http.StatusUnauthorized}} {
		for _, call := range [][2]string{{http.MethodGet, modulesPath}, {http.MethodPut, indexersPath}} {
			h.audit.reset()
			response := h.requestWithContentType(t, call[0], call[1], `{"enabled":true}`, test.cookie, "application/json")
			if response.Code != test.status {
				t.Errorf("%s: %s %s = %d, want %d", name, call[0], call[1], response.Code, test.status)
			}
			if events := h.audit.snapshot(); len(events) != 1 || events[0].Result == telemetry.AuditSuccess || events[0].Resource != auditResourceModules {
				t.Errorf("%s: %s: the security log has %+v, want one refusal", name, call[0], events)
			}
		}
	}
	if len(h.modules.rows) != 0 {
		t.Errorf("the store has %+v", h.modules.rows)
	}
}

func TestSwitchModuleRefusesWrongInput(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	for name, test := range map[string]struct {
		path, body, code string
		status           int
	}{
		"no body":             {indexersPath, ``, codeValidationFailed, http.StatusUnprocessableEntity},
		"nothing to change":   {indexersPath, `{}`, codeValidationFailed, http.StatusUnprocessableEntity},
		"null":                {indexersPath, `{"enabled":null}`, codeValidationFailed, http.StatusUnprocessableEntity},
		"a text":              {indexersPath, `{"enabled":"yes"}`, codeValidationFailed, http.StatusUnprocessableEntity},
		"an unknown field":    {indexersPath, `{"enabled":true,"force":true}`, codeValidationFailed, http.StatusUnprocessableEntity},
		"an unknown module":   {"/api/v1/modules/nonsense", `{"enabled":true}`, codeNotFound, http.StatusNotFound},
		"a module of today":   {"/api/v1/modules/requests", `{"enabled":false}`, codeNotFound, http.StatusNotFound},
		"another letter case": {"/api/v1/modules/Indexers", `{"enabled":true}`, codeNotFound, http.StatusNotFound},
	} {
		response := h.putJSON(t, test.path, test.body, cookie)
		if response.Code != test.status || errorCode(t, response) != test.code {
			t.Errorf("%s = %d %s, want %d %s", name, response.Code, response.Body, test.status, test.code)
		}
	}
	if event := h.audit.last(t); len(h.modules.rows) != 0 || event.Result == telemetry.AuditSuccess {
		t.Errorf("the store has %+v, and the last event is %+v", h.modules.rows, event)
	}
}

// DL-2: each refusal names the other module, changes nothing, and is in the security log.
func TestSwitchModuleNamesTheOtherModule(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	const needyPath = "/api/v1/modules/needy"
	for _, step := range []struct {
		path, body, code, other, action string
		status                          int
	}{
		{needyPath, `{"enabled":true}`, codeModuleMissing, "indexers", "module.enable", http.StatusConflict},
		{indexersPath, `{"enabled":true}`, "", "", "module.enable", http.StatusOK},
		{needyPath, `{"enabled":true}`, "", "", "module.enable", http.StatusOK},
		{indexersPath, `{"enabled":false}`, codeModuleInUse, "needy", "module.disable", http.StatusConflict},
		{needyPath, `{"enabled":false}`, "", "", "module.disable", http.StatusOK},
		{indexersPath, `{"enabled":false}`, "", "", "module.disable", http.StatusOK},
	} {
		h.audit.reset()
		response := h.putJSON(t, step.path, step.body, cookie)
		if response.Code != step.status {
			t.Fatalf("%s %s = %d %s, want %d", step.path, step.body, response.Code, response.Body, step.status)
		}
		want := "changed"
		if step.code != "" {
			want = step.code
			if errorCode(t, response) != step.code || !strings.Contains(response.Body.String(), `"modules":["`+step.other+`"]`) {
				t.Errorf("%s %s = %s, want %s and %s", step.path, step.body, response.Body, step.code, step.other)
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
		}
		events := h.audit.snapshot()
		if len(events) != 1 || events[0].Action != step.action || events[0].Reason != want || (events[0].Result == telemetry.AuditSuccess) != (step.code == "") {
			t.Errorf("%s %s: the security log has %+v", step.path, step.body, events)
		}
	}
}

func TestSwitchModuleReportsAFailedChange(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.modules.setErr = errors.New("table is locked")
	response := h.putJSON(t, indexersPath, `{"enabled":true}`, cookie)
	if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "locked") {
		t.Errorf("switch = %d %s", response.Code, response.Body)
	}
	if event := h.audit.last(t); event.Action != "module.enable" || event.Result != telemetry.AuditFailure || event.Reason != "failed" {
		t.Errorf("the security log has %+v", event)
	}
}

// IX-1: a module that is off looks the same for everybody who is signed in.
func TestRoutesOfAModuleThatIsOff(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	account := h.store.accounts["alice"].ID
	post := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		return h.requestWithContentType(t, http.MethodPost, trialReadPath, "", cookie, "application/json")
	}
	h.audit.reset()
	for name, permissions := range map[string][]core.Permission{"with the permission": {core.PermissionRequestsApprove}, "without one": {}} {
		h.authorization.permissions[account] = permissions
		for _, response := range []*httptest.ResponseRecorder{h.request(t, http.MethodGet, trialReadPath, "", cookie), post(cookie)} {
			if response.Code != http.StatusNotFound || errorCode(t, response) != codeModuleDisabled {
				t.Errorf("%s = %d %s, want 404 %s", name, response.Code, response.Body, codeModuleDisabled)
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
		}
	}
	if events := h.audit.snapshot(); len(events) != 0 {
		t.Errorf("a module that is off made security events: %+v", events)
	}
	for _, response := range []*httptest.ResponseRecorder{h.request(t, http.MethodGet, trialReadPath, "", nil), post(nil)} {
		if response.Code != http.StatusUnauthorized {
			t.Errorf("a visitor = %d, want 401", response.Code)
		}
	}

	if _, _, err := h.modules.SwitchModule(t.Context(), core.ModuleChange{Name: "trial", On: true, At: h.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	h.authorization.permissions[account] = nil
	if got := h.request(t, http.MethodGet, trialReadPath, "", cookie); got.Code != http.StatusForbidden {
		t.Errorf("on, without the permission = %d, want 403", got.Code)
	}
	h.authorization.permissions[account] = []core.Permission{core.PermissionRequestsApprove}
	if got := h.request(t, http.MethodGet, trialReadPath, "", cookie); got.Code != http.StatusOK {
		t.Errorf("on, with the permission = %d, want 200", got.Code)
	}
	h.modules.readErr = errors.New("the database is gone")
	if got := h.request(t, http.MethodGet, trialReadPath, "", cookie); got.Code != http.StatusInternalServerError {
		t.Errorf("without an answer about the switch = %d %s, want 500", got.Code, got.Body)
	}
}

func TestARouteOfAModuleIsNeverOpenToVisitors(t *testing.T) {
	route := SwitchedRoutes("trial", []Route{{method: http.MethodGet, path: "/api/v1/open", access: routePublic, handler: (*Server).handleVersion}})[0]
	if _, err := route.validate(); err == nil || !strings.Contains(err.Error(), `module "trial"`) {
		t.Errorf("validate = %v, want a refusal", err)
	}
	if !strings.HasSuffix(route.String(), " module=trial") {
		t.Errorf("the route table has %q", route.String())
	}
}

// F11: the wait is longer than the time that the server gives an answer.
func TestTheAnswerSurvivesAShortWriteTimeout(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	server := httptest.NewUnstartedServer(h.h)
	server.Config.WriteTimeout = testSettle / 4
	server.Start()
	t.Cleanup(server.Close)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPut, server.URL+indexersPath, strings.NewReader(`{"enabled":true}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.AddCookie(cookie)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Errorf("switch = %d", response.StatusCode)
	}
}

// F10: the change is stored and logged, so a person who leaves is no failure of Bloom.
func TestAPersonWhoLeavesDuringTheWaitIsNoError(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.audit.reset()
	ctx, leave := context.WithTimeout(t.Context(), testSettle/2)
	defer leave()
	request := httptest.NewRequestWithContext(ctx, http.MethodPut, "https://bloom.test"+indexersPath, strings.NewReader(`{"enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.AddCookie(cookie)
	h.clock.Advance(time.Hour) // The session would be written back after the wait.
	h.h.ServeHTTP(httptest.NewRecorder(), request)
	if !h.modules.rows["indexers"].State.On || len(h.audit.snapshot()) != 1 {
		t.Errorf("stored %+v, and the security log has %+v", h.modules.rows, h.audit.snapshot())
	}
	if logs := h.logs.String(); strings.Contains(logs, `"level":"ERROR"`) || !strings.Contains(logs, modulesPath) {
		t.Errorf("the log is %s", logs)
	}
}

// Another person switches during the wait, so this answer would describe a change that
// not every process knows yet.
func TestSwitchModuleSaysWhenSomebodyElseSwitchedIt(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.modules.switchAgain = true
	response := h.putJSON(t, indexersPath, `{"enabled":true}`, cookie)
	if response.Code != http.StatusConflict || errorCode(t, response) != codeModuleSwitchedAgain {
		t.Errorf("switch = %d %s, want 409 %s", response.Code, response.Body, codeModuleSwitchedAgain)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
}

// The module can go off after the check of the route and before the call.
func TestARefusalOfTheGateIsNoInternalError(t *testing.T) {
	refused := fmt.Errorf("module %q: %w", "trial", core.ErrModuleOff)
	unknown := fmt.Errorf("module %q: %w: %w: %w", "trial", core.ErrModuleOff, core.ErrModuleStateUnknown, errors.New("the database is gone"))
	for name, test := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"off":                       {refused, http.StatusNotFound, codeModuleDisabled},
		"no answer of the database": {unknown, http.StatusServiceUnavailable, codeUnavailable},
	} {
		if status, code := errorClass(test.err); status != test.status || code != test.code {
			t.Errorf("%s = %d %s, want %d %s", name, status, code, test.status, test.code)
		}
	}
}

// Somebody who may only search needs to know whether the page for it exists, and no more.
func TestModulesForTheMenuOfSomebodyElse(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	account := h.store.accounts["alice"].ID
	for _, name := range []string{"indexers", "needy"} {
		if got := h.putJSON(t, modulesPath+"/"+name, `{"enabled":true}`, cookie); got.Code != http.StatusOK {
			t.Fatalf("turn on %s: %d %s", name, got.Code, got.Body)
		}
	}
	row := h.modules.rows["indexers"] // An older version turned it off, and did not know needy.
	row.State = core.ModuleState{Change: row.State.Change + 1}
	h.modules.rows["indexers"] = row
	h.authorization.permissions[account] = []core.Permission{core.PermissionDownloadsManage}
	sender := h.request(t, http.MethodGet, modulesPath, "", cookie)
	h.authorization.permissions[account] = []core.Permission{core.PermissionReleasesSearch}
	list := h.request(t, http.MethodGet, modulesPath, "", cookie)
	const want = `{"items":[{"name":"indexers","enabled":false},{"name":"trial","enabled":false},{"name":"needy","enabled":false}]}`
	if list.Code != http.StatusOK || strings.TrimSpace(list.Body.String()) != want {
		t.Errorf("list = %d %s, want %s", list.Code, list.Body, want)
	}
	if sender.Code != http.StatusOK || sender.Body.String() != list.Body.String() {
		t.Errorf("with downloads.manage, the list = %d %s", sender.Code, sender.Body)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), list.Body.Bytes(), "#/components/schemas/ModulesResponse")
	if got := h.putJSON(t, indexersPath, `{"enabled":true}`, cookie); got.Code != http.StatusForbidden || h.modules.rows["indexers"].State.On {
		t.Errorf("a switch = %d", got.Code)
	}
}
