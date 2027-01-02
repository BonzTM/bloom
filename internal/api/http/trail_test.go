package http

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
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

// TitleDownloads has one failed download for the film, and one that the site did not give.
func (*trailRequests) TitleDownloads(_ context.Context, title core.TrailTitle, _ []int, _ int) ([]core.TrailDownload, bool, error) {
	if title.Kind != core.MediaKindMovie || title.ProviderID != "603" && title.ProviderID != "700" {
		return nil, false, nil
	}
	moment := time.Date(2027, 1, 1, 15, 0, 0, 0, time.UTC)
	return core.TrailDownloadsOf([]core.Download{
		{
			ID: testTrailDownloadID, AccountID: testTrailSenderID, AccountName: "sender-bob", ClientID: testTrailClientID, ClientName: "My SABnzbd",
			Phase: core.DownloadFollowing, JobID: "the-job", CreatedAt: moment, IntentAt: moment.Add(time.Minute), EndedAt: moment.Add(time.Hour),
			Look:    core.DownloadLook{State: core.DownloadFailed, At: moment.Add(2 * time.Hour), Location: "/the/folder", Failure: "words of the client"},
			Release: core.DownloadRelease{Name: "The.Release", SiteID: testTrailSiteID, SiteName: "My site", Title: core.DownloadSubject{Kind: core.MediaKindMovie, TMDBID: 603, Name: "Film", Year: 1999}},
		},
		{
			ID: testTrailDownloadID, AccountID: testTrailSenderID, AccountName: "sender-bob", ClientID: testTrailClientID, ClientName: "My SABnzbd", Phase: core.DownloadNotAccepted, Reason: "site_gone",
			CreatedAt: moment, UpdatedAt: moment.Add(time.Minute), Release: core.DownloadRelease{Name: "The.Release", SiteID: testTrailSiteID, SiteName: "My site"},
		},
	}), false, nil
}

const (
	testTrailDownloadID = "66666666-6666-4666-8666-666666666666"
	testTrailClientID   = "77777777-7777-4777-8777-777777777777"
	testTrailSiteID     = "88888888-8888-4888-8888-888888888888"
	testTrailSenderID   = "99999999-9999-4999-8999-999999999999"
)

// Spec 0006, OP-2: what each person sees of the downloads, searched in the whole answer. Nobody
// learns here who sent one, or the words of the client.
func TestTitleTrailShowsDownloadsByPermission(t *testing.T) {
	const other = "55555555-5555-4555-8555-555555555555"
	store := &trailRequests{requests: []core.MediaRequest{{ID: closingRequestID, Kind: core.MediaKindMovie, ProviderID: "603", Title: "Film", RequesterID: testRequestAccountID, Status: core.RequestProcessing}}}
	connections := []string{testTrailClientID, "My SABnzbd", testTrailSiteID, "My site"}
	names := []string{testTrailDownloadID, "The.Release", "/the/folder"}
	never := []string{"sender-bob", testTrailSenderID, "words of the client", "the-job"}
	for name, test := range map[string]struct {
		id, account string
		permissions []core.Permission
		status      int
		visible     []string
	}{
		"requester":                         {"603", testRequestAccountID, []core.Permission{core.PermissionRequestsReadOwn}, http.StatusOK, nil},
		"requester who manages downloads":   {"603", testRequestAccountID, []core.Permission{core.PermissionRequestsReadOwn, core.PermissionDownloadsManage}, http.StatusOK, nil},
		"another member":                    {"603", other, []core.Permission{core.PermissionRequestsReadOwn}, http.StatusNotFound, nil},
		"another who manages downloads":     {"603", other, []core.Permission{core.PermissionRequestsReadOwn, core.PermissionDownloadsManage}, http.StatusNotFound, nil},
		"approver":                          {"603", other, []core.Permission{core.PermissionRequestsApprove}, http.StatusOK, connections},
		"approver who manages downloads":    {"603", other, []core.Permission{core.PermissionRequestsApprove, core.PermissionDownloadsManage}, http.StatusOK, slices.Concat(connections, names)},
		"member, a title without a request": {"700", testRequestAccountID, []core.Permission{core.PermissionRequestsReadOwn}, http.StatusNotFound, nil},
		"approver, the same title":          {"700", other, []core.Permission{core.PermissionRequestsApprove}, http.StatusOK, connections},
	} {
		got := serveTrail(t, store, "movie", test.id, test.account, test.permissions...)
		text := got.Body.String()
		if got.Code != test.status {
			t.Errorf("%s: status = %d, want %d: %s", name, got.Code, test.status, text)
			continue
		}
		for _, word := range slices.Concat(connections, names, never) {
			if want := slices.Contains(test.visible, word); strings.Contains(text, word) != want {
				t.Errorf("%s: the answer has %q = %t", name, word, !want)
			}
		}
		if test.status != http.StatusOK {
			if strings.Contains(text, "download") {
				t.Errorf("%s: %s", name, text)
			}
			continue
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), got.Body.Bytes(), "#/components/schemas/TitleTrail")
		for _, step := range []string{`"step":"download_failed","at":"2027-01-01T16:00:00Z"`, `"step":"download_not_sent","at":"2027-01-01T15:01:00Z","failure":"not_found"`} {
			if !strings.Contains(text, step) {
				t.Errorf("%s: no %s in %s", name, step, text)
			}
		}
	}
}

func serveTrail(t *testing.T, store *trailRequests, kind, id, accountID string, permission ...core.Permission) *httptest.ResponseRecorder {
	t.Helper()
	service, err := trail.NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	service.Join([]core.TrailSource{store}, store)
	server := &Server{logger: slog.New(slog.DiscardHandler), trails: service}
	request := requestWithAccount(t, http.MethodGet, "/trail", "", permission...)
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
