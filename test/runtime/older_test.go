//go:build runtime

package runtime_test

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// The list of routes comes from the API contract of the older version. Its source is no
// list: some routes write their path there, and some have a name for it.
var (
	contractPath   = regexp.MustCompile(`^  (\S+):\s*$`)
	contractMethod = regexp.MustCompile(`^    (get|put|post|patch|delete):\s*$`)
)

// olderRoutes are the method and the path below /api/v1 of each route of the older version.
func olderRoutes(t *testing.T) [][2]string {
	t.Helper()
	contract, err := os.ReadFile(*routes)
	if err != nil {
		t.Fatal(err)
	}
	var found [][2]string
	route, ours := "", false
	lines := bufio.NewScanner(bytes.NewReader(contract))
	for lines.Scan() {
		if path := contractPath.FindStringSubmatch(lines.Text()); path != nil {
			route, ours = strings.CutPrefix(path[1], "/api/v1/")
		} else if method := contractMethod.FindStringSubmatch(lines.Text()); method != nil && ours {
			found = append(found, [2]string{strings.ToUpper(method[1]), "/" + route})
		}
	}
	if err := lines.Err(); err != nil || len(found) < 100 {
		t.Fatalf("found %d routes of the older version (%v), want its complete list", len(found), err)
	}
	return found
}

// olderHas tells whether the older version has a route, by its path below /api/v1. It can
// have everything that the running version has: the version before a change is a recent one.
func olderHas(t *testing.T, path string) bool {
	t.Helper()
	return slices.ContainsFunc(olderRoutes(t), func(route [2]string) bool { return route[1] == path })
}

// keepsSessions tells whether the running version stores what a site changes in a cookie.
// No route shows it, so the table does.
func (s *site) keepsSessions(ctx context.Context, t *testing.T) bool {
	t.Helper()
	_, exists := s.snapshot(ctx, t)[unsavedTable]
	return exists
}

const oldCookieSite = "Old site with a cookie"

// fillSession leaves a site that has changed its cookie. The definitions must be there.
func (s *site) fillSession(ctx context.Context, t *testing.T) {
	t.Helper()
	if !s.keepsSessions(ctx, t) {
		return
	}
	body := s.newDefinedSite(ctx, t, standin.CookieSiteID, oldCookieSite, standin.RotatingCookiePath)
	body["settings"] = object{"cookie": standin.RotatingCookie, "useragent": "A browser"}
	s.do(ctx, t, http.StatusCreated, "old-cookie-site", http.MethodPost, "/indexers/sites", body, nil)
}

// checkStoredSession: the site takes each cookie only once, so the newer version can only
// reach it with the one that the older version stored.
func checkStoredSession(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	if _, exists := state.before[unsavedTable]; !exists {
		t.Log("the older version stores no session")
		return
	}
	site := s.indexerNamed(ctx, t, oldCookieSite)
	s.do(ctx, t, http.StatusOK, "session-after-upgrade", http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil, nil)
	if old := s.indexer.VisitsWithOldCookie(); old != 0 {
		t.Errorf("%d visits had a cookie that the site had changed", old)
	}
}
