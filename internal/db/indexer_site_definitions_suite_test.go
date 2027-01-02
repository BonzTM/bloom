package db_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// definedSites stores every site as one with a definition, so that the rules for the calls
// are checked for both kinds.
type definedSites struct{ db.IndexerSiteStore }

func (s definedSites) CreateIndexerSite(ctx context.Context, site core.IndexerSiteRecord) error {
	return s.IndexerSiteStore.CreateIndexerSite(ctx, withDefinition(site))
}

func (s definedSites) UpdateIndexerSite(ctx context.Context, site core.IndexerSiteRecord, newConnection bool) error {
	return s.IndexerSiteStore.UpdateIndexerSite(ctx, withDefinition(site), newConnection)
}

func withDefinition(site core.IndexerSiteRecord) core.IndexerSiteRecord {
	if site.Definition == nil {
		site.Definition = &core.IndexerSiteDefinition{
			ID: "alpha", Format: 11, Version: "abc", Source: "https://sets.test/set.zip", Delay: 2500 * time.Millisecond, Settings: map[string]string{"sort": "Größe"}, SecretNames: []string{"apikey"},
		}
		site.DefinitionContent = []byte("id: alpha\x00")
		site.HasAPIKey, site.CredentialCiphertext, site.KeyID = true, []byte("sealed"), "key"
	}
	return site
}

func runDefinitionSiteEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	store, err := db.NewIndexerSiteStore(pool, driver)
	if err != nil {
		t.Fatal(err)
	}
	defined := definedSites{store}
	for name, test := range map[string]struct {
		store db.IndexerSiteStore
		run   func(*testing.T, *sql.DB, db.IndexerSiteStore)
	}{
		"changed by two people":                 {defined, withoutPool(testIndexerSiteRevision)},
		"called by one of many processes":       {defined, withoutPool(testIndexerSiteClaims)},
		"waits after a failure":                 {defined, withoutPool(testIndexerSiteWaits)},
		"turned off and on":                     {defined, withoutPool(testIndexerSiteSwitch)},
		"keeps its definition":                  {store, withoutPool(testSiteKeepsItsDefinition)},
		"keeps its session":                     {store, withoutPool(testSiteKeepsItsSession)},
		"SD-9 keeps its pass and the helper":    {store, withoutPool(testSiteKeepsItsPass)},
		"remembers a refused login":             {store, withoutPool(testSiteRemembersARefusedLogin)},
		"SD-12 an older version sees it as off": {store, testOlderVersionSeesOff},
		"SD-7 stands to the set in use":         {store, withoutPool(testDefinitionUpdates)},
		"SD-7 takes the newer definition":       {store, testUseNewerDefinition},
		"SD-12 tried again after an upgrade":    {store, withoutPool(testUnreadableSiteIsTriedAgain)},
	} {
		t.Run("indexer site with a definition: "+name, func(t *testing.T) {
			test.run(t, pool, test.store)
			if _, err := pool.ExecContext(t.Context(), "DELETE FROM indexer_sites"); err != nil {
				t.Fatal(err)
			}
			var left int
			if err := pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM indexer_site_definitions").Scan(&left); err != nil || left != 0 {
				t.Errorf("%d definitions are left after their sites, %v", left, err)
			}
		})
	}
}

func withoutPool(test func(*testing.T, db.IndexerSiteStore)) func(*testing.T, *sql.DB, db.IndexerSiteStore) {
	return func(t *testing.T, _ *sql.DB, store db.IndexerSiteStore) {
		t.Helper()
		test(t, store)
	}
}

