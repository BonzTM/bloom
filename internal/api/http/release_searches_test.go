package http

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const releaseSearchesPath = "/api/v1/indexers/searches"

var releaseSearchPath = releaseSearchesPath + "/" + strings.TrimPrefix(indexerSitePath, indexerSitesPath+"/")

// fakeReleaseSearches has one search of alice.
type fakeReleaseSearches struct {
	query   core.ReleaseQuery
	account string
	cursor  *core.ReleaseCursor
	err     error
	calls   int
	saved   core.FoundRelease
	savedID string
	file    core.IndexerFile
}

func (f *fakeReleaseSearches) search() core.ReleaseSearch {
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	until := at.Add(time.Hour)
	season := 1
	return core.ReleaseSearch{
		Query: core.ReleaseQuery{Kind: core.ReleaseSeries, Text: "Dark", TVDBID: "334824", Season: &season},
		ID:    strings.TrimPrefix(releaseSearchPath, releaseSearchesPath+"/"), CreatedAt: at,
		Sites: []core.ReleaseSearchSite{
			{SiteID: "55555555-5555-4555-8555-555555555551", SiteName: "Good", State: core.ReleaseSearchDone, Found: 2, Skipped: map[core.IndexerSkip]int{core.IndexerSkipLink: 1}},
			{SiteID: "55555555-5555-4555-8555-555555555552", SiteName: "Failed", State: core.ReleaseSearchFailed, Reason: "timeout"},
			{SiteID: "55555555-5555-4555-8555-555555555553", SiteName: "Full", State: core.ReleaseSearchLimit, Until: &until},
		},
	}
}

func (f *fakeReleaseSearches) Start(_ context.Context, account string, query core.ReleaseQuery) (core.ReleaseSearch, error) {
	f.calls++
	f.account, f.query = account, query
	return f.search(), f.err
}

func (f *fakeReleaseSearches) Get(_ context.Context, account, _ string) (core.ReleaseSearch, error) {
	f.calls++
	f.account = account
	return f.search(), f.err
}

func (f *fakeReleaseSearches) SaveFile(_ context.Context, account, id string) (core.FoundRelease, core.IndexerFile, error) {
	f.calls++
	f.account, f.savedID = account, id
	return f.saved, f.file, f.err
}

func (f *fakeReleaseSearches) List(_ context.Context, account, _ string, after *core.ReleaseCursor, pageSize int) ([]core.StoredRelease, error) {
	f.calls++
	f.account, f.cursor = account, after
	search, seeders := f.search(), 4
	releases := make([]core.StoredRelease, min(pageSize, 2))
	for index := range releases {
		releases[index] = core.StoredRelease{
			ID: core.ReleaseID(search.ID, index), SiteID: search.Sites[0].SiteID, SiteName: "Good", Protocol: core.IndexerTorznab, Title: "Release",
			Size: 5, PublishedAt: search.CreatedAt, Fingerprint: "print-" + indexerSiteKey, Ref: core.ReleaseRef{Sealed: core.NewSecretText(indexerSiteKey)},
			Categories: []int{2000}, Seeders: &seeders,
		}
	}
	return releases, f.err
}

func TestReleaseSearchRoutes(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	const body = `{"kind":"series","text":"Dark","tvdb_id":"334824","season":1,"episode":2}`
	started := h.sendJSON(t, http.MethodPost, releaseSearchesPath, body, cookie)
	if started.Code != http.StatusAccepted {
		t.Fatalf("POST = %d %s", started.Code, started.Body)
	}
	if got := h.releaseSearches.query; got.Kind != core.ReleaseSeries || got.TVDBID != "334824" || *got.Season != 1 || *got.Episode != 2 || h.releaseSearches.account != h.store.accounts["alice"].ID {
		t.Errorf("the search arrived as %+v for %q", got, h.releaseSearches.account)
	}
	state := h.sendJSON(t, http.MethodGet, releaseSearchPath, "", cookie)
	document := loadOpenAPI(t)
	assertJSONMatchesSchema(t, document, state.Body.Bytes(), "#/components/schemas/ReleaseSearch")
	for _, want := range []string{
		`"query":{"kind":"series","text":"Dark","tvdb_id":"334824","season":1}`, `"finished":true,"found":2`, `"expires_at":"2027-01-02T12:00:00Z"`, `"state":"done","from":"site","found":2,"skipped":{"no_link":1}`,
		`"state":"failed","from":"site","reason":"timeout"`, `"state":"daily_limit","from":"bloom","until":"2027-01-01T13:00:00Z"`,
	} {
		if !strings.Contains(state.Body.String(), want) {
			t.Errorf("the search has no %s: %s", want, state.Body)
		}
	}
	page := h.sendJSON(t, http.MethodGet, releaseSearchPath+"/results?page_size=1", "", cookie)
	assertJSONMatchesSchema(t, document, page.Body.Bytes(), "#/components/schemas/ReleasesResponse")
	if strings.Contains(page.Body.String(), indexerSiteKey) || strings.Contains(page.Body.String(), "sealed") || strings.Contains(page.Body.String(), "print-") {
		t.Errorf("the result shows what is not for anybody: %s", page.Body)
	}
	_, rest, _ := strings.Cut(page.Body.String(), `"next_cursor":"`)
	cursor, _, _ := strings.Cut(rest, `"`)
	if next := h.sendJSON(t, http.MethodGet, releaseSearchPath+"/results?cursor="+cursor, "", cookie); next.Code != http.StatusOK || h.releaseSearches.cursor == nil || h.releaseSearches.cursor.PublishedAt.Hour() != 12 {
		t.Errorf("the next page after %q: %d, %+v", cursor, next.Code, h.releaseSearches.cursor)
	}
}

