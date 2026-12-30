package http

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const closingRequestID = "33333333-3333-4333-8333-333333333333"

func closingServer(t *testing.T, status core.RequestStatus) (*Server, *requestHandlerStore, *recordingAudit) {
	t.Helper()
	store := &requestHandlerStore{created: core.MediaRequest{
		ID: closingRequestID, Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "11",
		Title: "Film", RequesterID: testRequestAccountID, ProfileID: testRequestProfileID, Status: status,
	}}
	audit := &recordingAudit{}
	return newRequestHandlerServer(newHandlerRequestServiceWithStore(t, store), audit), store, audit
}

func serveClosing(
	t *testing.T, handler http.HandlerFunc, method, path string, permissions ...core.Permission,
) *httptest.ResponseRecorder {
	t.Helper()
	request := requestWithAccount(t, method, path, "", permissions...)
	request.SetPathValue("id", closingRequestID)
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	return recorder
}

func TestCancelRequestHandler(t *testing.T) {
	server, _, audit := closingServer(t, core.RequestPending)
	recorder := serveClosing(t, server.handleCancelRequest, http.MethodPost, "/cancel", core.PermissionRequestsReadOwn)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("cancel = %d: %s", recorder.Code, recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/MediaRequest")
	if events := audit.snapshot(); len(events) != 1 || events[0].Action != "request.cancel" {
		t.Fatalf("audit = %+v", events)
	}
	again := serveClosing(t, server.handleCancelRequest, http.MethodPost, "/cancel", core.PermissionRequestsReadOwn)
	if again.Code != http.StatusConflict {
		t.Fatalf("second cancel = %d, want 409", again.Code)
	}
}

func TestDeleteRequestHandler(t *testing.T) {
	server, store, _ := closingServer(t, core.RequestAvailable)
	if got := serveClosing(t, server.handleDeleteRequest, http.MethodDelete, "/", core.PermissionRequestsApprove); got.Code != http.StatusNoContent {
		t.Fatalf("delete = %d: %s", got.Code, got.Body.String())
	}
	if len(store.deleted) != 1 {
		t.Fatalf("deleted = %v", store.deleted)
	}
	server, _, audit := closingServer(t, core.RequestProcessing)
	if got := serveClosing(t, server.handleDeleteRequest, http.MethodDelete, "/", core.PermissionRequestsApprove); got.Code != http.StatusConflict {
		t.Fatalf("delete processing = %d, want 409", got.Code)
	}
	if events := audit.snapshot(); len(events) != 1 || events[0].Action != "request.delete" {
		t.Fatalf("audit = %+v", events)
	}
}

func TestRequestersAndAllowanceMatchTheContract(t *testing.T) {
	server, store, _ := closingServer(t, core.RequestPending)
	store.allowance = core.RequestAllowance{Movies: core.NewQuotaAllowance(5, 7*24*3600*1e9, 2)}
	requesters := serveClosing(t, server.handleListRequesters, http.MethodGet, "/", core.PermissionRequestsApprove)
	assertJSONMatchesSchema(t, loadOpenAPI(t), requesters.Body.Bytes(), "#/components/schemas/RequestersResponse")
	allowance := serveClosing(t, server.handleRequestAllowance, http.MethodGet, "/", core.PermissionRequestsCreate)
	want := `{"movies":{"limit":5,"used":2,"remaining":3,"period_days":7},"seasons":null}`
	if got := strings.TrimSpace(allowance.Body.String()); got != want {
		t.Fatalf("allowance = %s, want %s", got, want)
	}
	exempt := serveClosing(t, server.handleRequestAllowance, http.MethodGet, "/", core.PermissionRequestsCreate, core.PermissionRequestsApprove)
	if got := strings.TrimSpace(exempt.Body.String()); got != `{"movies":null,"seasons":null}` {
		t.Fatalf("approver allowance = %s", got)
	}
}

func TestCreateRequestReportsAnAvailableTitle(t *testing.T) {
	store := &requestHandlerStore{
		profile:   core.RequestProfile{ID: testRequestProfileID, Kinds: []core.MediaKind{core.MediaKindMovie}},
		createErr: fmt.Errorf("create: %w", core.ErrAlreadyAvailable),
	}
	server := newRequestHandlerServer(newHandlerRequestServiceWithStore(t, store), &recordingAudit{})
	body := `{"kind":"movie","provider_id":"11","profile_id":"` + testRequestProfileID + `","seasons":[]}`
	recorder := httptest.NewRecorder()
	server.handleCreateRequest(recorder, requestWithAccount(t, http.MethodPost, "/api/v1/requests", body, core.PermissionRequestsCreate))
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), `"code":"title_already_available"`) {
		t.Fatalf("create = %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestParseRequestFilterKindAndSort(t *testing.T) {
	filter, err := parseRequestFilter(httptest.NewRequest(http.MethodGet, "/?kind=series&sort=oldest&status=cancelled", nil))
	if err != nil || filter.Kind == nil || *filter.Kind != core.MediaKindSeries || !filter.OldestFirst ||
		filter.Status == nil || *filter.Status != core.RequestCancelled {
		t.Fatalf("filter = %+v, %v", filter, err)
	}
	for _, query := range []string{"kind=music", "sort=title", "status=gone"} {
		if _, err := parseRequestFilter(httptest.NewRequest(http.MethodGet, "/?"+query, nil)); err == nil {
			t.Errorf("parseRequestFilter accepted %q", query)
		}
	}
}

func TestCloseRequestHandler(t *testing.T) {
	server, _, audit := closingServer(t, core.RequestProcessing)
	request := requestWithAccount(t, http.MethodPost, "/close", `{"reason":"Never released"}`, core.PermissionRequestsApprove)
	request.SetPathValue("id", closingRequestID)
	recorder := httptest.NewRecorder()
	server.handleCloseRequest(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"decision_reason":"Never released"`) {
		t.Fatalf("close = %d: %s", recorder.Code, recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/MediaRequest")
	if events := audit.snapshot(); len(events) != 1 || events[0].Action != "request.close" {
		t.Fatalf("audit = %+v", events)
	}
	again := serveClosing(t, server.handleCloseRequest, http.MethodPost, "/close", core.PermissionRequestsApprove)
	if again.Code != http.StatusConflict {
		t.Fatalf("second close = %d, want 409", again.Code)
	}
}
