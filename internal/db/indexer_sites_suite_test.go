package db_test

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

var siteStart = time.Date(2027, 1, 1, 12, 0, 0, 123456000, time.UTC)

func runIndexerSiteEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	store, err := db.NewIndexerSiteStore(pool, driver)
	if err != nil {
		t.Fatalf("NewIndexerSiteStore: %v", err)
	}
	for name, test := range map[string]func(*testing.T, db.IndexerSiteStore){
		"indexer site keeps its settings":              testIndexerSiteSettings,
		"indexer sites in the order of their names":    testIndexerSitePages,
		"indexer site changed by two people":           testIndexerSiteRevision,
		"indexer site called by one of many processes": testIndexerSiteClaims,
		"indexer site says what it offers":             testIndexerSiteAnswers,
		"indexer site that is not valid":               testInvalidIndexerSite,
	} {
		t.Run(name, func(t *testing.T) {
			test(t, store)
			if _, err := pool.ExecContext(t.Context(), "DELETE FROM indexer_sites"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func newIndexerSite(t *testing.T, name string) core.IndexerSiteRecord {
	t.Helper()
	id, err := core.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return core.IndexerSiteRecord{
		ID: id, Protocol: core.IndexerTorznab, Name: name, Address: "https://site.test/api", Revision: 1,
		Capabilities: core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{core.IndexerSearchText: {"q"}}, Categories: []int{2000}},
		CreatedAt:    siteStart, UpdatedAt: siteStart,
	}
}

func createIndexerSite(t *testing.T, store db.IndexerSiteStore, site core.IndexerSiteRecord) {
	t.Helper()
	if err := store.CreateIndexerSite(t.Context(), site); err != nil {
		t.Fatalf("CreateIndexerSite: %v", err)
	}
}

func testIndexerSiteSettings(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	searches, fetches := 5, 2
	site := newIndexerSite(t, "Site Ä")
	site.Hosts, site.SearchesPerDay, site.FetchesPerDay = []string{"files.test", "cdn.test"}, &searches, &fetches
	site.HasAPIKey, site.CredentialCiphertext, site.KeyID = true, []byte{0, 1, 255}, "key"
	createIndexerSite(t, store, site)
	assertIndexerSite(t, store, site)

	site.Protocol, site.Name, site.Address, site.Hosts = core.IndexerNewznab, "Other", "http://10.0.0.5:9117", nil
	site.SearchesPerDay, site.FetchesPerDay, site.Capabilities.Categories = nil, nil, nil
	site.HasAPIKey, site.CredentialCiphertext, site.KeyID = false, nil, ""
	site.Revision, site.UpdatedAt = 2, siteStart.Add(time.Hour)
	if err := store.UpdateIndexerSite(t.Context(), site); err != nil {
		t.Fatalf("UpdateIndexerSite: %v", err)
	}
	site.Hosts = []string{}
	assertIndexerSite(t, store, site)

	again := newIndexerSite(t, "OTHER")
	if err := store.CreateIndexerSite(t.Context(), again); !errors.Is(err, core.ErrAlreadyExists) {
		t.Errorf("the same name in other letters: %v", err)
	}
	again.Name = "Third"
	createIndexerSite(t, store, again)
	again.Name, again.Revision = "oTHER", 2
	if err := store.UpdateIndexerSite(t.Context(), again); !errors.Is(err, core.ErrAlreadyExists) {
		t.Errorf("a change to the same name: %v", err)
	}
}

func assertIndexerSite(t *testing.T, store db.IndexerSiteStore, want core.IndexerSiteRecord) {
	t.Helper()
	got, err := store.GetIndexerSite(t.Context(), want.ID)
	if err != nil {
		t.Fatalf("GetIndexerSite: %v", err)
	}
	same := got.Protocol == want.Protocol && got.Name == want.Name && got.Address == want.Address && slices.Equal(got.Hosts, want.Hosts) &&
		sameLimit(got.SearchesPerDay, want.SearchesPerDay) && sameLimit(got.FetchesPerDay, want.FetchesPerDay) &&
		slices.Equal(got.Capabilities.Categories, want.Capabilities.Categories) &&
		slices.Equal(got.Capabilities.Modes[core.IndexerSearchText], []string{"q"}) && got.HasAPIKey == want.HasAPIKey &&
		slices.Equal(got.CredentialCiphertext, want.CredentialCiphertext) && got.KeyID == want.KeyID && got.Revision == want.Revision &&
		got.CreatedAt.Equal(want.CreatedAt) && got.UpdatedAt.Equal(want.UpdatedAt)
	if !same {
		t.Errorf("stored %+v, want %+v", got, want)
	}
}

func sameLimit(a, b *int) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func testIndexerSitePages(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	for _, name := range []string{"charlie", "Alpha", "bravo"} {
		createIndexerSite(t, store, newIndexerSite(t, name))
	}
	var names []string
	for after := ""; ; {
		page, err := store.ListIndexerSites(t.Context(), after, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, site := range page {
			names = append(names, site.Name)
		}
		after = core.MediaServerNameKey(page[len(page)-1].Name)
	}
	if got := strings.Join(names, ","); got != "Alpha,bravo,charlie" {
		t.Errorf("pages = %s", got)
	}
	if _, err := store.ListIndexerSites(t.Context(), "", 1000); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("a page of 1000: %v", err)
	}
}

func testIndexerSiteRevision(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site := newIndexerSite(t, "Site")
	createIndexerSite(t, store, site)
	var changed atomic.Int32
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			change := site
			change.Revision = 2
			switch err := store.UpdateIndexerSite(t.Context(), change); {
			case err == nil:
				changed.Add(1)
			case !errors.Is(err, core.ErrIndexerSiteChanged):
				t.Errorf("UpdateIndexerSite: %v", err)
			}
		})
	}
	group.Wait()
	if changed.Load() != 1 {
		t.Errorf("%d of 10 changes of one revision passed, want 1", changed.Load())
	}
	if err := store.DeleteIndexerSite(t.Context(), site.ID); err != nil {
		t.Fatal(err)
	}
	site.Revision = 3
	_, getErr := store.GetIndexerSite(t.Context(), site.ID)
	for name, err := range map[string]error{
		"get": getErr, "update": store.UpdateIndexerSite(t.Context(), site), "delete": store.DeleteIndexerSite(t.Context(), site.ID),
	} {
		if !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s of a deleted site: %v", name, err)
		}
	}
}

