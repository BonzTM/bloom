package http

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/metadata/tmdb"
	requestapp "github.com/BonzTM/bloom/internal/request"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/testutil"
)

const (
	testRequestAccountID = "11111111-1111-4111-8111-111111111111"
	testRequestProfileID = "22222222-2222-4222-8222-222222222222"
)

func TestCreateRequestAutoApprovalEmitsCreateAndApproveAudits(t *testing.T) {
	audit := &recordingAudit{}
	provider := &staticRequestMetadata{movie: validRequestMovie()}
	service := newHandlerRequestService(t, provider)
	server := newRequestHandlerServer(service, audit)
	body := `{"kind":"movie","provider_id":"11","profile_id":"` + testRequestProfileID + `","seasons":[]}`
	request := requestWithAccount(t, http.MethodPost, "/api/v1/requests", body, core.PermissionRequestsApprove)
	recorder := httptest.NewRecorder()
	server.handleCreateRequest(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		Status            string `json:"status"`
		RequesterUsername string `json:"requester_username"`
		DecidedBy         string `json:"decided_by_account_id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if created.Status != "approved" || created.RequesterUsername != "alice" || created.DecidedBy != testRequestAccountID {
		t.Fatalf("decided request = %+v, want approved by %s", created, testRequestAccountID)
	}
	events := audit.snapshot()
	if len(events) != 2 {
		t.Fatalf("audit event count = %d, want 2", len(events))
	}
	if events[0].Action != "request.create" || events[1].Action != "request.approve" {
		t.Fatalf("audit actions = %q, %q", events[0].Action, events[1].Action)
	}
	if events[0].Actor != testRequestAccountID || events[1].Actor != testRequestAccountID || events[0].Resource != events[1].Resource {
		t.Fatalf("audit events = %+v", events)
	}
	if events[0].RequestID != "request-1" || events[1].RequestID != "request-1" ||
		events[0].Result != telemetry.AuditSuccess || events[1].Result != telemetry.AuditSuccess {
		t.Fatalf("audit results = %+v", events)
	}
}

func TestRequestDecisionResponsesIncludeRequesterUsername(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		approve    bool
		wantStatus core.RequestStatus
	}{
		{name: "approve", approve: true, wantStatus: core.RequestApproved},
		{name: "decline", approve: false, wantStatus: core.RequestDeclined},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store := &requestHandlerStore{created: pendingHandlerRequest()}
			server := newRequestHandlerServer(newHandlerRequestServiceWithStore(t, store), &recordingAudit{})
			request := requestWithAccount(t, http.MethodPost, "/api/v1/requests/"+store.created.ID+"/"+testCase.name, "{}", core.PermissionRequestsApprove)
			request.SetPathValue("id", store.created.ID)
			recorder := httptest.NewRecorder()
			server.handleDecision(recorder, request, testCase.approve)
			assertDecisionResponse(t, recorder, testCase.wantStatus)
		})
	}
}

func pendingHandlerRequest() core.MediaRequest {
	return core.MediaRequest{
		ID: "33333333-3333-4333-8333-333333333333", Kind: core.MediaKindMovie,
		Provider: core.MetadataProviderTMDB, ProviderID: "11", Title: "Film",
		RequesterID: testRequestAccountID, ProfileID: testRequestProfileID, Status: core.RequestPending,
	}
}

func assertDecisionResponse(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus core.RequestStatus) {
	t.Helper()
	var response requestResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode decision response: %v", err)
	}
	if recorder.Code != http.StatusOK || response.Status != wantStatus || response.RequesterUsername != "alice" {
		t.Fatalf("decision response = %d %+v, want status %q and requester alice", recorder.Code, response, wantStatus)
	}
}

func TestRequestProgressEnforcesOwnershipAndReturnsLiveState(t *testing.T) {
	store := &requestHandlerStore{
		profile: core.RequestProfile{ID: testRequestProfileID, DownloadManagerInstance: "Replacement Radarr"},
		created: core.MediaRequest{
			ID: "33333333-3333-4333-8333-333333333333", RequesterID: "99999999-9999-4999-8999-999999999999",
			ProfileID: testRequestProfileID, Status: core.RequestProcessing,
			DownloadManagerID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", DownloadManagerItemID: "77",
		},
	}
	progress := &staticProgressReader{value: core.DownloadProgress{Status: "downloading", Size: 1000, SizeLeft: 250}}
	service := newProgressHandlerService(t, store, progress)
	server := newRequestHandlerServer(service, &recordingAudit{})

	owned := requestWithAccount(t, http.MethodGet, "/api/v1/requests/33333333-3333-4333-8333-333333333333/progress", "")
	owned.SetPathValue("id", "33333333-3333-4333-8333-333333333333")
	ownedRecorder := httptest.NewRecorder()
	server.handleRequestProgress(ownedRecorder, owned)
	if ownedRecorder.Code != http.StatusNotFound || progress.calls != 0 {
		t.Fatalf("foreign progress = %d calls=%d", ownedRecorder.Code, progress.calls)
	}

	approved := requestWithAccount(t, http.MethodGet, owned.URL.Path, "", core.PermissionRequestsApprove)
	approved.SetPathValue("id", "33333333-3333-4333-8333-333333333333")
	approvedRecorder := httptest.NewRecorder()
	server.handleRequestProgress(approvedRecorder, approved)
	if approvedRecorder.Code != http.StatusOK || !strings.Contains(approvedRecorder.Body.String(), `"size_left":250`) || progress.calls != 1 {
		t.Fatalf("approver progress = %d %s calls=%d", approvedRecorder.Code, approvedRecorder.Body.String(), progress.calls)
	}
	if progress.managerID != store.created.DownloadManagerID {
		t.Fatalf("progress manager = %q, want snapshot %q", progress.managerID, store.created.DownloadManagerID)
	}
}

func TestRequestProgressWithoutManagerItemIsNotFound(t *testing.T) {
	store := &requestHandlerStore{
		profile: core.RequestProfile{ID: testRequestProfileID, DownloadManagerInstance: "Main Radarr"},
		created: core.MediaRequest{
			ID: "33333333-3333-4333-8333-333333333333", RequesterID: testRequestAccountID,
			ProfileID: testRequestProfileID, Status: core.RequestApproved,
		},
	}
	service := newProgressHandlerService(t, store, &staticProgressReader{})
	server := newRequestHandlerServer(service, &recordingAudit{})
	request := requestWithAccount(t, http.MethodGet, "/api/v1/requests/33333333-3333-4333-8333-333333333333/progress", "")
	request.SetPathValue("id", "33333333-3333-4333-8333-333333333333")
	recorder := httptest.NewRecorder()
	server.handleRequestProgress(recorder, request)
	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), codeDownloadManagerNotFound) {
		t.Fatalf("progress = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestFailedQuotaDeletionIsAudited(t *testing.T) {
	cases := []struct {
		name, path, action, resource string
		handle                       func(*Server, http.ResponseWriter, *http.Request)
	}{
		{
			name: "role", path: "/api/v1/roles/" + testRequestAccountID + "/request-quota",
			action: "request_quota.role.delete", resource: "role:" + testRequestAccountID,
			handle: (*Server).handleDeleteRoleRequestQuota,
		},
		{
			name: "account", path: "/api/v1/accounts/" + testRequestAccountID + "/request-quota",
			action: "request_quota.account.delete", resource: "account:" + testRequestAccountID,
			handle: (*Server).handleDeleteAccountRequestQuota,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			audit := &recordingAudit{}
			store := &requestHandlerStore{quotaErr: core.ErrNotFound}
			server := newRequestHandlerServer(newQuotaHandlerService(t, store), audit)
			request := requestWithAccount(t, http.MethodDelete, tc.path, "", core.PermissionAdminSettings)
			request.SetPathValue("id", testRequestAccountID)
			recorder := httptest.NewRecorder()
			tc.handle(server, recorder, request)
			if recorder.Code != http.StatusNotFound {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			events := audit.snapshot()
			if len(events) != 1 {
				t.Fatalf("audit event count = %d, want 1", len(events))
			}
			event := events[0]
			if event.Action != tc.action || event.Resource != tc.resource || event.Result != telemetry.AuditFailure ||
				event.Actor != testRequestAccountID || event.RequestID != "request-1" {
				t.Fatalf("audit event = %+v", event)
			}
		})
	}
}

func TestSetQuotaRejectsOmittedFields(t *testing.T) {
	full := map[string]string{
		"movie_limit": "2", "movie_period_days": "7", "season_limit": "4", "season_period_days": "30",
	}
	bodies := map[string]string{"empty": "{}"}
	for omitted := range full {
		var parts []string
		for name, value := range full {
			if name != omitted {
				parts = append(parts, `"`+name+`":`+value)
			}
		}
		bodies["without "+omitted] = "{" + strings.Join(parts, ",") + "}"
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			store := &requestHandlerStore{}
			server := newRequestHandlerServer(newQuotaHandlerService(t, store), &recordingAudit{})
			request := requestWithAccount(t, http.MethodPut, "/api/v1/roles/"+testRequestAccountID+"/request-quota", body, core.PermissionAdminSettings)
			request.SetPathValue("id", testRequestAccountID)
			recorder := httptest.NewRecorder()
			server.handleSetRoleRequestQuota(recorder, request)
			if recorder.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			if store.setRole != nil {
				t.Fatalf("quota was stored from %s: %+v", body, *store.setRole)
			}
		})
	}
}

func TestSetQuotaAcceptsCompleteBody(t *testing.T) {
	store := &requestHandlerStore{}
	server := newRequestHandlerServer(newQuotaHandlerService(t, store), &recordingAudit{})
	body := `{"movie_limit":2,"movie_period_days":7,"season_limit":0,"season_period_days":0}`
	request := requestWithAccount(t, http.MethodPut, "/api/v1/roles/"+testRequestAccountID+"/request-quota", body, core.PermissionAdminSettings)
	request.SetPathValue("id", testRequestAccountID)
	recorder := httptest.NewRecorder()
	server.handleSetRoleRequestQuota(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if store.setRole == nil || store.setRole.Quota.MovieLimit != 2 || store.setRole.Quota.MoviePeriod != 7*24*time.Hour {
		t.Fatalf("stored quota = %+v", store.setRole)
	}
}

func newQuotaHandlerService(t *testing.T, store *requestHandlerStore) *requestapp.Service {
	t.Helper()
	clock := testutil.NewFakeClock(time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC))
	service, err := requestapp.NewService(requestapp.Dependencies{
		Profiles: store, ProfileWriter: store, Requests: store, Usernames: store, RequestWriter: store,
		QuotaReader: store, QuotaWriter: store, QuotaDeleter: store, Closer: store, Requesters: store, Allowances: store,
		Metadata: &staticRequestMetadata{movie: validRequestMovie()}, Clock: clock,
	})
	if err != nil {
		t.Fatalf("new request service: %v", err)
	}
	return service
}

func TestMalformedTMDBTitleReturnsOpaqueProviderFailure(t *testing.T) {
	client := malformedTMDBClient(t)
	t.Run("detail route", func(t *testing.T) {
		server := &Server{logger: slog.New(slog.DiscardHandler), metadataReader: tmdbDetailReader{client}}
		request := requestWithAccount(t, http.MethodGet, "/api/v1/metadata/movies/11", "", core.PermissionRequestsReadOwn)
		request.SetPathValue("id", "11")
		recorder := httptest.NewRecorder()
		server.handleMetadataMovie(recorder, request)
		assertMetadataFailure(t, recorder)
	})
	t.Run("create route", func(t *testing.T) {
		service := newHandlerRequestService(t, client)
		server := newRequestHandlerServer(service, &recordingAudit{})
		body := `{"kind":"movie","provider_id":"11","profile_id":"` + testRequestProfileID + `","seasons":[]}`
		request := requestWithAccount(t, http.MethodPost, "/api/v1/requests", body, core.PermissionRequestsCreate)
		recorder := httptest.NewRecorder()
		server.handleCreateRequest(recorder, request)
		assertMetadataFailure(t, recorder)
	})
}

// tmdbDetailReader serves the title routes straight from a TMDB client.
type tmdbDetailReader struct{ *tmdb.Client }

func (r tmdbDetailReader) MovieDetail(ctx context.Context, _, providerID string) (core.MetadataMovieDetail, error) {
	return r.Client.MovieDetail(ctx, providerID)
}

func (r tmdbDetailReader) SeriesDetail(
	ctx context.Context, _, providerID string, includeSpecials bool,
) (core.MetadataSeriesDetail, error) {
	return r.Client.SeriesDetail(ctx, providerID, includeSpecials)
}

func malformedTMDBClient(t *testing.T) *tmdb.Client {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"id":11,"title":" "}`)); err != nil {
			t.Errorf("write TMDB response: %v", err)
		}
	}))
	t.Cleanup(upstream.Close)
	clock := testutil.NewFakeClock(time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC))
	client, err := tmdb.New(testMetadataReadAccessToken, tmdb.Dependencies{BaseURL: upstream.URL, Clock: clock})
	if err != nil {
		t.Fatalf("new TMDB client: %v", err)
	}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

