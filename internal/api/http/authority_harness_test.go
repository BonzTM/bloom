package http

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/accountmedia"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/testutil"
)

const (
	authorityPassword  = "a long enough passphrase"
	authorityOwnerRole = "00000000-0000-4000-8000-000000000001"
	authorityMember    = "00000000-0000-4000-8000-000000000002"
	authorityServerID  = "33333333-3333-4333-8333-333333333333"
)

// fakeMediaAuthenticator stands in for a media server's password check.
type fakeMediaAuthenticator struct {
	users map[string]core.MediaUser
	err   error
	calls int
	// disabled answers the periodic status check; statusErr makes it fail.
	disabled     map[string]bool
	statusErr    error
	statusChecks int
	// during runs while the password is checked.
	during func()
}

func (f *fakeMediaAuthenticator) MediaUserStatuses(context.Context, string) (map[string]bool, error) {
	f.statusChecks++
	statuses := map[string]bool{"someone-else": false}
	for _, user := range f.users {
		statuses[user.ID] = f.disabled[user.ID]
	}
	return statuses, f.statusErr
}

func (f *fakeMediaAuthenticator) AuthenticateUser(_ context.Context, _, username, password string) (core.MediaUser, error) {
	f.calls++
	if f.during != nil {
		f.during()
	}
	if f.err != nil {
		return core.MediaUser{}, f.err
	}
	user, ok := f.users[username]
	if !ok || password != authorityPassword {
		return core.MediaUser{}, &core.CredentialFailure{Reason: core.CredentialBadPassword}
	}
	return user, nil
}

type authorityServers struct {
	*fakeMediaServerService
	h *authorityHarness
}

func (authorityServers) FindUserByName(context.Context, string, string) (core.MediaUser, bool, bool, error) {
	return core.MediaUser{}, false, true, nil
}

func (s authorityServers) FindUserByID(_ context.Context, _, id string) (core.MediaUser, bool, bool, error) {
	if s.h.duringLookup != nil {
		s.h.duringLookup()
	}
	return core.MediaUser{ID: id, Name: "name-" + id}, true, true, nil
}

// authorityHarness runs the real handlers, rules, and session store on SQLite.
// Every response is checked against the OpenAPI document.
type authorityHarness struct {
	t        *testing.T
	pool     *sql.DB
	handler  http.Handler
	document openAPIDocument
	audit    *recordingAudit
	metrics  *countingMetrics
	media    *fakeMediaAuthenticator
	logs     *strings.Builder
	accounts core.AccountStore
	mail     *contactMail
	admin    core.AdminAccountStore
	clock    *testutil.FakeClock
	// duringLookup runs while the media server is asked about a user.
	duringLookup func()
}

// migratedDatabase has no record. To migrate one for each test takes longer than the test.
var migratedDatabase = testutil.NewFileTemplate(func(path string) error {
	pool, err := openAuthorityDatabase(context.Background(), path)
	if err != nil {
		return err
	}
	return errors.Join(db.Migrate(context.Background(), pool, config.DriverSQLite), pool.Close())
})

func openAuthorityDatabase(ctx context.Context, path string) (*sql.DB, error) {
	return db.Open(ctx, config.DatabaseConfig{
		Driver: config.DriverSQLite, DSN: "file:" + path,
		MaxOpenConns: 2, MaxIdleConns: 2, ConnMaxLifetime: time.Hour, ConnMaxIdleTime: time.Hour,
	}, slog.New(slog.DiscardHandler))
}

func newAuthorityHarness(t *testing.T) *authorityHarness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bloom.db")
	migratedDatabase.Copy(t, path)
	pool, err := openAuthorityDatabase(t.Context(), path)
	if err != nil {
		t.Fatalf("open SQLite: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	h := &authorityHarness{
		t: t, pool: pool, document: loadOpenAPI(t), audit: &recordingAudit{}, metrics: &countingMetrics{},
		media: &fakeMediaAuthenticator{users: map[string]core.MediaUser{}}, logs: &strings.Builder{},
		clock: testutil.NewFakeClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)),
	}
	h.handler = New(config.HTTPConfig{WriteTimeout: 10 * time.Second, MaxBodyBytes: 1 << 16}, h.deps()).Handler()
	h.addServer(authorityServerID, "Living Room")
	return h
}