func testIndexerSiteClaims(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site := newIndexerSite(t, "Site")
	createIndexerSite(t, store, site)
	due := func(since time.Time) bool {
		t.Helper()
		ids, err := store.DueIndexerSites(t.Context(), since)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(ids, site.ID)
	}
	if due(siteStart.Add(-time.Microsecond)) || !due(siteStart) {
		t.Error("a new site must be due from the moment of its first call")
	}
	now := siteStart.Add(time.Hour)
	claim := core.IndexerCallClaim{SiteID: site.ID, Revision: 1, At: now, Until: now.Add(time.Minute), QuietSince: siteStart}
	try := func(change func(*core.IndexerCallClaim)) bool {
		t.Helper()
		other := claim
		change(&other)
		got, err := store.ClaimIndexerCall(t.Context(), other)
		if err != nil {
			t.Errorf("ClaimIndexerCall: %v", err)
		}
		return got
	}
	if try(func(c *core.IndexerCallClaim) { c.Revision = 2 }) || try(func(c *core.IndexerCallClaim) { c.QuietSince = siteStart.Add(-time.Second) }) {
		t.Error("a claim for other settings, or too soon after the last call, passed")
	}
	var claimed atomic.Int32
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			if try(func(*core.IndexerCallClaim) {}) {
				claimed.Add(1)
			}
		})
	}
	group.Wait()
	if claimed.Load() != 1 || due(siteStart) || !due(now) {
		t.Errorf("%d of 10 callers got the turn, want 1", claimed.Load())
	}
	at := func(moment time.Time) func(*core.IndexerCallClaim) {
		return func(c *core.IndexerCallClaim) { c.At, c.QuietSince, c.Until = moment, moment, moment.Add(time.Minute) }
	}
	if err := store.ReleaseIndexerCall(t.Context(), claim, now.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if try(at(now.Add(9*time.Second))) || !try(at(now.Add(10*time.Second))) {
		t.Error("the next turn must begin at the time of the release")
	}
	// The first call ends late. It must not end the claim of the second one.
	if err := store.ReleaseIndexerCall(t.Context(), claim, now); err != nil {
		t.Fatal(err)
	}
	if try(at(now.Add(69*time.Second))) || !try(at(now.Add(70*time.Second))) {
		t.Error("a claim of a process that died must end by itself, and not before")
	}
}

func testIndexerSiteAnswers(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site := newIndexerSite(t, "Site")
	createIndexerSite(t, store, site)
	answer := core.IndexerCapabilities{Categories: []int{5000}}
	record := func(revision int64) error { return store.RecordIndexerAnswer(t.Context(), site.ID, revision, answer) }
	if err := record(7); !errors.Is(err, core.ErrIndexerSiteChanged) {
		t.Errorf("an answer for other settings: %v", err)
	}
	if err := record(1); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetIndexerSite(t.Context(), site.ID); err != nil || !slices.Equal(got.Capabilities.Categories, []int{5000}) {
		t.Errorf("the answer: %v, %v", got.Capabilities.Categories, err)
	}
	if err := store.DeleteIndexerSite(t.Context(), site.ID); err != nil {
		t.Fatal(err)
	}
	if err := record(1); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("an answer of a deleted site: %v", err)
	}
}

func testInvalidIndexerSite(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	for name, change := range map[string]func(*core.IndexerSiteRecord){
		"no address":         func(site *core.IndexerSiteRecord) { site.Address = "" },
		"a key without name": func(site *core.IndexerSiteRecord) { site.CredentialCiphertext = []byte("x") },
		"another protocol":   func(site *core.IndexerSiteRecord) { site.Protocol = "gopher" },
	} {
		site := newIndexerSite(t, "Site")
		change(&site)
		if err := store.CreateIndexerSite(t.Context(), site); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
