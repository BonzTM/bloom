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
	"github.com/BonzTM/bloom/internal/trail"
)

const testTrailManagerID = "44444444-4444-4444-8444-444444444444"

// trailRequests holds one request of alice that failed at a download manager.
type trailRequests struct {
	requests []core.MediaRequest
	err      error
}

func (f *trailRequests) ListRequests(_ context.Context, filter core.RequestListFilter) ([]core.MediaRequest, error) {
	var found []core.MediaRequest
	for _, request := range f.requests {
		if request.Kind == *filter.Kind && request.ProviderID == filter.ProviderID &&
			(filter.RequesterID == "" || filter.RequesterID == request.RequesterID) {
			found = append(found, request)
		}
	}
	return found, f.err
}

func (f *trailRequests) TrailItems(
	ctx context.Context, viewer core.TrailViewer, title core.TrailTitle, limit int,
) ([]core.TrailItem, error) {
	filter := core.RequestListFilter{Kind: &title.Kind, Provider: title.Provider, ProviderID: title.ProviderID, PageSize: limit}
	filter, err := core.ScopeRequestList(viewer.AccountID, viewer.Approver, filter)
	if err != nil {
		return nil, err
	}
	requests, err := f.ListRequests(ctx, filter)
	items := make([]core.TrailItem, 0, len(requests))
	for _, request := range requests {
		items = append(items, core.TrailItem{
			RequestID: request.ID, Title: request.Title, Year: 1999, Requester: "alice", Status: request.Status, Seasons: []int{},
			Steps: []core.TrailStep{{Name: core.StepRequested, At: &request.CreatedAt}, {Name: core.StepSent}, {Name: core.StepFailed, At: &request.UpdatedAt}},
		})
	}
	return items, err
}

func (*trailRequests) RecordedSteps(context.Context, []string) (map[string][]core.TrailStep, error) {
	return map[string][]core.TrailStep{closingRequestID: {{
		Name: core.StepSendFailed, At: new(time.Date(2027, 1, 1, 13, 0, 0, 0, time.UTC)), Failure: core.TrailRefused,
		Connection: &core.Connection{Kind: core.ConnectionDownloadManager, ID: testTrailManagerID, Name: "Films"},
	}}}, nil
}

func serveTrail(t *testing.T, store *trailRequests, kind, id, accountID string, permission core.Permission) *httptest.ResponseRecorder {
	t.Helper()
	service, err := trail.NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	service.Join([]core.TrailSource{store})
	server := &Server{logger: slog.New(slog.DiscardHandler), trails: service}
	request := requestWithAccount(t, http.MethodGet, "/trail", "", permission)
	request = request.WithContext(context.WithValue(request.Context(), accountKey, core.Account{ID: accountID}))
	request.SetPathValue("kind", kind)
	request.SetPathValue("provider", "tmdb")
	request.SetPathValue("provider_id", id)
	recorder := httptest.NewRecorder()
	server.handleTitleTrail(recorder, request)
	return recorder
}

// Spec 0006, OP-2. The access matrix and the engine suite prove it with the real parts.
func TestTitleTrailShowsNamesOnlyToApprovers(t *testing.T) {
	const other = "55555555-5555-4555-8555-555555555555"
	store := &trailRequests{requests: []core.MediaRequest{{
		ID: closingRequestID, Kind: core.MediaKindMovie, ProviderID: "603", Title: "Film", RequesterID: testRequestAccountID,
		Status: core.RequestFailed, CreatedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2027, 1, 1, 14, 0, 0, 0, time.UTC),
	}}}
	for name, test := range map[string]struct {
		kind, id, account string
		permission        core.Permission
		status            int
		names             bool
	}{
		"requester":         {"movie", "603", testRequestAccountID, core.PermissionRequestsReadOwn, http.StatusOK, false},
		"another member":    {"movie", "603", other, core.PermissionRequestsReadOwn, http.StatusNotFound, false},
		"approver":          {"movie", "603", other, core.PermissionRequestsApprove, http.StatusOK, true},
		"another title":     {"movie", "604", other, core.PermissionRequestsApprove, http.StatusNotFound, false},
		"series":            {"series", "603", other, core.PermissionRequestsApprove, http.StatusNotFound, false},
		"no kind of title":  {"book", "603", other, core.PermissionRequestsApprove, http.StatusNotFound, false},
		"no identification": {"movie", "x", other, core.PermissionRequestsApprove, http.StatusNotFound, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := serveTrail(t, store, test.kind, test.id, test.account, test.permission)
			if got.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", got.Code, test.status, got.Body)
			}
			for _, secret := range []string{"alice", "Films", testTrailManagerID} {
				if strings.Contains(got.Body.String(), secret) != test.names {
					t.Errorf("the answer has %q = %t, want %t", secret, !test.names, test.names)
				}
			}
			if test.status != http.StatusOK {
				return
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), got.Body.Bytes(), "#/components/schemas/TitleTrail")
			var body struct {
				Items []struct{ Steps []map[string]any }
			}
			if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			steps := body.Items[0].Steps
			if len(steps) != 4 || steps[0]["at"] != "2027-01-01T12:00:00Z" || steps[1]["failure"] != "refused" {
				t.Errorf("steps = %v", steps)
			}
			if _, timed := steps[2]["at"]; timed {
				t.Errorf("a step without a time has one: %v", steps[2])
			}
		})
	}
}

func TestTitleTrailHidesAnInternalError(t *testing.T) {
	store := &trailRequests{err: errors.New("disk is away")}
	got := serveTrail(t, store, "movie", "603", testRequestAccountID, core.PermissionRequestsReadOwn)
	if got.Code != http.StatusInternalServerError || strings.Contains(got.Body.String(), "disk") {
		t.Errorf("answer = %d %s", got.Code, got.Body)
	}
}