func (h *authorityHarness) deps() Deps {
	h.t.Helper()
	const driver = config.DriverSQLite
	accounts, identities, err := db.NewAccountStores(h.pool, driver)
	h.must(err)
	admin, err := db.NewAdminAccountStore(h.pool, driver)
	h.must(err)
	reader, err := db.NewAccountAdminReader(h.pool, driver)
	h.must(err)
	authorizer, roles, err := db.NewAuthorizationStores(h.pool, driver)
	h.must(err)
	authority, err := db.NewAuthorityStore(h.pool, driver, db.OIDCState{}, h.clock)
	h.must(err)
	identity, err := core.NewMediaIdentityProvider(authority, authority, h.media, h.clock)
	h.must(err)
	statuses, err := core.NewMediaStatusKeeper(h.media, authority, h.clock, slog.New(slog.DiscardHandler))
	h.must(err)
	guard, err := core.NewMediaSessionGuard(authority, statuses, h.clock)
	h.must(err)
	linkReader, matcher, err := db.NewAccountMediaUserStores(h.pool, driver)
	h.must(err)
	servers := newFakeMediaServerService()
	links, err := accountmedia.NewService(accountmedia.Dependencies{
		Reader: linkReader, Matcher: matcher, Links: authority, Accounts: accounts,
		Servers: authorityServers{servers, h}, Clock: h.clock, Logger: slog.New(slog.DiscardHandler), Metrics: noMatchMetrics{},
	})
	h.must(err)
	logger := slog.New(slog.NewJSONHandler(h.logs, nil))
	store, err := db.NewSessionStore(h.pool, driver, nil, logger, h.clock)
	h.must(err)
	ownSessions, err := db.NewAccountSessionStore(h.pool, driver, h.clock)
	h.must(err)
	signupHelp, err := db.NewSignupHelpStore(h.pool, driver)
	h.must(err)
	authConfig := newAuthHarnessConfig(nil)
	h.mail = &contactMail{}
	h.accounts, h.admin = accounts, admin
	return Deps{
		Routes: apiRouteInventory,
		Logger: logger, Metrics: h.metrics, Readiness: telemetry.NewReadiness(true), Pinger: h.pool,
		Identity: core.NewLocalIdentityProvider(identities), Accounts: accounts, Authorizer: authorizer, Roles: roles,
		AccountAdmin: reader, MediaServerReader: servers, MediaServerManager: servers, AccountMediaUsers: links,
		MediaSessions: guard, MediaIdentity: identity, MediaSignIn: authority, SignupHelp: signupHelp, RoleManager: authority, AccountRoles: authority,
		Contacts: newTestContacts(h), AccountDiscord: authority,
		ProblemReports: newTestProblemReports(h),
		AccountManager: authority, OwnAccounts: authority, OwnSessions: ownSessions, APIKeys: authority, Sessions: newSessionManager(authConfig, store),
		Audit: h.audit, AuditCorrelationKey: []byte("0123456789abcdef0123456789abcdef"), Clock: h.clock, Auth: authConfig,
	}
}

type noMatchMetrics struct{}

func (noMatchMetrics) IncMediaUserMatch(string) {}

func (h *authorityHarness) must(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatalf("build authority harness: %v", err)
	}
}

func (h *authorityHarness) addServer(id, name string) {
	h.t.Helper()
	_, writer, err := db.NewMediaServerStores(h.pool, config.DriverSQLite)
	h.must(err)
	now := h.clock.Now()
	h.must(writer.CreateMediaServer(h.t.Context(), core.MediaServerRecord{
		ID: id, Kind: core.MediaServerKindJellyfin, Name: name, BaseURL: "https://media.example.test",
		CreatedAt: now, UpdatedAt: now, CredentialCiphertext: []byte("sealed"),
	}))
}

func (h *authorityHarness) addAccount(username, role string) core.Account {
	h.t.Helper()
	account, err := core.NewManagedAccount(username, authorityPassword, h.clock.Now())
	h.must(err)
	h.must(h.admin.CreateAccountWithRole(h.t.Context(), account, role))
	return account
}

// call sends one request and checks the response against the OpenAPI document.
func (h *authorityHarness) call(method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	h.t.Helper()
	header := http.Header{}
	if cookie != nil {
		header.Set("Cookie", cookie.Name+"="+cookie.Value)
	}
	return h.callWith(method, path, body, header)
}

// callWith sends more headers, such as an API key.
func (h *authorityHarness) callWith(method, path string, body any, header http.Header) *httptest.ResponseRecorder {
	h.t.Helper()
	var payload string
	if body != nil {
		encoded, err := json.Marshal(body)
		h.must(err)
		payload = string(encoded)
	}
	request := httptest.NewRequestWithContext(h.t.Context(), method, path, strings.NewReader(payload))
	request.RemoteAddr = "192.0.2.10:1234"
	request.Header.Set("User-Agent", "Test Browser")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	maps.Copy(request.Header, header)
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)
	h.assertDocumented(request, recorder)
	return recorder
}

