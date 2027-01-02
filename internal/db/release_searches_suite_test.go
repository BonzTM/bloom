package db_test

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func runReleaseSearchEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	store, err := db.NewReleaseSearchStore(pool, driver)
	if err != nil {
		t.Fatal(err)
	}
	// Each test has its own account, because the running searches of an account count together.
	searcher := func(t *testing.T) string {
		t.Helper()
		id := newSuiteID(t)
		if err := accounts.CreateAccount(t.Context(), core.Account{ID: id, Username: "searcher-" + id, CreatedAt: siteStart}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for name, test := range map[string]func(*testing.T, db.ReleaseSearchStore, string){
		"release search keeps its sites and results": testReleaseSearchResults,
		"release search counts the running ones":     testRunningReleaseSearches,
		"release search counts many at once":         testReleaseSearchesAtOnce,
		"release search ends after a day":            testForgottenReleaseSearches,
	} {
		t.Run(name, func(t *testing.T) { test(t, store, searcher(t)) })
	}
	t.Run("release search goes with its account", func(t *testing.T) {
		account := searcher(t)
		search := createReleaseSearch(t, store, account, siteStart)
		if _, err := pool.ExecContext(t.Context(), "DELETE FROM accounts WHERE id = '"+account+"'"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.GetReleaseSearch(t.Context(), search.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("GetReleaseSearch = %v", err)
		}
	})
}

func newSuiteID(t *testing.T) string {
	t.Helper()
	id, err := core.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func createReleaseSearch(t *testing.T, store db.ReleaseSearchStore, accountID string, at time.Time) core.ReleaseSearch {
	t.Helper()
	season := 1
	search := core.ReleaseSearch{
		ID: newSuiteID(t), AccountID: accountID, CreatedAt: at, EndsAt: at.Add(40 * time.Second),
		Query: core.ReleaseQuery{Kind: core.ReleaseSeries, Text: "Zoë", TVDBID: "1", Season: &season},
		Sites: []core.ReleaseSearchSite{
			{Position: 0, SiteID: newSuiteID(t), SiteName: "First", State: core.ReleaseSearchRunning},
			{Position: 1, SiteID: newSuiteID(t), SiteName: "Second", State: core.ReleaseSearchRunning},
		},
	}
	if err := store.CreateReleaseSearch(t.Context(), search); err != nil {
		t.Fatalf("CreateReleaseSearch: %v", err)
	}
	return search
}

func releaseOf(search core.ReleaseSearch, position, index int, title string, published time.Time) core.StoredRelease {
	site, seeders := search.Sites[position], 7
	return core.StoredRelease{
		ID: core.ReleaseID(search.ID, core.ReleaseNumber(position, index)), SiteID: site.SiteID, SiteName: site.SiteName,
		Protocol: core.IndexerTorznab, Title: title, Size: 5 << 32, PublishedAt: published, FoundAt: siteStart,
		Fingerprint: "print", Ref: core.ReleaseRef{SiteID: site.SiteID, Sealed: core.NewSecretText("\x00\x01\xff")},
		Categories: []int{5000, 5040}, Seeders: &seeders, Seeding: core.Seeding{Time: 72 * time.Hour, Percent: 110},
	}
}

func testReleaseSearchResults(t *testing.T, store db.ReleaseSearchStore, accountID string) {
	t.Helper()
	search := createReleaseSearch(t, store, accountID, siteStart)
	old, late, undated := releaseOf(search, 0, 0, "old", siteStart.Add(-time.Hour)), releaseOf(search, 0, 1, "late", siteStart), releaseOf(search, 0, 2, "undated", time.Time{})
	same := releaseOf(search, 1, 0, "same time", siteStart)
	first, second := search.Sites[0], search.Sites[1]
	first.State, first.Skipped = core.ReleaseSearchDone, map[core.IndexerSkip]int{core.IndexerSkipLink: 2}
	if err := store.FinishReleaseSearchSite(t.Context(), search.ID, first, []core.StoredRelease{old, late, undated}); err != nil {
		t.Fatal(err)
	}
	again := search.Sites[0]
	again.State = core.ReleaseSearchStopped
	until := siteStart.Add(time.Hour)
	second.State, second.Reason, second.Host, second.Until = core.ReleaseSearchLimit, "why", "files.test", &until
	if err := errors.Join(
		store.FinishReleaseSearchSite(t.Context(), search.ID, again, []core.StoredRelease{old}), // too late
		store.FinishReleaseSearchSite(t.Context(), search.ID, second, []core.StoredRelease{same}),
	); err != nil {
		t.Fatal(err)
	}
	first.Found, second.Found, second.Skipped = 3, 1, map[core.IndexerSkip]int{}
	search.Sites = []core.ReleaseSearchSite{first, second}
	if got, err := store.GetReleaseSearch(t.Context(), search.ID); err != nil || !reflect.DeepEqual(got, search) {
		t.Errorf("GetReleaseSearch = %+v, %v; want %+v", got, err, search)
	}
	pages := make([]core.StoredRelease, 0, 4)
	var after *core.ReleaseCursor
	for range 4 {
		page, err := store.ListReleases(t.Context(), search.ID, after, 1)
		if err != nil || len(page) != 1 {
			t.Fatalf("page after %+v: %d results, %v", after, len(page), err)
		}
		pages = append(pages, page...)
		_, number, err := core.ParseReleaseID(page[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		after = &core.ReleaseCursor{PublishedAt: page[0].PublishedAt, Number: number}
	}
	if want := []core.StoredRelease{late, same, old, undated}; !reflect.DeepEqual(pages, want) {
		t.Errorf("the pages are %+v, want %+v", pages, want)
	}
	if got, err := store.GetRelease(t.Context(), search.ID, core.ReleaseNumber(1, 0)); err != nil || !reflect.DeepEqual(got, same) {
		t.Errorf("GetRelease = %+v, %v", got, err)
	}
	if _, err := store.GetRelease(t.Context(), search.ID, 77); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("an unknown result: %v", err)
	}
}

func testRunningReleaseSearches(t *testing.T, store db.ReleaseSearchStore, accountID string) {
	t.Helper()
	at := siteStart.Add(time.Hour)
	var last core.ReleaseSearch
	for range core.MaxRunningReleaseSearches {
		last = createReleaseSearch(t, store, accountID, at)
	}
	next := last
	next.ID = newSuiteID(t)
	if err := store.CreateReleaseSearch(t.Context(), next); !errors.Is(err, core.ErrTooManyReleaseSearches) {
		t.Errorf("one search too many: %v", err)
	}
	for _, site := range last.Sites {
		site.State = core.ReleaseSearchDone
		if err := store.FinishReleaseSearchSite(t.Context(), last.ID, site, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreateReleaseSearch(t.Context(), next); err != nil {
		t.Errorf("after one is finished: %v", err)
	}
	createReleaseSearch(t, store, accountID, at.Add(time.Minute)) // The others are over by time.
}

// Somebody clicks fast, or has a script. Only three searches may start.
func testReleaseSearchesAtOnce(t *testing.T, store db.ReleaseSearchStore, accountID string) {
	t.Helper()
	first := createReleaseSearch(t, store, accountID, siteStart.Add(-time.Hour)) // It is over by time.
	const many = 12
	failures := make([]error, many)
	var group sync.WaitGroup
	for index := range failures {
		search := first
		search.ID, search.CreatedAt, search.EndsAt = newSuiteID(t), siteStart, siteStart.Add(40*time.Second)
		group.Go(func() { failures[index] = store.CreateReleaseSearch(t.Context(), search) })
	}
	group.Wait()
	started := 0
	for _, err := range failures {
		if err == nil {
			started++
		} else if !errors.Is(err, core.ErrTooManyReleaseSearches) {
			t.Errorf("CreateReleaseSearch = %v", err)
		}
	}
	if started != core.MaxRunningReleaseSearches {
		t.Errorf("%d of %d searches started, want %d", started, many, core.MaxRunningReleaseSearches)
	}
}

func testForgottenReleaseSearches(t *testing.T, store db.ReleaseSearchStore, accountID string) {
	t.Helper()
	at := siteStart.Add(48 * time.Hour)
	search := createReleaseSearch(t, store, accountID, at)
	site := search.Sites[0]
	site.State = core.ReleaseSearchDone
	if err := store.FinishReleaseSearchSite(t.Context(), search.ID, site, []core.StoredRelease{releaseOf(search, 0, 0, "one", at)}); err != nil {
		t.Fatal(err)
	}
	left := func(age time.Duration) (results int, text string, err error) {
		t.Helper()
		if err = store.ForgetReleaseSearches(t.Context(), at.Add(age)); err != nil {
			t.Fatal(err)
		}
		page, err := store.ListReleases(t.Context(), search.ID, nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		got, err := store.GetReleaseSearch(t.Context(), search.ID)
		return len(page), got.Query.Text, err
	}
	if results, text, err := left(24*time.Hour - time.Second); results != 1 || !strings.HasPrefix(text, "Zo") || err != nil {
		t.Errorf("before a day is over: %d results, %q, %v", results, text, err)
	}
	if results, text, err := left(24 * time.Hour); results != 0 || text != "" || err != nil {
		t.Errorf("after a day: %d results, %q, %v", results, text, err)
	}
	if _, _, err := left(7 * 24 * time.Hour); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("after a week: %v", err)
	}
}