func assertMetadataFailure(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()
	var response httputil.ErrorResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if recorder.Code != http.StatusBadGateway || response.Code != codeMetadataProviderFailure {
		t.Fatalf("response = %d %+v", recorder.Code, response)
	}
	if response.Message != http.StatusText(http.StatusBadGateway) || strings.Contains(response.Message, core.ErrInvalidArgument.Error()) {
		t.Fatalf("response message = %q", response.Message)
	}
}

func requestWithAccount(t *testing.T, method, path, body string, permissions ...core.Permission) *http.Request {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(request.Context(), accountKey, core.Account{ID: testRequestAccountID, Username: "alice"})
	ctx = context.WithValue(ctx, permissionsKey, permissions)
	ctx = context.WithValue(ctx, requestIDKey, "request-1")
	return request.WithContext(ctx)
}

func newRequestHandlerServer(service *requestapp.Service, audit *recordingAudit) *Server {
	return &Server{
		logger: slog.New(slog.DiscardHandler), maxBodyBytes: 8192, requestService: service,
		audit: audit, auditFailureMetrics: telemetry.NopMetrics{},
	}
}

func newHandlerRequestService(t *testing.T, provider core.MetadataProvider) *requestapp.Service {
	t.Helper()
	store := &requestHandlerStore{profile: core.RequestProfile{ID: testRequestProfileID, Kinds: []core.MediaKind{core.MediaKindMovie}}}
	return newHandlerRequestServiceWithDependencies(t, store, provider)
}