func (h *authorityHarness) assertDocumented(request *http.Request, recorder *httptest.ResponseRecorder) {
	h.t.Helper()
	method, path := request.Method, request.URL.Path
	pattern := inventoryPattern(apiRouteInventory, path)
	if h.document.validator.Paths.Value(path) != nil {
		pattern = path // a fixed path next to one with a placeholder
	}
	item := h.document.validator.Paths.Find(pattern)
	if item == nil || item.GetOperation(method) == nil {
		h.t.Fatalf("%s %s is not documented", method, pattern)
	}
	response := item.GetOperation(method).Responses.Status(recorder.Code)
	if response == nil && limitOfAnAPIKey(request, recorder) {
		assertJSONMatchesSchema(h.t, h.document, recorder.Body.Bytes(), errorSchema)
		return
	}
	if response == nil {
		h.t.Fatalf("%s %s answered an undocumented %d: %s", method, pattern, recorder.Code, recorder.Body)
	}
	media := response.Value.Content.Get("application/json")
	if media == nil {
		if recorder.Body.Len() != 0 {
			h.t.Fatalf("%s %s %d has an undocumented body: %s", method, pattern, recorder.Code, recorder.Body)
		}
		return
	}
	if recorder.Code >= http.StatusBadRequest {
		assertJSONMatchesSchema(h.t, h.document, recorder.Body.Bytes(), errorSchema)
		return
	}
	assertJSONMatchesSchema(h.t, h.document, recorder.Body.Bytes(), media.Schema.Ref)
}

// limitOfAnAPIKey: the contract describes the limits of a key once, for every operation.
// So nobody else may get that answer where the operation does not name it.
func limitOfAnAPIKey(request *http.Request, recorder *httptest.ResponseRecorder) bool {
	var failure struct{ Code string }
	seconds, err := strconv.Atoi(recorder.Header().Get("Retry-After"))
	return recorder.Code == http.StatusTooManyRequests && len(presentedAPIKeys(request.Header)) > 0 &&
		err == nil && seconds > 0 && json.Unmarshal(recorder.Body.Bytes(), &failure) == nil && failure.Code == codeRateLimited
}

func TestOnlyAKeyGetsTheUndocumentedLimit(t *testing.T) {
	t.Parallel()
	key, cookie := http.Header{"X-Api-Key": {"bloom_x"}}, http.Header{"Cookie": {"bloom_session=x"}}
	for name, test := range map[string]struct {
		header      http.Header
		status      int
		body, retry string
		want        bool
	}{
		"a key":          {key, 429, `{"code":"rate_limited"}`, "60", true},
		"a session":      {cookie, 429, `{"code":"rate_limited"}`, "60", false},
		"nobody":         {nil, 429, `{"code":"rate_limited"}`, "60", false},
		"another code":   {key, 429, `{"code":"unavailable"}`, "60", false},
		"no time":        {key, 429, `{"code":"rate_limited"}`, "", false},
		"another status": {key, 503, `{"code":"rate_limited"}`, "60", false},
	} {
		request, recorder := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), httptest.NewRecorder()
		request.Header = test.header
		if test.retry != "" {
			recorder.Header().Set("Retry-After", test.retry)
		}
		recorder.Code = test.status
		recorder.Body.WriteString(test.body)
		if got := limitOfAnAPIKey(request, recorder); got != test.want {
			t.Errorf("%s: %t, want %t", name, got, test.want)
		}
	}
}

func (h *authorityHarness) want(recorder *httptest.ResponseRecorder, status int, code string) *httptest.ResponseRecorder {
	h.t.Helper()
	got := ""
	if status >= http.StatusBadRequest {
		got = decodeEnvelope(h.t, recorder).Code
	}
	if recorder.Code != status || got != code {
		h.t.Fatalf("response = %d %q, want %d %q: %s", recorder.Code, got, status, code, recorder.Body)
	}
	return recorder
}

func (h *authorityHarness) login(username string) *http.Cookie {
	h.t.Helper()
	recorder := h.call(http.MethodPost, "/api/v1/auth/login", loginRequest{Username: username, Password: authorityPassword}, nil)
	return sessionCookie(h.t, h.want(recorder, http.StatusOK, ""))
}

func (h *authorityHarness) mediaLogin(username, password string) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.call(http.MethodPost, "/api/v1/auth/media-servers/"+authorityServerID+"/login",
		loginRequest{Username: username, Password: password}, nil)
}

func (h *authorityHarness) enableMediaSignIn(owner *http.Cookie, roleID string) {
	h.t.Helper()
	h.want(h.call(http.MethodPut, "/api/v1/media-servers/"+authorityServerID+"/sign-in",
		map[string]any{"enabled": true, "match_usernames": false, "default_role_id": roleID}, owner), http.StatusOK, "")
}

func decodeBody[T any](t *testing.T, recorder *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode %s: %v", recorder.Body, err)
	}
	return value
}

// assertNoSecrets proves that neither stream recorded a credential.
func (h *authorityHarness) assertNoSecrets(secrets ...string) {
	h.t.Helper()
	streams := h.logs.String() + fmt.Sprintf("%+v", h.audit.snapshot())
	for _, secret := range secrets {
		if strings.Contains(streams, secret) {
			h.t.Fatalf("logs or audit events contain %q", secret)
		}
	}
}

func (h *authorityHarness) findAudit(action string) telemetry.AuditEvent {
	h.t.Helper()
	for _, event := range h.audit.snapshot() {
		if event.Action == action && event.Result == telemetry.AuditSuccess {
			return event
		}
	}
	h.t.Fatalf("no successful %s audit event in %+v", action, h.audit.snapshot())
	return telemetry.AuditEvent{}
}
