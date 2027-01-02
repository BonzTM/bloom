//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// pageResult is a result of a search, as the API shows it.
type pageResult struct {
	ID, Title   string
	SiteName    string `json:"site_name"`
	Size        int64
	PublishedAt time.Time `json:"published_at"`
	Categories  []int
}

// text writes the result as PageSite.Want has it.
func (r pageResult) text(began time.Time) string {
	date, category := r.PublishedAt.UTC().Format(time.RFC3339), 0
	if r.PublishedAt.After(began.Add(-time.Minute)) {
		date = "now"
	}
	if len(r.Categories) > 0 {
		category = r.Categories[0]
	}
	return fmt.Sprintf("%s|%d|%s|%d", r.Title, r.Size, date, category)
}

// checkPageSites: SD-3 for web pages. Each site shows its list in another way, and the same
// list in a new form gives nothing, which is the control.
func checkPageSites(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	added := map[string]string{}
	for id := range standin.PageSites {
		var saved definedSite
		s.do(ctx, t, http.StatusCreated, "page-site-"+id, http.MethodPost, "/indexers/sites", s.newDefinedSite(ctx, t, id, id, "/pages/"+id), &saved)
		added[id] = saved.ID
	}
	began := time.Now()
	ids := slices.Collect(maps.Keys(standin.PageSites))
	found := s.searchPages(ctx, t, "a film", ids...)
	nothing := s.searchPages(ctx, t, standin.NewLook, ids...)
	for id, site := range standin.PageSites {
		var got []string
		for _, one := range found[id] {
			got = append(got, one.text(began))
		}
		slices.Sort(got)
		if want := slices.Sorted(slices.Values(site.Want)); !slices.Equal(got, want) {
			t.Errorf("%s gives %q, want %q", id, got, want)
		}
		if len(nothing[id]) != 0 {
			t.Errorf("control: %s in its new form gives %+v", id, nothing[id])
		}
		if len(found[id]) > 0 {
			s.savePageFile(ctx, t, id, found[id][0].ID)
		}
		s.do(ctx, t, http.StatusNoContent, "page-site-removed", http.MethodDelete, "/indexers/sites/"+added[id], nil, nil)
	}
}

// searchPages returns the results of each site, by its name. These sites must end as done.
func (s *site) searchPages(ctx context.Context, t *testing.T, words string, done ...string) map[string][]pageResult {
	t.Helper()
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "page-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": words}, &search)
	s.wait(ctx, t, shortPass, "the search of the web pages is finished", func(ctx context.Context) error {
		err := s.api.Expect(ctx, http.StatusOK, "page-search-state", http.MethodGet, "/indexers/searches/"+search.ID, nil, &search)
		if err == nil && !search.Finished {
			err = errors.New("not yet")
		}
		return err
	})
	for _, id := range done {
		if state := search.state(id); state != "site done" {
			t.Errorf("%s ended the search with %q", id, state)
		}
	}
	var page struct{ Items []pageResult }
	s.do(ctx, t, http.StatusOK, "page-results", http.MethodGet, "/indexers/searches/"+search.ID+"/results", nil, &page)
	found := map[string][]pageResult{}
	for _, one := range page.Items {
		found[one.SiteName] = append(found[one.SiteName], one)
	}
	return found
}

// savePageFile: the relative link of the page leads to the file in the same folder.
func (s *site) savePageFile(ctx context.Context, t *testing.T, id, release string) {
	t.Helper()
	want := standin.Torrent
	if id == "pagelinks" {
		link, err := json.Marshal(map[string]string{"magnet": standin.Magnet})
		if err != nil {
			t.Fatal(err)
		}
		want = string(link)
	}
	status, body, err := s.api.Send(ctx, http.MethodPost, "/indexers/releases/"+release+"/file", nil)
	if err != nil || status != http.StatusOK || string(bytes.TrimSpace(body)) != want {
		t.Errorf("the file of %s: %d %q, %v", id, status, body, err)
	}
}
