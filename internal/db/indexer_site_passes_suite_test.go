package db_test

import (
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// testSiteKeepsItsPass: a pass belongs to the time when it was made, so a process that is late
// neither changes nor deletes a newer one. It goes away with the helper of the site.
func testSiteKeepsItsPass(t *testing.T, store db.IndexerSiteStore) {
	t.Helper()
	site, other := withDefinition(newIndexerSite(t, "Site")), withDefinition(newIndexerSite(t, "Other"))
	for _, one := range []core.IndexerSiteRecord{site, other} {
		used := *one.Definition
		used.UsesHelper = true
		one.Definition = &used
		if err := store.CreateIndexerSite(t.Context(), one); err != nil {
			t.Fatal(err)
		}
	}
	want := func(step, id, text string, passedAt time.Time) {
		t.Helper()
		pass, err := store.IndexerPass(t.Context(), id)
		if text == "" && !errors.Is(err, core.ErrNotFound) || text != "" && (err != nil || string(pass.Sealed) != text || !pass.PassedAt.Equal(passedAt) || !pass.EndsAt.Equal(passedAt.Add(time.Hour))) {
			t.Errorf("%s: %+v, %v; want %q of %s", step, pass, err, text, passedAt)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	save := func(id, text string, at time.Time) error {
		return store.SaveIndexerPass(t.Context(), id, core.IndexerPass{Sealed: []byte(text), PassedAt: at, EndsAt: at.Add(time.Hour)})
	}
	first, second := siteStart.Add(123456*time.Microsecond), siteStart.Add(time.Minute)
	want("a new site", site.ID, "", first)
	must(save(site.ID, "first\x00", first))
	must(save(other.ID, "other", first))
	want("the first", site.ID, "first\x00", first)
	must(store.ChangeIndexerPass(t.Context(), site.ID, first, []byte("changed")))
	want("changed by the site", site.ID, "changed", first)
	must(save(site.ID, "second", second))
	must(store.ChangeIndexerPass(t.Context(), site.ID, first, []byte("late")))
	must(store.DeleteIndexerPass(t.Context(), site.ID, first))
	want("after a late process", site.ID, "second", second)
	must(store.DeleteIndexerPass(t.Context(), site.ID, second))
	want("deleted", site.ID, "", second)
	if err := save("00000000-0000-4000-8000-00000000dead", "nobody", first); !errors.Is(err, core.ErrIndexerSiteChanged) {
		t.Errorf("a site that is gone: %v", err)
	}

	must(save(site.ID, "third", second))
	stored, err := store.GetIndexerSite(t.Context(), site.ID)
	must(err)
	if !stored.Definition.UsesHelper {
		t.Error("the site has lost its helper")
	}
	stored.Revision++
	must(store.UpdateIndexerSite(t.Context(), stored, false))
	want("after another change", site.ID, "third", second)
	used := *stored.Definition
	used.UsesHelper, stored.Definition = false, &used
	stored.Revision++
	must(store.UpdateIndexerSite(t.Context(), stored, false))
	want("without the helper", site.ID, "", second)
	want("the other site", other.ID, "other", first)
	sites, err := store.ListIndexerSites(t.Context(), "", 10)
	must(err)
	for _, one := range sites {
		if one.Definition.UsesHelper != (one.ID == other.ID) {
			t.Errorf("%s uses the helper: %t", one.Name, one.Definition.UsesHelper)
		}
	}
}
