//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// step is what a person does on a page: fill a field, by its label, or press a button or a
// link, by its name. Shows is the text that then appears, before the next step.
type step struct{ Field, Value, Press, Shows string }

// drivePage has the app in a frame and does the steps there, each as soon as its field or
// button can be used. It writes how far it came, and where the app stands.
const drivePage = `<!doctype html><body><iframe width="1400" height="1400" src="%s"></iframe><script>
const steps = %s, frame = document.querySelector("iframe");
let done = 0, acted = false;
const named = (root, selector, name) => [...root.querySelectorAll(selector)].find((one) => one.textContent.trim() === name && !one.disabled);
const fill = (root, step) => {
  const label = named(root, "label", step.Field), field = label && root.getElementById(label.htmlFor);
  if (!field || field.disabled) return false;
  const kind = field.tagName === "SELECT" ? "HTMLSelectElement" : "HTMLInputElement";
  const value = field.tagName === "SELECT" ? [...field.options].find((one) => one.textContent === step.Value).value : step.Value;
  Object.getOwnPropertyDescriptor(frame.contentWindow[kind].prototype, "value").set.call(field, value);
  field.dispatchEvent(new frame.contentWindow.Event(field.tagName === "SELECT" ? "change" : "input", { bubbles: true }));
  return true;
};
const press = (root, step) => {
  const button = named(root, "button, a", step.Press);
  if (button) button.click();
  return Boolean(button);
};
setInterval(() => {
  const root = frame.contentDocument, step = steps[done];
  document.body.dataset.address = frame.contentWindow.location.pathname;
  document.body.dataset.done = done;
  if (!step || !root) return;
  acted = acted || (step.Field ? fill(root, step) : !step.Press || press(root, step));
  if (acted && (!step.Shows || root.body.innerText.includes(step.Shows))) { done += 1; acted = false; }
  document.body.dataset.text = root.body.innerText;
}, 100);</script>`

var drivenPattern = regexp.MustCompile(`data-(address|done|text)="([^"]*)"`)

// drive does the steps as the owner in a browser, and returns where the app stands then.
func (s *site) drive(ctx context.Context, t *testing.T, path string, steps []step) (address string) {
	t.Helper()
	target, targetErr := url.Parse(s.bloom.URL)
	script, err := json.Marshal(steps)
	if err != nil || targetErr != nil {
		t.Fatal(err, targetErr)
	}
	mux := http.NewServeMux()
	mux.Handle("/", &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Header.Set("Cookie", s.api.Cookie())
		},
		ModifyResponse: func(r *http.Response) error {
			// Bloom does not allow a frame around its pages. All else of its policy stays.
			r.Header.Del("X-Frame-Options")
			r.Header.Set("Content-Security-Policy", strings.Replace(r.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'", "frame-ancestors 'self'", 1))
			return nil
		},
	})
	mux.HandleFunc("/drive", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if _, writeErr := fmt.Fprintf(w, drivePage, path, script); writeErr != nil {
			t.Error(writeErr)
		}
	})
	front := httptest.NewServer(mux)
	defer front.Close()
	document, err := chrome(ctx, t, front.URL+"/drive", "--window-size=1500,1500", "--dump-dom")
	if err != nil {
		t.Fatal(err)
	}
	driven := map[string]string{}
	for _, match := range drivenPattern.FindAllStringSubmatch(document, -1) {
		driven[match[1]] = html.UnescapeString(match[2])
	}
	if driven["done"] != strconv.Itoa(len(steps)) {
		t.Fatalf("the browser did %s of the %d steps %+v, and shows %q", driven["done"], len(steps), steps, driven["text"])
	}
	return driven["address"]
}