func testSiteKeepsItsDefinition(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site := withDefinition(newIndexerSite(t, "Alpha"))
	site.HasAPIKey, site.CredentialCiphertext, site.KeyID, site.Hosts = true, []byte{1}, "key", []string{}
	createIndexerSite(t, store, site)
	assertSiteDefinition(t, store, site)

	// The check before this was a call too. Another process waits as long as the definition asks.
	for after, want := range map[time.Duration]bool{2 * time.Second: false, site.CallGap(): true} {
		at := siteStart.Add(after)
		claim := core.IndexerCallClaim{SiteID: site.ID, At: at, Until: at, QuietSince: at, WaitsUntil: at}
		if claimed, err := store.ClaimIndexerCall(t.Context(), claim); err != nil || claimed != want {
			t.Errorf("a call %s after the check: %t, %v", after, claimed, err)
		}
	}

	// Number 5 of spec 0007 brings newer definitions, and the operator changes a setting.
	changed := *site.Definition
	changed.Version, changed.Format, changed.Settings, changed.SecretNames = "def", 12, map[string]string{}, []string{}
	site.Definition, site.DefinitionContent = &changed, []byte("id: alpha\nnew: 1")
	site.HasAPIKey, site.CredentialCiphertext, site.KeyID = false, []byte("sealed, and empty"), "key"
	site.Revision, site.UpdatedAt = 2, siteStart.Add(time.Hour)
	if err := store.UpdateIndexerSite(t.Context(), site, true); err != nil {
		t.Fatal(err)
	}
	site.Connection = 1
	assertSiteDefinition(t, store, site)

	// Another definition is another site. Nothing of such a change stays.
	other := site
	wrong := changed
	wrong.ID, other.Definition, other.Name, other.Revision = "beta", &wrong, "Beta", 3
	if err := store.UpdateIndexerSite(t.Context(), other, true); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("another definition: %v", err)
	}
	assertSiteDefinition(t, store, site)

	for name, spoil := range map[string]func(*core.IndexerSiteRecord){
		"not sealed": func(s *core.IndexerSiteRecord) { s.CredentialCiphertext, s.KeyID = nil, "" },
		"no content": func(s *core.IndexerSiteRecord) { s.DefinitionContent = nil },
		"no ID":      func(s *core.IndexerSiteRecord) { s.Definition = &core.IndexerSiteDefinition{Format: 11} },
		"Usenet":     func(s *core.IndexerSiteRecord) { s.Protocol = core.IndexerNewznab },
	} {
		invalid := withDefinition(newIndexerSite(t, name))
		spoil(&invalid)
		if err := store.CreateIndexerSite(t.Context(), invalid); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func assertSiteDefinition(t *testing.T, store db.IndexerSiteStore, want core.IndexerSiteRecord) {
	t.Helper()
	got, err := store.GetIndexerSite(t.Context(), want.ID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("stored %+v with %+v, %v\nwant %+v with %+v", got, got.Definition, err, want, want.Definition)
	}
	list, err := store.ListIndexerSites(t.Context(), "", 10)
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], want.IndexerSite) {
		t.Errorf("listed %+v, %v, want %+v", list, err, want.IndexerSite)
	}
}

