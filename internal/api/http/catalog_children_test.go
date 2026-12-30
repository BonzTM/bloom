package http

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

func catalogFilterRequest(t *testing.T, query string) (core.CatalogItemQuery, int) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/items?"+query, nil)
	request.SetPathValue("id", catalogTestServerID)
	request.SetPathValue("library_id", catalogTestLibraryID)
	parsed, _, fields := catalogItemQuery(request, time.Now())
	return parsed, len(fields)
}

func TestCatalogItemQueryReadsScopeAndNameSearch(t *testing.T) {
	t.Parallel()
	parsed, problems := catalogFilterRequest(t, "scope=titles&q=+Dune+")
	if problems != 0 || !parsed.TitlesOnly || parsed.Name != "Dune" || !parsed.Valid() {
		t.Fatalf("filters = %+v with %d problems", parsed, problems)
	}
	if parsed, problems = catalogFilterRequest(t, "scope=all"); problems != 0 || parsed.TitlesOnly || parsed.Name != "" {
		t.Fatalf("scope=all = %+v with %d problems", parsed, problems)
	}
	for name, query := range map[string]string{
		"unknown scope":   "scope=episodes",
		"repeated scope":  "scope=all&scope=titles",
		"empty search":    "q=",
		"repeated search": "q=a&q=b",
		"long search":     "q=" + strings.Repeat("a", core.MaxCatalogSearchBytes+1),
		"control byte":    "q=a%00b",
		"invalid UTF-8":   "q=%ff",
	} {
		if _, problems = catalogFilterRequest(t, query); problems != 1 {
			t.Errorf("%s: %d problems; want 1", name, problems)
		}
	}
}

func TestCatalogChildCursorBindsParentAndOrdersUnnumberedLast(t *testing.T) {
	t.Parallel()
	number := int32(3)
	items := []core.CatalogItemStats{
		{Item: core.LibraryItem{ItemID: "season-3", IndexNumber: &number}},
		{Item: core.LibraryItem{ItemID: "season-x"}},
		{Item: core.LibraryItem{ItemID: "season-y"}},
	}
	query := core.CatalogChildQuery{MediaServerID: catalogTestServerID, ParentID: "series"}
	for limit, want := range map[int]core.CatalogChildPosition{
		1: {Number: 3, ItemID: "season-3"},
		2: {Number: core.CatalogUnnumbered, ItemID: "season-x"},
	} {
		page, cursor := catalogChildPage(items, limit, query)
		request := httptest.NewRequest(http.MethodGet, "/children?cursor="+cursor, nil)
		after, fields := catalogChildCursor(request, query)
		if len(page) != limit || len(fields) != 0 || after == nil || *after != want {
			t.Fatalf("child cursor after %d = %+v, %+v; want %+v", limit, after, fields, want)
		}
		other := query
		other.ParentID = "another-series"
		if _, fields = catalogChildCursor(request, other); len(fields) != 1 {
			t.Fatalf("mismatched parent fields = %+v", fields)
		}
	}
	if page, cursor := catalogChildPage(items, 3, query); len(page) != 3 || cursor != "" {
		t.Fatalf("last page = %d items, cursor %q", len(page), cursor)
	}
}

func TestCatalogChildrenReportsMissingItemsAndBadCursors(t *testing.T) {
	t.Parallel()
	server := &Server{
		catalog: fakeCatalogReader{}, clock: testutil.NewFakeClock(time.Now()), logger: slog.New(slog.DiscardHandler),
	}
	for _, test := range []struct {
		itemID, query string
		status        int
	}{
		{"missing", "", http.StatusNotFound},
		{"series", "?cursor=" + url.QueryEscape("not base64"), http.StatusUnprocessableEntity},
		{"series", "?limit=101", http.StatusUnprocessableEntity},
	} {
		request := httptest.NewRequest(http.MethodGet, "/children"+test.query, nil)
		request.SetPathValue("id", catalogTestServerID)
		request.SetPathValue("item_id", test.itemID)
		recorder := httptest.NewRecorder()
		server.handleCatalogChildren(recorder, request)
		if recorder.Code != test.status {
			t.Errorf("%s%s = %d; want %d", test.itemID, test.query, recorder.Code, test.status)
		}
	}
}
