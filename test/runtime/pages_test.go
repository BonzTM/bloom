//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// page is one page of the older version, as a browser shows it.
type page struct {
	pattern, path string
	visitor       bool // Somebody without a session opens it.
	text          []string
	problem       string
}

// pagePattern finds the pages in the router. The ones below /admin are deeper.
var pagePattern = regexp.MustCompile(`(?m)^( +)path: "([^"]+)"`)

// olderPages returns every page of the older version, with real values for the
// parameters. A page without a value here stops the check.
func (s *site) olderPages(ctx context.Context, t *testing.T) []*page {
	t.Helper()
	source, err := os.ReadFile(*router)
	if err != nil {
		t.Fatal(err)
	}
	library, item := s.jellyfin.FirstItem()
	viewer := s.jellyfin.UserID("Old viewer")
	values := map[string]string{
		"/reset/:code": s.resetPath, "/invite/:code": "/invite/" + s.inviteCode,
		"/browse/*": "/browse/movies/popular", "/people/:id": "/people/3001", "/collections/:id": "/collections/3001",
		"/requests/:kind/:id":                       "/requests/movies/3001",
		"/releases/:id?":                            "/releases",
		"/requests/:kind/:id/steps":                 "/requests/movies/3001/steps",
		"/admin/people/:serverId/:personId":         "/admin/people/" + s.serverID + "/" + viewer,
		"/admin/accounts/:accountId":                "/admin/accounts/" + s.memberID,
		"/admin/playback/watches/:id":               "/admin/playback/watches/" + s.firstID(ctx, t, "/playback/history"),
		"/admin/media-servers/:serverId/exclusions": "/admin/media-servers/" + s.serverID + "/exclusions",
		"/admin/statistics/users/:serverId/:userId": "/admin/statistics/users/" + s.serverID + "/" + viewer,
		"/admin/libraries/:serverId/:libraryId":     "/admin/libraries/" + s.serverID + "/" + library,
		"/admin/libraries/:serverId/items/:itemId":  "/admin/libraries/" + s.serverID + "/items/" + item,
	}
	if olderHas(t, "/problem-reports") {
		values["/problem-reports/:reportId"] = "/problem-reports/" + s.firstID(ctx, t, "/problem-reports")
		values["/confirm-email/:code"] = "/confirm-email/" + s.emailCode
	}
	matches := pagePattern.FindAllStringSubmatch(string(source), -1)
	pages := make([]*page, 0, len(matches)+1)
	pages = append(pages, &page{pattern: "/", path: "/"})
	for _, match := range matches {
		pattern := "/" + strings.TrimPrefix(match[2], "/")
		if len(match[1]) > 8 {
			pattern = "/admin" + pattern
		}
		path, known := values[pattern]
		switch {
		case pattern == "/" || pattern == "/*":
			continue
		case !known && strings.ContainsAny(pattern, ":*"):
			t.Fatalf("no value for the page %s", pattern)
		case !known:
			path = pattern
		}
		visitor := strings.HasPrefix(pattern, "/reset/") || strings.HasPrefix(pattern, "/invite/") || pattern == "/login"
		pages = append(pages, &page{pattern: pattern, path: path, visitor: visitor})
	}
	if len(pages) < 30 {
		t.Fatalf("found %d pages in the router, want all", len(pages))
	}
	return pages
}

// loadAll opens each page in its own browser, a few at a time. On a busy machine a
// browser can end before a late part is there. So it opens a page again, up to
// three times in all, until complete accepts it, and keeps the fullest one.
func (s *site) loadAll(ctx context.Context, t *testing.T, pages []*page, complete func(index, try int) bool) {
	t.Helper()
	var group sync.WaitGroup
	slots := make(chan struct{}, 6) // Each browser needs a few hundred megabytes.
	for index, page := range pages {
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			for try := 1; try <= 3; try++ {
				text, problem := s.load(ctx, t, page)
				if try == 1 || len(text) > len(page.text) {
					page.text, page.problem = text, problem
				}
				if complete(index, try) {
					return
				}
			}
		})
	}
	group.Wait()
}

// load opens one page behind a proxy that adds the session of the owner. It
// returns the lines of its main part, and what is wrong.
func (s *site) load(ctx context.Context, t *testing.T, page *page) (lines []string, problem string) {
	t.Helper()
	cookie := ""
	if !page.visitor {
		cookie = s.api.Cookie()
	}
	document, failed, err := s.browse(ctx, t, cookie, page.path, "--dump-dom")
	if err != nil {
		return nil, fmt.Sprintf("the browser: %v", err)
	}
	if undecided := strings.Count(document, logoMark); undecided > 0 {
		failed = append(failed, fmt.Sprintf("%d logos without an outcome", undecided))
	}
	return visibleText(document), strings.Join(slices.Sorted(slices.Values(failed)), ", ")
}

// browse opens a page with a session and returns what the browser writes, and each
// request that failed.
func (s *site) browse(ctx context.Context, t *testing.T, cookie, path string, options ...string) (output string, failed []string, err error) {
	t.Helper()
	target, err := url.Parse(s.bloom.URL)
	if err != nil {
		return "", nil, err
	}
	var mu sync.Mutex
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Header.Del("Cookie")
			if cookie != "" {
				r.Out.Header.Set("Cookie", cookie)
			}
		},
		ModifyResponse: func(r *http.Response) error {
			mu.Lock()
			defer mu.Unlock()
			if r.StatusCode >= http.StatusBadRequest {
				failed = append(failed, fmt.Sprintf("%s %s: %d", r.Request.Method, r.Request.URL.Path, r.StatusCode))
			}
			return nil
		},
	}
	front := httptest.NewServer(proxy)
	defer front.Close()
	output, err = chrome(ctx, t, front.URL+path, options...)
	mu.Lock()
	defer mu.Unlock()
	return output, slices.Clone(failed), err
}

