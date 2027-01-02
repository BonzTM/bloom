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
		"indexer site waits after a failure":           testIndexerSiteWaits,
		"indexer site turned off and on":               testIndexerSiteSwitch,
		"indexer site counts its calls":                testIndexerSiteUses,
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
	if err := store.UpdateIndexerSite(t.Context(), site, false); err != nil {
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
	if err := store.UpdateIndexerSite(t.Context(), again, false); !errors.Is(err, core.ErrAlreadyExists) {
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
			switch err := store.UpdateIndexerSite(t.Context(), change, false); {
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
		"get": getErr, "update": store.UpdateIndexerSite(t.Context(), site, false), "delete": store.DeleteIndexerSite(t.Context(), site.ID),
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
		ids, err := store.DueIndexerSites(t.Context(), since, siteStart.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(ids, site.ID)
	}
	if due(siteStart.Add(-time.Microsecond)) || !due(siteStart) {
		t.Error("a new site must be due from the moment of its first call")
	}
	now := siteStart.Add(time.Hour)
	claim := core.IndexerCallClaim{SiteID: site.ID, At: now, Until: now.Add(time.Minute), QuietSince: siteStart}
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
	if try(func(c *core.IndexerCallClaim) { c.Connection = 1 }) || try(func(c *core.IndexerCallClaim) { c.QuietSince = siteStart.Add(-time.Second) }) {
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
	if err := record(0); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetIndexerSite(t.Context(), site.ID); err != nil || !slices.Equal(got.Capabilities.Categories, []int{5000}) {
		t.Errorf("the answer: %v, %v", got.Capabilities.Categories, err)
	}
	if err := store.DeleteIndexerSite(t.Context(), site.ID); err != nil {
		t.Fatal(err)
	}
	if err := record(0); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("an answer of a deleted site: %v", err)
	}
}

func testIndexerSiteWaits(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site := newIndexerSite(t, "Site")
	createIndexerSite(t, store, site)
	now := siteStart.Add(time.Hour)
	failure := core.IndexerFailure{Count: 3, Since: now.Add(-time.Hour), Reason: "host_not_allowed", Host: "files.test", NeedsSearch: true, WaitUntil: now.Add(time.Minute)}
	if err := store.RecordIndexerFailure(t.Context(), site.ID, 1, failure); !errors.Is(err, core.ErrIndexerSiteChanged) {
		t.Errorf("a failure of other settings: %v", err)
	}
	if err := store.RecordIndexerFailure(t.Context(), site.ID, 0, failure); err != nil {
		t.Fatal(err)
	}
	stored := func() *core.IndexerFailure {
		t.Helper()
		sites, err := store.ListIndexerSites(t.Context(), "", 10)
		if err != nil || len(sites) != 1 {
			t.Fatalf("ListIndexerSites = %+v, %v", sites, err)
		}
		return sites[0].Failure
	}
	if got := stored(); got == nil || *got != failure {
		t.Errorf("the failure is %+v, want %+v", got, failure)
	}
	for at, want := range map[time.Time]int{now.Add(59 * time.Second): 0, now.Add(time.Minute): 1} {
		if due, err := store.DueIndexerSites(t.Context(), now, at); err != nil || len(due) != want {
			t.Errorf("due at %s: %q, %v; want %d", at, due, err, want)
		}
	}
	claim := core.IndexerCallClaim{SiteID: site.ID, At: now, Until: now.Add(time.Minute), QuietSince: now, WaitsUntil: now}
	if claimed, err := store.ClaimIndexerCall(t.Context(), claim); err != nil || claimed {
		t.Errorf("a claim of Bloom itself during the wait: %t, %v", claimed, err)
	}
	claim.WaitsUntil = now.Add(48 * time.Hour)
	if claimed, err := store.ClaimIndexerCall(t.Context(), claim); err != nil || !claimed {
		t.Errorf("a claim of a person during the wait: %t, %v", claimed, err)
	}
	// Another name keeps the connection, and with it what the calls showed.
	site.Revision, site.Name = 2, "Renamed"
	if err := store.UpdateIndexerSite(t.Context(), site, false); err != nil || stored() == nil {
		t.Errorf("another name: %v, and the failure is %+v", err, stored())
	}
	if err := store.RecordIndexerFailure(t.Context(), site.ID, 0, failure); err != nil {
		t.Errorf("a result of a call from before the new name: %v", err)
	}
	site.Revision = 3
	if err := store.UpdateIndexerSite(t.Context(), site, true); err != nil || stored() != nil {
		t.Errorf("a new connection: %v, and the failure is %+v", err, stored())
	}
	if err := store.RecordIndexerFailure(t.Context(), site.ID, 0, failure); !errors.Is(err, core.ErrIndexerSiteChanged) || stored() != nil {
		t.Errorf("a result of the old connection: %v", err)
	}
	if err := store.RecordIndexerFailure(t.Context(), site.ID, 1, failure); err != nil || stored() == nil {
		t.Errorf("a result of the new connection: %v", err)
	}
	if err := store.RecordIndexerAnswer(t.Context(), site.ID, 1, core.IndexerCapabilities{}); err != nil || stored() != nil {
		t.Errorf("a good answer: %v, and the failure is %+v", err, stored())
	}
}

func testIndexerSiteSwitch(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site := newIndexerSite(t, "Site")
	createIndexerSite(t, store, site)
	now := siteStart.Add(time.Hour)
	for index, want := range []bool{true, false} { // The second time it already is off.
		if changed, err := store.SwitchIndexerSite(t.Context(), site.ID, false, now); err != nil || changed != want {
			t.Errorf("off, time %d: %t, %v", index+1, changed, err)
		}
	}
	claim := core.IndexerCallClaim{SiteID: site.ID, At: now, Until: now.Add(time.Minute), QuietSince: now, WaitsUntil: now}
	claimed, claimErr := store.ClaimIndexerCall(t.Context(), claim)
	due, dueErr := store.DueIndexerSites(t.Context(), now, now)
	got, getErr := store.GetIndexerSite(t.Context(), site.ID)
	if err := errors.Join(claimErr, dueErr, getErr); err != nil || claimed || len(due) != 0 || !got.Off {
		t.Errorf("a site that is off: claimed %t, due %q, off %t, %v", claimed, due, got.Off, err)
	}
	if changed, err := store.SwitchIndexerSite(t.Context(), site.ID, true, now); err != nil || !changed {
		t.Errorf("on: %t, %v", changed, err)
	}
	if due, err := store.DueIndexerSites(t.Context(), siteStart.Add(-time.Hour), now); err != nil || len(due) != 1 { // younger than every quiet time
		t.Errorf("due after the on: %q, %v", due, err)
	}
	if err := store.DeleteIndexerSite(t.Context(), site.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SwitchIndexerSite(t.Context(), site.ID, false, now); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a deleted site: %v", err)
	}
}

func testIndexerSiteUses(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site, other := newIndexerSite(t, "Site"), newIndexerSite(t, "Other")
	createIndexerSite(t, store, site)
	createIndexerSite(t, store, other)
	var ids []string
	use := func(siteID string, kind core.IndexerUseKind, at time.Time) {
		t.Helper()
		id, err := core.NewID()
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		if err := store.AddIndexerUse(t.Context(), core.IndexerUse{ID: id, SiteID: siteID, Kind: kind, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	until := func(limit int, now time.Time) time.Duration {
		t.Helper()
		end, err := store.IndexerLimitUntil(t.Context(), site.ID, core.IndexerUseSearch, limit, now)
		if err != nil {
			t.Fatal(err)
		}
		if end.IsZero() {
			return 0
		}
		return end.Sub(siteStart)
	}
	use(other.ID, core.IndexerUseSearch, siteStart)
	use(site.ID, core.IndexerUseFetch, siteStart)
	if got := until(1, siteStart.Add(time.Hour)); got != 0 {
		t.Errorf("another site and another kind counted: %s", got)
	}
	used := func(siteID string, since time.Time) bool {
		t.Helper()
		found, err := store.IndexerUsedSince(t.Context(), siteID, core.IndexerUseLook, since)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if used(site.ID, siteStart.Add(-time.Hour)) {
		t.Error("the calls of other kinds count as a look")
	}
	use(site.ID, core.IndexerUseLook, siteStart)
	if !used(site.ID, siteStart.Add(-time.Microsecond)) || used(site.ID, siteStart) || used(other.ID, siteStart.Add(-time.Hour)) || until(1, siteStart.Add(time.Hour)) != 0 {
		t.Error("a look counts for its own site, until its time, and for no daily limit")
	}
	use(site.ID, core.IndexerUseSearch, siteStart)
	use(site.ID, core.IndexerUseSearch, siteStart.Add(time.Hour))
	now := siteStart.Add(2 * time.Hour)
	if one, two, three := until(1, now), until(2, now), until(3, now); one != 25*time.Hour || two != 24*time.Hour || three != 0 {
		t.Errorf("with 2 searches, limits of 1, 2, and 3 end at %s, %s, and %s", one, two, three)
	}
	if got := until(2, siteStart.Add(24*time.Hour)); got != 0 {
		t.Errorf("a day after the first search the limit of 2 ends at %s", got)
	}
	if err := store.RemoveIndexerUse(t.Context(), ids[len(ids)-1]); err != nil || until(2, now) != 0 {
		t.Errorf("a call that was taken back still counts: %v", err)
	}
	if err := store.DeleteIndexerSite(t.Context(), site.ID); err != nil {
		t.Errorf("a site with counted calls: %v", err)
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
