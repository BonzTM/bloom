//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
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

var (
	menuPattern    = regexp.MustCompile(`to: "(/[^"]*)"`)
	headingPattern = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)
)

// checkPages: a browser loads every page of the menu as the owner. Each page has a
// heading, and Bloom answers all that the page asks for.
func checkPages(ctx context.Context, t *testing.T, s *site, _ *upgrade) {
	t.Helper()
	menu, err := os.ReadFile(filepath.Join(*source, "web/src/app/nav-model.ts"))
	if err != nil {
		t.Fatal(err)
	}
	pages := []string{"/"}
	for _, match := range menuPattern.FindAllStringSubmatch(string(menu), -1) {
		pages = append(pages, match[1])
	}
	slices.Sort(pages)
	pages = slices.Compact(pages)
	if len(pages) < 10 {
		t.Fatalf("found %d pages in the menu, want all", len(pages))
	}
	lines := make([]string, len(pages))
	var group sync.WaitGroup
	slots := make(chan struct{}, 4) // Each browser needs a few hundred megabytes.
	for index, page := range pages {
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			heading, problem := s.load(ctx, t, page)
			lines[index] = page + "\t" + heading + "\t" + problem
			if problem != "" {
				t.Errorf("page %s: %s", page, problem)
			}
		})
	}
	group.Wait()
	if err := os.WriteFile(filepath.Join(s.evidence, "pages.tsv"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// load opens one page behind a proxy that adds the session of the owner. It
// returns the heading, and what is wrong.
func (s *site) load(ctx context.Context, t *testing.T, page string) (heading, problem string) {
	t.Helper()
	target, err := url.Parse(s.bloom.URL)
	if err != nil {
		return "", err.Error()
	}
	var mu sync.Mutex
	var failed []string
	asked := 0
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Header.Set("Cookie", s.api.Cookie())
		},
		ModifyResponse: func(r *http.Response) error {
			mu.Lock()
			defer mu.Unlock()
			if strings.HasPrefix(r.Request.URL.Path, "/api/") {
				asked++
			}
			if r.StatusCode >= http.StatusBadRequest {
				failed = append(failed, fmt.Sprintf("%s %s: %d", r.Request.Method, r.Request.URL.Path, r.StatusCode))
			}
			return nil
		},
	}
	front := httptest.NewServer(proxy)
	defer front.Close()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, *browser, "--headless", "--no-sandbox", "--disable-gpu", "--user-data-dir="+t.TempDir(),
		"--virtual-time-budget=8000", "--dump-dom", front.URL+page)
	command.WaitDelay = 5 * time.Second
	document, err := command.Output()
	if err != nil {
		return "", fmt.Sprintf("the browser: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	match := headingPattern.FindSubmatch(document)
	switch {
	case len(failed) > 0:
		problem = strings.Join(failed, ", ")
	case asked == 0:
		problem = "the page asked Bloom for nothing"
	case match == nil:
		problem = "no heading"
	}
	if match != nil {
		heading = strings.TrimSpace(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(string(match[1]), ""))
	}
	return heading, problem
}