func newHandlerRequestServiceWithStore(t *testing.T, store *requestHandlerStore) *requestapp.Service {
	t.Helper()
	return newHandlerRequestServiceWithDependencies(t, store, &staticRequestMetadata{movie: validRequestMovie()})
}

func newHandlerRequestServiceWithDependencies(
	t *testing.T, store *requestHandlerStore, provider core.MetadataProvider,
) *requestapp.Service {
	t.Helper()
	clock := testutil.NewFakeClock(time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC))
	service, err := requestapp.NewService(requestapp.Dependencies{
		Profiles: store, ProfileWriter: store, Requests: store, Usernames: store, RequestWriter: store,
		QuotaReader: store, QuotaWriter: store, QuotaDeleter: store, Closer: store, Requesters: store, Allowances: store, Metadata: provider, Clock: clock,
	})
	if err != nil {
		t.Fatalf("new request service: %v", err)
	}
	return service
}

type staticProgressReader struct {
	value     core.DownloadProgress
	err       error
	calls     int
	managerID string
}

func (r *staticProgressReader) Progress(_ context.Context, managerID, _ string, _ []int) (core.DownloadProgress, error) {
	r.calls++
	r.managerID = managerID
	return r.value, r.err
}

func newProgressHandlerService(
	t *testing.T, store *requestHandlerStore, progress *staticProgressReader,
) *requestapp.Service {
	t.Helper()
	service, err := requestapp.NewService(requestapp.Dependencies{
		Profiles: store, ProfileWriter: store, Requests: store, Usernames: store, RequestWriter: store,
		QuotaReader: store, QuotaWriter: store, QuotaDeleter: store, Closer: store, Requesters: store, Allowances: store,
		Metadata: &staticRequestMetadata{}, Clock: testutil.NewFakeClock(time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)),
		Progress: progress,
	})
	if err != nil {
		t.Fatalf("new progress request service: %v", err)
	}
	return service
}

