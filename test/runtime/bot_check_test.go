//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// botChecks have an installation of their own.
var botChecks = []indexerCheck{
	{"module-on", turnIndexersOn},
	{"without-the-helper", checkBotCheck},
}

func TestBotChecks(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) { runIndexerChecks(t, engine, engine+"-bot-checks", botChecks) })
	}
}

// checkBotCheck: SD-9 without a helper. A bot check appears before a site that works. Bloom
// names it, does not blame the settings, waits only as after any failure, and a site next to it
// goes on. When the check is gone, a test ends the wait.
func checkBotCheck(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	body := s.newDefinedSite(ctx, t, "pagetable", "Checked", standin.CheckedPath)
	s.indexer.BotCheck(true)
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", body); status != http.StatusUnprocessableEntity || refused.Reason != "needs_helper" {
		t.Errorf("a new site behind the check gets %d %+v", status, refused)
	}
	s.indexer.BotCheck(false)
	var saved, beside definedSite
	s.do(ctx, t, http.StatusCreated, "checked-site", http.MethodPost, "/indexers/sites", body, &saved)
	s.do(ctx, t, http.StatusCreated, "checked-beside", http.MethodPost, "/indexers/sites", s.newDefinedSite(ctx, t, "pagetable", "Beside the check", "/pages/pagetable"), &beside)
	search := s.searchChecked(ctx, t)
	if state := search.state("Checked"); state != "site done" {
		t.Errorf("without the check, the site ended with %q", state)
	}

	s.indexer.BotCheck(true)
	if status, refused := s.saveChecked(ctx, t, search.ID); status != http.StatusUnprocessableEntity || refused.Reason != "needs_helper" {
		t.Errorf("a file behind the check gets %d %+v", status, refused)
	}
	failed := s.indexerNamed(ctx, t, "Checked").Failure
	if failed == nil || failed.Reason != "needs_helper" || failed.WaitUntil.Sub(failed.Since) > 90*time.Second {
		t.Errorf("the site says %+v, want needs_helper and a wait of a minute", failed)
	}
	calls := len(s.indexer.Calls("", standin.CheckedPath))
	search = s.searchChecked(ctx, t)
	if state := search.state("Checked"); state != "bloom waits needs_helper" || len(s.indexer.Calls("", standin.CheckedPath)) != calls {
		t.Errorf("while it waits, the search says %q, and the site got %d calls", state, len(s.indexer.Calls("", standin.CheckedPath))-calls)
	}
	if state := search.state("Beside the check"); state != "site done" {
		t.Errorf("the site beside it ended with %q", state)
	}

	s.indexer.BotCheck(false)
	s.do(ctx, t, http.StatusOK, "checked-again", http.MethodPost, "/indexers/sites/"+saved.ID+"/test", nil, nil)
	search = s.searchChecked(ctx, t)
	if state := search.state("Checked"); state != "site done" {
		t.Errorf("after the check, the site ended with %q", state)
	}
	for _, id := range []string{saved.ID, beside.ID} {
		s.do(ctx, t, http.StatusNoContent, "checked-removed", http.MethodDelete, "/indexers/sites/"+id, nil, nil)
	}
}

func (s *site) searchChecked(ctx context.Context, t *testing.T) releaseSearch {
	t.Helper()
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "checked-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "a film"}, &search)
	s.wait(ctx, t, shortPass, "the search beside a bot check is finished", func(ctx context.Context) error {
		err := s.api.Expect(ctx, http.StatusOK, "checked-search-state", http.MethodGet, "/indexers/searches/"+search.ID, nil, &search)
		if err == nil && !search.Finished {
			err = errors.New("not yet")
		}
		return err
	})
	return search
}

// saveChecked saves the first file of the site from a search.
func (s *site) saveChecked(ctx context.Context, t *testing.T, search string) (int, refusal) {
	t.Helper()
	var page struct{ Items []pageResult }
	s.do(ctx, t, http.StatusOK, "checked-results", http.MethodGet, "/indexers/searches/"+search+"/results", nil, &page)
	for _, one := range page.Items {
		if one.SiteName == "Checked" {
			return s.answer(ctx, t, s.api, http.MethodPost, "/indexers/releases/"+one.ID+"/file", nil)
		}
	}
	t.Fatalf("the site has no result in %+v", page.Items)
	return 0, refusal{}
}