// chrome opens an address in a new browser and returns what the browser writes.
func chrome(ctx context.Context, t *testing.T, address string, options ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	arguments := slices.Concat([]string{
		"--headless", "--no-sandbox", "--disable-gpu", "--user-data-dir=" + t.TempDir(),
		// The pages name images on a public host, and show a name where a logo does not
		// load. Without these, the lines depend on the internet: no image loads, and
		// each one is tried, also outside the window.
		"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--blink-settings=lazyLoadEnabled=false",
		"--virtual-time-budget=8000",
	}, options, []string{address})
	command := exec.CommandContext(ctx, *browser, arguments...)
	command.WaitDelay = 5 * time.Second
	document, err := command.Output()
	return string(document), err
}

// logoMark is a logo in the place of a name. None can load here, so one that is
// left was not tried yet, and its name would be missing from the comparison.
const logoMark = `class="brand-tile-logo"`

var (
	mainPattern   = regexp.MustCompile(`(?s)<main[^>]*>(.*)</main>`)
	hiddenPattern = regexp.MustCompile(`(?s)<(script|style|svg)[^>]*>.*?</(script|style|svg)>`)
	tagPattern    = regexp.MustCompile(`<[^>]*>`)
)

// visibleText returns the lines of the main part of a page.
func visibleText(document string) []string {
	match := mainPattern.FindStringSubmatch(document)
	if match == nil {
		return nil
	}
	plain := tagPattern.ReplaceAllString(hiddenPattern.ReplaceAllString(match[1], "\n"), "\n")
	var lines []string
	for line := range strings.SplitSeq(html.UnescapeString(plain), "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// clockPattern finds text that changes while time passes: how long ago something
// was, how long a running watch has played, and when it will end.
var clockPattern = regexp.MustCompile(`just now|(\d+ h )?(\d+ min )?\d+ s\b|\d+ min( ago)?|\b\d+m\b|\d+:\d\d(:\d\d)? [AP]M`)

// minutesPattern finds the minutes behind full hours. The hours stay: they are a
// sum of stored watches, and the running one adds only minutes.
var minutesPattern = regexp.MustCompile(`(\d+h) \d+m\b`)

func withoutClock(line string) string {
	return clockPattern.ReplaceAllString(minutesPattern.ReplaceAllString(line, "$1"), "(time)")
}

// changedLines are the lines that a page may lose, as often as they are here, each
// group for its reason.
var changedLines = map[string][]string{
	// The upload that waited is imported now.
	"/admin/imports": {"Waiting", "Cancel", "Bloom export from Stand-in", "0", "0"},
	// The inline request box moved into a modal opened by the hero Request button.
	"/requests/:kind/:id": {"What is missing is already on its way."},
}

// broken returns why the page of the older version is no baseline. Two pages that
// are both missing, both refused or both still loading would look the same.
func (p *page) broken() string {
	allowed := ""
	if p.visitor || p.pattern == "/invite/accepted" {
		allowed = "GET /api/v1/auth/me: 401" // So the app learns that nobody is signed in.
	}
	if p.problem != "" && p.problem != allowed {
		return p.problem
	}
	for _, line := range p.text {
		for _, sign := range []string{"Page not found", "Something went wrong", "Access denied", "Loading", "not available", "could not be", "could not reach"} {
			if strings.HasPrefix(line, sign) || (sign[0] >= 'a' && strings.Contains(line, sign)) {
				return line
			}
		}
	}
	if len(p.text) < 2 {
		return "almost empty"
	}
	return ""
}

// checkOlderPages: every page of the older version still loads, with the same answers
// from Bloom, and has every line that it had. More lines are no loss.
func checkOlderPages(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	after := make([]*page, 0, len(state.pages))
	for _, before := range state.pages {
		after = append(after, &page{pattern: before.pattern, path: before.path, visitor: before.visitor})
	}
	s.loadAll(ctx, t, after, func(index, _ int) bool {
		return after[index].problem == state.pages[index].problem && len(lostLines(state.pages[index], after[index])) == 0
	})
	var report strings.Builder
	for index, before := range state.pages {
		now := after[index]
		fmt.Fprintf(&report, "== %s\n-- before: %s\n%s\n-- after: %s\n%s\n", before.pattern,
			before.problem, strings.Join(before.text, "\n"), now.problem, strings.Join(now.text, "\n"))
		if reason := before.broken(); reason != "" {
			t.Errorf("page %s already shows %q in the older version, so it proves nothing", before.pattern, reason)
		}
		if now.problem != before.problem {
			t.Errorf("page %s has the failures %q, before the upgrade %q", before.pattern, now.problem, before.problem)
		}
		if lost := lostLines(before, now); len(lost) > 0 || len(before.text) == 0 {
			t.Errorf("page %s lost %q of %d lines", before.pattern, lost, len(before.text))
		}
	}
	if err := os.WriteFile(filepath.Join(s.evidence, "pages.txt"), []byte(report.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// lostLines compares how often each line is there, without the clock.
func lostLines(before, after *page) []string {
	left := map[string]int{}
	for _, line := range after.text {
		left[withoutClock(line)]++
	}
	for _, line := range changedLines[before.pattern] {
		left[line]++
	}
	var lost []string
	for _, line := range before.text {
		line = withoutClock(line)
		if left[line]--; left[line] < 0 {
			lost = append(lost, line)
		}
	}
	return lost
}