type staticRequestMetadata struct {
	movie core.MetadataTitle
	err   error
}

func (m *staticRequestMetadata) Search(context.Context, core.MetadataSearch) (core.MetadataSearchPage, error) {
	return core.MetadataSearchPage{}, m.err
}

func (m *staticRequestMetadata) Movie(context.Context, string) (core.MetadataTitle, error) {
	return m.movie, m.err
}

func (m *staticRequestMetadata) Series(context.Context, string, bool) (core.MetadataSeries, error) {
	return core.MetadataSeries{}, m.err
}

func validRequestMovie() core.MetadataTitle {
	return core.MetadataTitle{
		Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "11", Title: "Film", Year: 2026,
	}
}

type requestHandlerStore struct {
	profile      core.RequestProfile
	created      core.MediaRequest
	cancelEvents []core.RequestEvent
	deleted      []string
	allowance    core.RequestAllowance
	createErr    error
	// quotaErr is what every quota delete answers with; nil means success.
	quotaErr error
	// setRole is the last role quota stored, if any.
	setRole *core.RoleRequestQuota
}

func (s *requestHandlerStore) GetRequestProfile(context.Context, string) (core.RequestProfile, error) {
	return s.profile, nil
}

func (*requestHandlerStore) ListRequestProfiles(context.Context, string, int) ([]core.RequestProfile, error) {
	return nil, nil
}