// An older version reads only indexer_sites. It must neither call such a site nor change
// whether it is on.
func testOlderVersionSeesOff(t *testing.T, pool *sql.DB, store db.IndexerSiteStore) {
	t.Helper()
	on, off := withDefinition(newIndexerSite(t, "On")), withDefinition(newIndexerSite(t, "Off"))
	for _, site := range []core.IndexerSiteRecord{on, off} {
		createIndexerSite(t, store, site)
	}
	if changed, err := store.SwitchIndexerSite(t.Context(), off.ID, false, siteStart); err != nil || !changed {
		t.Fatalf("switched %t, %v", changed, err)
	}
	shown := func(want int, when string) {
		t.Helper()
		var count int
		query := "SELECT COUNT(*) FROM indexer_sites WHERE turned_off_at IS NOT NULL AND called_at > '9000-01-01' AND free_at > '9000-01-01'"
		if err := pool.QueryRowContext(t.Context(), query).Scan(&count); err != nil || count != want {
			t.Errorf("%s: the older version sees %d sites as off, %v, want %d", when, count, err, want)
		}
	}
	isOn := func(id string, want bool, when string) {
		t.Helper()
		site, err := store.GetIndexerSite(t.Context(), id)
		due, dueErr := store.DueIndexerSites(t.Context(), siteStart.Add(time.Hour), siteStart.Add(time.Hour))
		found := false
		for _, one := range due {
			found = found || one == id
		}
		if err = errors.Join(err, dueErr); err != nil || site.Off == want || found != want {
			t.Errorf("%s: off %t, due %t, %v, want on %t", when, site.Off, found, err, want)
		}
	}
	shown(2, "after adding them")
	// Somebody turns both on there, and makes them Usenet sites with another key.
	if _, err := pool.ExecContext(t.Context(), `UPDATE indexer_sites SET turned_off_at = NULL, called_at = created_at,
		protocol = 'newznab', credential_ciphertext = NULL, key_id = ''`); err != nil {
		t.Fatal(err)
	}
	// This is how that version takes a turn for a call.
	claimed, err := pool.ExecContext(t.Context(), `UPDATE indexer_sites SET free_at = '2400-01-01T00:00:00.000000Z'
		WHERE free_at <= '2300-01-01T00:00:00.000000Z' AND called_at <= '2300-01-01T00:00:00.000000Z' AND turned_off_at IS NULL`)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := claimed.RowsAffected(); err != nil || count != 0 {
		t.Errorf("the older version calls %d sites, %v", count, err)
	}
	// The newer version comes back.
	if site, err := store.GetIndexerSite(t.Context(), on.ID); err != nil || site.Protocol != core.IndexerTorznab || !site.HasAPIKey {
		t.Errorf("after the older version: %+v, %v", site.IndexerSite, err)
	}
	isOn(on.ID, true, "the one that was on")
	isOn(off.ID, false, "the one that was off")
	late := siteStart.Add(time.Hour)
	claim := core.IndexerCallClaim{SiteID: off.ID, At: late, Until: late.Add(time.Minute), QuietSince: late, WaitsUntil: late}
	if claimed, err := store.ClaimIndexerCall(t.Context(), claim); err != nil || claimed {
		t.Errorf("a call to the one that is off: %t, %v", claimed, err)
	}
	if err := store.HideDefinitionSites(t.Context()); err != nil {
		t.Fatal(err)
	}
	shown(2, "after the next start")
	isOn(on.ID, true, "after the next start")
}