func TestReleaseSearchFailures(t *testing.T) {
	for name, test := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"a field":             {&core.ReleaseQueryError{Field: "year"}, http.StatusUnprocessableEntity, `"field":"year"`},
		"too many":            {fmt.Errorf("start: %w", core.ErrTooManyReleaseSearches), http.StatusTooManyRequests, `"code":"too_many_searches"`},
		"an old one":          {core.ErrReleaseExpired, http.StatusGone, `"code":"search_expired"`},
		"of somebody else":    {core.ErrNotFound, http.StatusNotFound, `"code":"not_found"`},
		"a failure of Bloom":  {errors.New("the database at secret.test"), http.StatusInternalServerError, `"code":"internal"`},
		"the module goes off": {core.ErrModuleOff, http.StatusNotFound, `"code":"module_disabled"`},
	} {
		h, cookie := newIndexerHarness(t)
		h.releaseSearches.err = test.err
		for _, call := range [][3]string{{http.MethodPost, releaseSearchesPath, `{"kind":"text","text":"x"}`}, {http.MethodGet, releaseSearchPath, ""}} {
			if got := h.sendJSON(t, call[0], call[1], call[2], cookie); got.Code != test.status || !strings.Contains(got.Body.String(), test.code) || strings.Contains(got.Body.String(), "secret.test") {
				t.Errorf("%s, %s = %d %s, want %d %s", name, call[0], got.Code, got.Body, test.status, test.code)
			}
		}
	}
	h, cookie := newIndexerHarness(t)
	for _, path := range []string{releaseSearchPath + "/results?cursor=nonsense", releaseSearchPath + "/results?page_size=0", releaseSearchesPath + "/nonsense"} {
		if got := h.sendJSON(t, http.MethodGet, path, "", cookie); got.Code != http.StatusUnprocessableEntity {
			t.Errorf("GET %s = %d %s", path, got.Code, got.Body)
		}
	}
	if h.releaseSearches.calls != 0 {
		t.Errorf("the service got %d calls", h.releaseSearches.calls)
	}
}

// admin.settings alone is not enough to search.
func TestReleaseSearchesNeedTheirPermission(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionAdminSettings}
	for _, call := range [][2]string{{http.MethodPost, releaseSearchesPath}, {http.MethodGet, releaseSearchPath}, {http.MethodGet, releaseSearchPath + "/results"}, {http.MethodPost, releaseFilePath}} {
		h.audit.reset()
		if got := h.sendJSON(t, call[0], call[1], `{"kind":"text","text":"x"}`, cookie); got.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d", call[0], call[1], got.Code)
		}
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Resource != auditResourceReleaseSearches || events[0].Result != telemetry.AuditDenied {
			t.Errorf("%s %s: the security log has %+v", call[0], call[1], events)
		}
		if got := h.sendJSON(t, call[0], call[1], `{"kind":"text","text":"x"}`, nil); got.Code != http.StatusUnauthorized {
			t.Errorf("%s %s as a visitor = %d", call[0], call[1], got.Code)
		}
	}
	if h.releaseSearches.calls != 0 {
		t.Errorf("the service got %d calls", h.releaseSearches.calls)
	}
}