// TestSearchPage is the proof for IX-4 and IX-5 of spec 0004 in a browser. It has an
// installation of its own, beside the checks of the same things in the API.
func TestSearchPage(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	checks := []struct {
		name string
		run  func(context.Context, *testing.T, *site)
	}{{"add-a-site", checkAddSitePage}, {"search", checkSearchPage}, {"sites", checkSitesPage}, {"no-answer", checkNoAnswerPage}}
	ctx := expect(t, len(checks)*len(strings.Split(*engines, ",")), 6*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, engine+"-search-page", *binary)
			s.switchModule(ctx, t, "indexers", true)
			for name, path := range map[string]string{"Empty": "/empty", "Broken": "/broken", "Silent": "/silent"} {
				s.do(ctx, t, http.StatusCreated, "page-site-"+name, http.MethodPost, "/indexers/sites", s.newIndexer(name, "newznab", path+"/api", standin.IndexerKey), nil)
			}
			s.indexer.Trouble(true)
			for _, check := range checks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

// checkAddSitePage: IX-4. A wrong key, a web page, and the wrong protocol each say why, and
// then the same form saves the right site.
func checkAddSitePage(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	save := func(field, value, shows string) []step {
		return []step{{Field: field, Value: value}, {Press: "Check and save", Shows: shows}}
	}
	first := []step{
		{Press: "Add site"},
		{Press: "A site with an API"},
		{Field: "Kind", Value: "Usenet (Newznab)"},
		{Field: "Name", Value: "Three"},
		{Field: "Address", Value: s.indexer.URL + "/three/api"},
	}
	s.drive(ctx, t, "/admin/indexers", slices.Concat(first,
		save("API key", "not-the-key", "refuses this API key"), []step{{Field: "API key", Value: standin.IndexerKey}},
		save("Address", s.indexer.URL+"/page/api", "web page"),
		save("Address", s.indexer.URL+"/torznab/api", "the other kind"),
		save("Address", s.indexer.URL+"/three/api", "Saved Three.")))
	if site := s.indexerNamed(ctx, t, "Three"); site.Address != s.indexer.URL+"/three/api" || !site.HasAPIKey {
		t.Errorf("Bloom has the site %+v", site)
	}
}

// checkSearchPage: IX-5. Four sites have 3 results, none, a failure, and no answer.
func checkSearchPage(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	address := s.drive(ctx, t, "/releases", []step{{Field: "Search for", Value: "ubuntu"}, {Press: "Search", Shows: "Results for ubuntu"}})
	id, ok := strings.CutPrefix(address, "/releases/")
	if !ok {
		t.Fatalf("after the search the app is at %s", address)
	}
	s.searchEnded(ctx, t, id)
	s.pageHas(ctx, t, "search", address, []string{
		"Three\n3 results", "Empty\nNothing found", "Broken\nFailed\nIt does not answer.", "Silent\nFailed\nIt took too long to answer.",
		"Release 3\nThree", "Release 2\nThree", "Release 1\nThree",
	}, "No site answered.")
}

func (s *site) searchEnded(ctx context.Context, t *testing.T, id string) {
	t.Helper()
	s.wait(ctx, t, shortPass, "the search is finished", func(context.Context) error {
		var search releaseSearch
		if s.do(ctx, t, http.StatusOK, "page-search", http.MethodGet, "/indexers/searches/"+id, nil, &search); !search.Finished {
			return fmt.Errorf("it is %+v", search)
		}
		return nil
	})
}

// pageHas opens a page as the owner, and looks for these lines. It keeps the text as evidence.
func (s *site) pageHas(ctx context.Context, t *testing.T, name, path string, want []string, never string) {
	t.Helper()
	document, failed, err := s.browse(ctx, t, s.api.Cookie(), path, "--dump-dom")
	text := strings.Join(visibleText(document), "\n")
	if writeErr := os.WriteFile(filepath.Join(s.evidence, name+"-page.txt"), []byte(text), 0o600); err != nil || writeErr != nil || len(failed) > 0 {
		t.Errorf("the page %s: %v, %v, and these requests failed: %q", path, err, writeErr, failed)
	}
	for _, line := range want {
		if !strings.Contains(text, line) {
			t.Errorf("the page %s does not show %q: %q", path, line, text)
		}
	}
	if strings.Contains(text, never) {
		t.Errorf("the page %s shows %q: %q", path, never, text)
	}
}

// checkSitesPage: the list names each site that fails, and why.
func checkSitesPage(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.pageHas(ctx, t, "sites", "/admin/indexers", []string{
		"Broken\nDoes not work", "The site does not answer.", "Silent\nDoes not work", "The site took too long to answer.", "Three\nWorks", "Empty\nWorks",
	}, "No site yet")
}

// checkNoAnswerPage: IX-5. Only the sites that fail are on, so nobody knows whether there is
// something.
func checkNoAnswerPage(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	for _, name := range []string{"Three", "Empty"} {
		s.do(ctx, t, http.StatusOK, "page-off-"+name, http.MethodPut, "/indexers/sites/"+s.indexerNamed(ctx, t, name).ID+"/enabled", object{"enabled": false}, nil)
	}
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "page-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "ubuntu"}, &search)
	s.searchEnded(ctx, t, search.ID)
	s.pageHas(ctx, t, "no-answer", "/releases/"+search.ID, []string{"No site answered."}, "Nothing found")
}