// Only a definition that could not be read gets another try. Every other wait stays.
func testUnreadableSiteIsTriedAgain(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	unreadable, limited := withDefinition(newIndexerSite(t, "Unreadable")), withDefinition(newIndexerSite(t, "Limited"))
	now := siteStart.Add(time.Minute)
	for site, reason := range map[*core.IndexerSiteRecord]string{&unreadable: "unreadable_definition", &limited: "limited"} {
		createIndexerSite(t, store, *site)
		failure := core.IndexerFailure{Count: 3, Since: siteStart, Reason: reason, WaitUntil: siteStart.Add(time.Hour)}
		if err := store.RecordIndexerFailure(t.Context(), site.ID, 0, failure); err != nil {
			t.Fatal(err)
		}
	}
	due := func() []string {
		t.Helper()
		ids, err := store.DueIndexerSites(t.Context(), now.Add(-15*time.Minute), now)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if ids := due(); len(ids) != 0 {
		t.Errorf("before the start: %q", ids)
	}
	if err := store.RetryUnreadableSites(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ids := due(); !reflect.DeepEqual(ids, []string{unreadable.ID}) {
		t.Errorf("after the start: %q, want %s", ids, unreadable.ID)
	}
	claim := core.IndexerCallClaim{SiteID: unreadable.ID, At: now, Until: now.Add(time.Minute), QuietSince: now.Add(-15 * time.Minute), WaitsUntil: now}
	if claimed, err := store.ClaimIndexerCall(t.Context(), claim); err != nil || !claimed {
		t.Errorf("a call after the start: %t, %v", claimed, err)
	}
	site, err := store.GetIndexerSite(t.Context(), unreadable.ID)
	if err != nil || site.Failure == nil || site.Failure.Count != 3 || site.Failure.Reason != "unreadable_definition" {
		t.Errorf("the failure until it works: %+v, %v", site.Failure, err)
	}
}

// Which sites are compared with a set, by one process at a time, and what stays of it.
func testDefinitionUpdates(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site, off, waits := withDefinition(newIndexerSite(t, "Site")), withDefinition(newIndexerSite(t, "Off")), withDefinition(newIndexerSite(t, "Waits"))
	for _, one := range []core.IndexerSiteRecord{site, off, waits, newIndexerSite(t, "With an API")} {
		createIndexerSite(t, store, one)
	}
	now := siteStart.Add(time.Hour)
	if _, err := store.SwitchIndexerSite(t.Context(), off.ID, false, now); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordIndexerFailure(t.Context(), waits.ID, 0, core.IndexerFailure{Count: 1, Since: now, Reason: "limited", WaitUntil: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	due := func(setID string, at time.Time, want ...string) {
		t.Helper()
		if got, err := store.SitesToUpdate(t.Context(), setID, at); err != nil || !slices.Equal(got, want) {
			t.Errorf("due for %s: %q, %v, want %q", setID, got, err, want)
		}
	}
	claim := func(at time.Time, want bool) {
		t.Helper()
		if got, err := store.ClaimDefinitionUpdate(t.Context(), site.ID, at, at.Add(time.Minute)); err != nil || got != want {
			t.Errorf("the claim: %t, %v, want %t", got, err, want)
		}
	}
	due("set-1", now, site.ID)
	// A wait that the site did not ask for does not hold the first look at a set.
	for reason, isDue := range map[string]bool{"unauthorized": true, "malformed": true, "limited": false, "unavailable": false, "timeout": false, "needs_helper": false, "helper_unreachable": false, "helper_failed": false, "bot_check_stays": false} {
		if err := store.RecordIndexerFailure(t.Context(), waits.ID, 0, core.IndexerFailure{Count: 1, Since: now, Reason: reason, WaitUntil: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if got, err := store.SitesToUpdate(t.Context(), "set-1", now); err != nil || slices.Contains(got, waits.ID) != isDue {
			t.Errorf("after %s: %q, %v, want it due: %t", reason, got, err, isDue)
		}
	}
	// It holds the next try of the same set.
	if err := store.RecordIndexerFailure(t.Context(), waits.ID, 0, core.IndexerFailure{Count: 1, Since: now, Reason: "unauthorized", WaitUntil: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDefinitionUpdate(t.Context(), waits.ID, 1, "set-1", core.DefinitionUpdate{State: core.DefinitionWaiting, Checksum: "beef"}); err != nil {
		t.Fatal(err)
	}
	due("set-1", now, site.ID)
	if err := store.RecordIndexerFailure(t.Context(), waits.ID, 0, core.IndexerFailure{Count: 1, Since: now, Reason: "limited", WaitUntil: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	claim(now, true)
	claim(now, false)
	due("set-1", now)
	due("set-1", now.Add(time.Minute), site.ID) // That process was killed.

	next := core.NormalizeTime(now.Add(5 * time.Minute))
	update := core.DefinitionUpdate{State: core.DefinitionWaiting, Checksum: "beef", Version: "2", Source: "https://sets.test/2.zip", Reason: "timeout", Host: "new.test", Tries: 2, NextAt: &next}
	if err := store.RecordDefinitionUpdate(t.Context(), site.ID, 9, "set-1", update); !errors.Is(err, core.ErrIndexerSiteChanged) {
		t.Errorf("for another revision: %v", err)
	}
	record := func(update core.DefinitionUpdate) {
		t.Helper()
		if err := store.RecordDefinitionUpdate(t.Context(), site.ID, 1, "set-1", update); err != nil {
			t.Fatal(err)
		}
		if got, err := store.GetIndexerSite(t.Context(), site.ID); err != nil || !reflect.DeepEqual(got.Definition.Update, update) || got.Revision != 1 || got.Failure != nil {
			t.Errorf("stored %+v, %v, want %+v", got.Definition.Update, err, update)
		}
	}
	record(update)
	due("set-1", now.Add(time.Minute))
	due("set-1", next, site.ID)
	update.State, update.NextAt = core.DefinitionUnusable, nil
	record(update)
	due("set-1", next)
	due("set-2", next, site.ID)
	if err := store.JudgeUnusableAgain(t.Context()); err != nil {
		t.Fatal(err)
	}
	due("set-1", next, site.ID)
	update.State = core.DefinitionBroken
	record(update)
	if err := store.JudgeUnusableAgain(t.Context()); err != nil {
		t.Fatal(err)
	}
	due("set-1", next)
	// A change that can matter for the newer definition has no checksum, so Bloom looks again.
	changed := *site.Definition
	changed.Update, site.Definition, site.Revision, site.UpdatedAt = core.DefinitionUpdate{}, &changed, 2, now
	if err := store.UpdateIndexerSite(t.Context(), site, false); err != nil {
		t.Fatal(err)
	}
	due("set-1", next, site.ID)
	// The list does not go on with what was true of the site before.
	if got, err := store.GetIndexerSite(t.Context(), site.ID); err != nil || got.Definition.Update != (core.DefinitionUpdate{}) {
		t.Errorf("after the change: %+v, %v", got.Definition.Update, err)
	}
}

// The copy, what Bloom knows about it, and the end of the old failure come together, and only
// for the set that is in use.
func testUseNewerDefinition(t *testing.T, pool *sql.DB, store db.IndexerSiteStore) {
	t.Helper()
	const inUse, before = "00000000-0000-4000-8000-0000000000a1", "00000000-0000-4000-8000-0000000000a2"
	exec := func(statement string) {
		t.Helper()
		if _, err := pool.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	exec("DELETE FROM definition_source")
	for _, id := range []string{inUse, before} {
		exec("INSERT INTO definition_sets (id, address, version, sha256, added_at) VALUES ('" + id + "', '', '1', '" + strings.Repeat("a", 64) + "', '2027-01-01T12:00:00.000000Z')")
	}
	exec("INSERT INTO definition_source (id, current_set_id, previous_set_id) VALUES (1, '" + inUse + "', '" + before + "')")
	defer exec("DELETE FROM definition_sets WHERE id IN ('" + inUse + "', '" + before + "')")
	defer exec("DELETE FROM definition_source")

	site := withDefinition(newIndexerSite(t, "Site"))
	createIndexerSite(t, store, site)
	now := siteStart.Add(time.Hour)
	fail := func(failure core.IndexerFailure) {
		t.Helper()
		if err := store.RecordIndexerFailure(t.Context(), site.ID, 0, failure); err != nil {
			t.Fatal(err)
		}
	}
	testTryKeepsToWaits(t, store, site.ID, now, fail)
	fail(core.IndexerFailure{Count: 3, Since: now, Reason: "malformed", WaitUntil: now.Add(time.Hour)})
	// A try takes the turn, and does not count as a call of the site.
	claim := core.IndexerCallClaim{SiteID: site.ID, IsTry: true, At: now, Until: now.Add(time.Minute), QuietSince: now, WaitsUntil: now.Add(2 * time.Hour)}
	if claimed, err := store.ClaimIndexerCall(t.Context(), claim); err != nil || !claimed {
		t.Errorf("the turn of a try: %t, %v", claimed, err)
	}
	var calledAt string
	if err := pool.QueryRowContext(t.Context(), "SELECT CAST(called_at AS TEXT) FROM indexer_site_definitions").Scan(&calledAt); err != nil || strings.Contains(calledAt, "13:00") {
		t.Errorf("the last call was at %s, %v", calledAt, err)
	}
	claim.IsTry = false
	if claimed, err := store.ClaimIndexerCall(t.Context(), claim); err != nil || claimed {
		t.Errorf("another call during the try: %t, %v", claimed, err)
	}

	newer := *site.Definition
	newer.Version, newer.Update = "2", core.DefinitionUpdate{Checksum: "beef", Version: "2"}
	next := site
	next.Definition, next.DefinitionContent, next.Revision, next.UpdatedAt = &newer, []byte("id: alpha\nnew: 1"), 2, now
	if err := store.UseNewerDefinition(t.Context(), next, before); !errors.Is(err, core.ErrDefinitionSetChanged) {
		t.Errorf("for a set that is not in use: %v", err)
	}
	if got, err := store.GetIndexerSite(t.Context(), site.ID); err != nil || got.Revision != 1 || got.Failure == nil || got.Definition.Version != "abc" {
		t.Errorf("after the refusal: %+v, %v", got, err)
	}
	if err := store.UseNewerDefinition(t.Context(), next, inUse); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetIndexerSite(t.Context(), site.ID)
	if err != nil || got.Revision != 2 || got.Connection != 0 || got.Failure != nil || !reflect.DeepEqual(got.Definition, &newer) || string(got.DefinitionContent) != string(next.DefinitionContent) {
		t.Errorf("stored %+v with %+v, %v", got, got.Definition, err)
	}
	if due, err := store.SitesToUpdate(t.Context(), inUse, now.Add(time.Hour)); err != nil || len(due) != 0 {
		t.Errorf("due again: %q, %v", due, err)
	}
	if err := store.UseNewerDefinition(t.Context(), next, inUse); !errors.Is(err, core.ErrIndexerSiteChanged) {
		t.Errorf("a second time: %v", err)
	}
	// Somebody else's call failed during the next try. Only a wait that the site wants stays.
	for _, test := range []struct {
		reason string
		ends   time.Duration
		stays  bool
	}{
		{"limited", time.Hour, true},
		{"unavailable", time.Hour, true},
		{"timeout", time.Hour, true},
		{"needs_helper", time.Hour, true},
		{"helper_unreachable", time.Hour, true},
		{"helper_failed", time.Hour, true},
		{"bot_check_stays", time.Hour, true},
		{"limited", -time.Second, false},
		{"unauthorized", 6 * time.Hour, false},
	} {
		fail(core.IndexerFailure{Count: 4, Since: now, Reason: test.reason, WaitUntil: now.Add(test.ends)})
		next.Revision++
		if err := store.UseNewerDefinition(t.Context(), next, inUse); err != nil {
			t.Fatal(err)
		}
		if got, err := store.GetIndexerSite(t.Context(), site.ID); err != nil || (got.Failure != nil) != test.stays {
			t.Errorf("after %q with a wait of %s the site has %+v, %v", test.reason, test.ends, got.Failure, err)
		}
	}
}

// testTryKeepsToWaits: a try goes over a wait of Bloom, and over none that the site asked for. A
// person goes over both.
func testTryKeepsToWaits(t *testing.T, store db.IndexerSiteStore, siteID string, now time.Time, fail func(core.IndexerFailure)) {
	t.Helper()
	for _, test := range []struct {
		reason string
		ends   time.Duration
		isTry  bool
		want   bool
	}{
		{"malformed", time.Hour, true, true},
		{"unauthorized", time.Hour, true, true},
		{"limited", time.Hour, true, false},
		{"unavailable", time.Hour, true, false},
		{"timeout", time.Hour, true, false},
		{"needs_helper", time.Hour, true, false},
		{"helper_unreachable", time.Hour, true, false},
		{"helper_failed", time.Hour, true, false},
		{"bot_check_stays", time.Hour, true, false},
		{"limited", -time.Second, true, true},
		{"limited", time.Hour, false, true},
		{"malformed", 3 * time.Hour, true, false},
	} {
		fail(core.IndexerFailure{Count: 1, Since: now.Add(-time.Minute), Reason: test.reason, WaitUntil: now.Add(test.ends)})
		at := now.Add(-30 * time.Minute)
		if test.ends < 0 {
			at = now
		}
		claim := core.IndexerCallClaim{SiteID: siteID, IsTry: test.isTry, At: at, Until: at.Add(time.Minute), QuietSince: now, WaitsUntil: now.Add(2 * time.Hour)}
		claimed, err := store.ClaimIndexerCall(t.Context(), claim)
		if err != nil || claimed != test.want {
			t.Errorf("a wait of %s after %q, for a try %t: %t, %v", test.ends, test.reason, test.isTry, claimed, err)
		}
		if !claimed {
			continue
		}
		if err := store.ReleaseIndexerCall(t.Context(), claim, siteStart); err != nil {
			t.Fatal(err)
		}
	}
}

// A refusal and the sign-ins of a day belong to one login. They go on with it when another
// setting changes, and end with another password.
func testSiteRemembersARefusedLogin(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site, other := withDefinition(newIndexerSite(t, "Site")), withDefinition(newIndexerSite(t, "Other"))
	for _, created := range []core.IndexerSiteRecord{site, other} {
		if err := store.CreateIndexerSite(t.Context(), created); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := store.GetIndexerSite(t.Context(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	connection := stored.Connection
	check := func(when, id string, connection int64, refused, used bool) {
		t.Helper()
		got, readErr := store.IndexerLoginRefused(t.Context(), id, connection)
		sent, useErr := store.IndexerUsedSince(t.Context(), id, core.IndexerUseSignIn, siteStart.Add(-time.Hour))
		if readErr != nil || useErr != nil || got != refused || sent != used {
			t.Errorf("%s: refused %t, sent %t, %v, %v; want %t and %t", when, got, sent, readErr, useErr, refused, used)
		}
	}
	check("before", site.ID, connection, false, false)
	for _, id := range []string{site.ID, other.ID} {
		useID, idErr := core.NewID()
		if idErr != nil {
			t.Fatal(idErr)
		}
		use := core.IndexerUse{ID: useID, SiteID: id, Kind: core.IndexerUseSignIn, At: siteStart}
		if err = errors.Join(store.AddIndexerUse(t.Context(), use), store.RefuseIndexerLogin(t.Context(), id, connection, siteStart)); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.RefuseIndexerLogin(t.Context(), site.ID, connection, siteStart.Add(time.Minute)); err != nil {
		t.Errorf("a second refusal: %v", err)
	}
	check("refused", site.ID, connection, true, true)
	site.KeepsSession, site.Revision, site.UpdatedAt = true, 2, siteStart
	if err = store.UpdateIndexerSite(t.Context(), site, true); err != nil {
		t.Fatal(err)
	}
	check("with another setting", site.ID, connection+1, true, true)
	check("a late process", site.ID, connection, false, true)
	if err = store.AcceptIndexerLogin(t.Context(), site.ID, connection); err != nil {
		t.Fatal(err)
	}
	check("after the success of a late process", site.ID, connection+1, true, true)
	site.KeepsSession, site.Revision = false, 3
	if err = store.UpdateIndexerSite(t.Context(), site, true); err != nil {
		t.Fatal(err)
	}
	check("with another password", site.ID, connection+2, false, false)
	if err = store.RefuseIndexerLogin(t.Context(), site.ID, connection+1, siteStart); err != nil {
		t.Errorf("a late refusal: %v", err)
	}
	check("after a late refusal", site.ID, connection+2, false, false)
	check("the other site", other.ID, connection, true, true)
	if err = store.AcceptIndexerLogin(t.Context(), other.ID, connection); err != nil {
		t.Fatal(err)
	}
	check("the other site, taken after all", other.ID, connection, false, true)
}

// A session belongs to one login: another connection begins without it, or with the one that
// its check began. A process that is late with the old one changes nothing.
func testSiteKeepsItsSession(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	read := func(id string, connection int64) string {
		t.Helper()
		session, err := store.IndexerSession(t.Context(), id, connection)
		if errors.Is(err, core.ErrNotFound) {
			if session.Sealed != nil || !session.BeganAt.IsZero() {
				t.Errorf("no session is %+v", session)
			}
			return ""
		}
		if err != nil || !session.BeganAt.Equal(siteStart) {
			t.Fatalf("%+v, %v", session, err)
		}
		return string(session.Sealed)
	}
	session := func(text string) *core.IndexerSession {
		return &core.IndexerSession{Sealed: []byte(text), BeganAt: siteStart}
	}
	site := withDefinition(newIndexerSite(t, "Site"))
	site.Session = session("from the check\x00")
	if err := store.CreateIndexerSite(t.Context(), site); err != nil {
		t.Fatal(err)
	}
	other := withDefinition(newIndexerSite(t, "Other"))
	if err := store.CreateIndexerSite(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	stored, err := store.GetIndexerSite(t.Context(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	first := stored.Connection
	if got, none := read(site.ID, first), read(other.ID, first); got != "from the check\x00" || none != "" {
		t.Errorf("after the creation: %q and %q", got, none)
	}
	if err := store.SaveIndexerSession(t.Context(), site.ID, first, *session("changed")); err != nil || read(site.ID, first) != "changed" {
		t.Errorf("after a change of the site: %q, %v", read(site.ID, first), err)
	}
	site.Session, site.Revision, site.UpdatedAt = nil, 2, siteStart
	if err := store.UpdateIndexerSite(t.Context(), site, false); err != nil || read(site.ID, first) != "changed" {
		t.Errorf("after another name: %q, %v", read(site.ID, first), err)
	}
	site.Revision = 3
	if err := store.UpdateIndexerSite(t.Context(), site, true); err != nil || read(site.ID, first) != "" || read(site.ID, first+1) != "" {
		t.Errorf("after another login: %q and %q, %v", read(site.ID, first), read(site.ID, first+1), err)
	}
	if err := store.SaveIndexerSession(t.Context(), site.ID, first, *session("late")); !errors.Is(err, core.ErrIndexerSiteChanged) || read(site.ID, first+1) != "" {
		t.Errorf("a late process: %v", err)
	}
	site.Session, site.Revision = session("new"), 4
	if err := store.UpdateIndexerSite(t.Context(), site, true); err != nil || read(site.ID, first+2) != "new" {
		t.Errorf("after a login with its session: %q, %v", read(site.ID, first+2), err)
	}
	site.Session, site.KeepsSession, site.Revision = nil, true, 5
	if err := store.UpdateIndexerSite(t.Context(), site, true); err != nil || read(site.ID, first+3) != "new" {
		t.Errorf("after a change that keeps the login: %q, %v", read(site.ID, first+3), err)
	}
	first++
	if err := store.DeleteIndexerSession(t.Context(), site.ID, first+1); err != nil || read(site.ID, first+2) != "new" {
		t.Errorf("a late process takes the session of a newer login away: %v", err)
	}
	if err := store.DeleteIndexerSession(t.Context(), site.ID, first+2); err != nil || read(site.ID, first+2) != "" {
		t.Errorf("after the end of the session: %v", err)
	}
	if err := store.SaveIndexerSession(t.Context(), "00000000-0000-4000-8000-00000000dead", 1, *session("x")); !errors.Is(err, core.ErrIndexerSiteChanged) {
		t.Errorf("a site that is gone: %v", err)
	}
}
