package http

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

// AC-11: the days are whole local days, and a day before the record has no total.
func TestCatalogGrowthReportsWholeLocalDays(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	server := catalogGrowthServer(now)
	recorder := requestCatalogGrowth(server, catalogTestServerID, "days=3&tz=Etc/GMT-13")
	// Thirteen hours east it is already the 28th, and the record began there at 01:00.
	for _, want := range []string{
		`{"date":"2026-09-26","total":null,"added":0,"removed":null}`,
		`{"date":"2026-09-27","total":null,"added":2,"removed":null}`,
		`{"date":"2026-09-28","total":12,"added":0,"removed":0}`,
		`"recorded_from":"2026-09-27T12:00:00Z"`,
	} {
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("status = %d, body = %s, want %s", recorder.Code, recorder.Body.String(), want)
		}
	}
}

func TestCatalogGrowthRejectsBadInput(t *testing.T) {
	t.Parallel()
	server := catalogGrowthServer(time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC))
	for name, test := range map[string]struct{ serverID, query, field string }{
		"days out of range": {catalogTestServerID, "days=0", "days"},
		"unknown zone":      {catalogTestServerID, "tz=Nowhere/City", "tz"},
		"reversed range":    {catalogTestServerID, "from=2026-09-02&to=2026-09-01", "from"},
		"server not a UUID": {"x", "days=3", "media_server_id"},
	} {
		recorder := requestCatalogGrowth(server, test.serverID, test.query)
		if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), `"field":"`+test.field+`"`) {
			t.Errorf("%s: status = %d, body = %s", name, recorder.Code, recorder.Body.String())
		}
	}
}

func catalogGrowthServer(now time.Time) *Server {
	return &Server{catalog: fakeCatalogReader{now: now}, clock: testutil.NewFakeClock(now), logger: slog.New(slog.DiscardHandler)}
}

func requestCatalogGrowth(server *Server, serverID, query string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/growth?"+query, nil)
	request.SetPathValue("id", serverID)
	request.SetPathValue("library_id", catalogTestLibraryID)
	recorder := httptest.NewRecorder()
	server.handleCatalogGrowth(recorder, request)
	return recorder
}

// AC-13: the growth of a library is for people who may read everyone's statistics.
func TestCatalogGrowthNeedsItsPermission(t *testing.T) {
	h := newAuthorityHarness(t)
	deps := h.deps()
	deps.Catalog = fakeCatalogReader{now: h.clock.Now()}
	h.handler = New(config.HTTPConfig{WriteTimeout: 10 * time.Second, MaxBodyBytes: 1 << 16}, deps).Handler()
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{
		Name: "own", Permissions: []core.Permission{core.PermissionStatsReadOwn},
	}, owner), http.StatusCreated, "")
	h.addAccount("member", "own")
	path := "/api/v1/media-servers/" + catalogTestServerID + "/libraries/" + catalogTestLibraryID + "/growth?days=3"
	h.want(h.call(http.MethodGet, path, nil, owner), http.StatusOK, "")
	h.want(h.call(http.MethodGet, path, nil, h.login("member")), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodGet, path, nil, nil), http.StatusUnauthorized, codeUnauthorized)
}