func (s *requestHandlerStore) CreateRequestProfile(_ context.Context, profile core.RequestProfile) error {
	s.profile = profile
	return nil
}

func (*requestHandlerStore) UpdateRequestProfile(context.Context, core.RequestProfile) error {
	return nil
}

func (*requestHandlerStore) DeleteRequestProfile(context.Context, string) error { return nil }

func (s *requestHandlerStore) GetRequest(context.Context, string) (core.MediaRequest, error) {
	return s.created, nil
}

func (*requestHandlerStore) ListRequests(context.Context, core.RequestListFilter) ([]core.MediaRequest, error) {
	return nil, nil
}

func (*requestHandlerStore) UsernamesByAccountIDs(context.Context, []string) (map[string]string, error) {
	return map[string]string{testRequestAccountID: "alice"}, nil
}

func (s *requestHandlerStore) CreateRequest(
	_ context.Context, request core.MediaRequest, _ time.Time, _ core.RequestAdmission, _ ...core.RequestEvent,
) error {
	if err := core.ValidateMediaRequest(request); err != nil {
		return err
	}
	if s.createErr != nil {
		return s.createErr
	}
	s.created = request
	return nil
}

func (s *requestHandlerStore) TransitionRequest(
	_ context.Context, _ string, from, to core.RequestStatus, actorID, reason string, at time.Time, _ ...core.RequestEvent,
) (core.MediaRequest, error) {
	if s.created.Status != from {
		return core.MediaRequest{}, errors.New("unexpected request transition")
	}
	s.created.Status, s.created.DecidedBy = to, actorID
	s.created.DecisionReason, s.created.UpdatedAt = reason, at
	return s.created, nil
}

func (*requestHandlerStore) GetRoleRequestQuota(context.Context, string) (core.RoleRequestQuota, error) {
	return core.RoleRequestQuota{}, core.ErrNotFound
}

func (*requestHandlerStore) GetAccountRequestQuota(context.Context, string) (core.AccountRequestQuota, error) {
	return core.AccountRequestQuota{}, core.ErrNotFound
}

func (s *requestHandlerStore) SetRoleRequestQuota(_ context.Context, quota core.RoleRequestQuota) error {
	s.setRole = &quota
	return nil
}

func (s *requestHandlerStore) DeleteRoleRequestQuota(context.Context, string) error {
	return s.quotaErr
}

func (*requestHandlerStore) SetAccountRequestQuota(context.Context, core.AccountRequestQuota) error {
	return nil
}

func (s *requestHandlerStore) DeleteAccountRequestQuota(context.Context, string) error {
	return s.quotaErr
}

func (s *requestHandlerStore) CancelRequest(
	_ context.Context, _, actorID string, at time.Time, events ...core.RequestEvent,
) (core.MediaRequest, error) {
	s.created.Status, s.created.DecidedBy, s.created.CancelledAt = core.RequestCancelled, actorID, &at
	s.cancelEvents = events
	return s.created, nil
}

func (s *requestHandlerStore) DeleteRequest(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}

func (*requestHandlerStore) ListRequesters(context.Context, int) ([]core.Requester, error) {
	return []core.Requester{{AccountID: "11111111-1111-4111-8111-111111111111", Username: "alice"}}, nil
}

func (s *requestHandlerStore) RequestAllowance(context.Context, string, time.Time) (core.RequestAllowance, error) {
	return s.allowance, nil
}

func (s *requestHandlerStore) CloseRequest(
	_ context.Context, _, actorID, reason string, at time.Time, events ...core.RequestEvent,
) (core.MediaRequest, error) {
	s.created.Status, s.created.DecidedBy, s.created.DecisionReason, s.created.DecidedAt = core.RequestDeclined, actorID, reason, &at
	s.cancelEvents = events
	return s.created, nil
}
