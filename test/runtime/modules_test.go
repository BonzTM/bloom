//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

type module struct {
	Name      string
	Enabled   bool
	Status    string
	ChangedAt string `json:"changed_at"`
}

func (s *site) modules(ctx context.Context, t *testing.T, name string) []module {
	t.Helper()
	var answer struct{ Items []module }
	s.do(ctx, t, http.StatusOK, name, http.MethodGet, "/modules", nil, &answer)
	return answer.Items
}

// switchModule does what an operator does, and checks that the answer waits until
// every process knows the change (ADR 0013).
func (s *site) switchModule(ctx context.Context, t *testing.T, name string, on bool) {
	t.Helper()
	began := time.Now()
	var answer module
	s.do(ctx, t, http.StatusOK, "module-switch-"+name, http.MethodPut, "/modules/"+name, object{"enabled": on}, &answer)
	if took := time.Since(began); answer.Enabled != on || answer.ChangedAt == "" || took < 4*time.Second || took > 10*time.Second {
		t.Errorf("the switch of %s to %t answered %+v after %s", name, on, answer, took)
	}
}

// checkModulesOff: an upgrade turns no new module on (spec 0004, IX-1). One that was on
// in the older version stays on.
func checkModulesOff(ctx context.Context, t *testing.T, s *site, _ *upgrade) {
	t.Helper()
	if olderHas(t, "/modules/{name}") {
		s.moduleIsOn(ctx, t, "indexers")
		if olderHas(t, clientsPath) {
			s.moduleIsOn(ctx, t, "downloaders")
		}
		return
	}
	if got := s.modules(ctx, t, "modules-after-upgrade"); !slices.Equal(got, []module{{Name: "indexers", Status: "off"}, {Name: "downloaders", Status: "off"}}) {
		t.Errorf("the modules are %+v, want indexers and downloaders, off and never switched", got)
	}
	if rows := s.snapshot(ctx, t)["module_switches"].Rows; len(rows) != 0 {
		t.Errorf("the upgrade stored the switches %v", rows)
	}
}

// checkModulesAfterReturn: the older version kept the switches that it does not know, and
// after the next upgrade the modules are on as before (spec 0004, IX-12, and spec 0005).
func checkModulesAfterReturn(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	checkIndexersAfterReturn(ctx, t, s, state)
	checkClientsAfterReturn(ctx, t, s, state)
	rows := s.snapshot(ctx, t)["module_switches"]
	for _, name := range []string{"indexers", "downloaders"} {
		before, after := find(state.before["module_switches"], "name", name), find(rows, "name", name)
		if before == nil {
			t.Fatalf("the newer version left no switch of %s behind", name)
		}
		for column, value := range before {
			if after[column] != value {
				t.Errorf("%s of %s was %s, and is now %s", column, name, value, after[column])
			}
		}
		s.moduleIsOn(ctx, t, name)
	}
}

func (s *site) moduleIsOn(ctx context.Context, t *testing.T, name string) {
	t.Helper()
	s.wait(ctx, t, shortPass, name+" is on", func(ctx context.Context) error {
		got := s.modules(ctx, t, "modules-"+name)
		index := slices.IndexFunc(got, func(one module) bool { return one.Name == name })
		if index < 0 || got[index].Status != "on" || !got[index].Enabled {
			return fmt.Errorf("the modules are %+v", got)
		}
		return nil
	})
}

// checkIndexersAfterReturn: a version without sites made no call to them, and after the
// next upgrade each one works as before, with its key.
func checkIndexersAfterReturn(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	before := find(state.before["indexer_sites"], "name", "New site")
	after := find(s.snapshot(ctx, t)["indexer_sites"], "name", "New site")
	for column, value := range before {
		if after[column] != value && column != "called_at" && column != "free_at" && column != "capabilities" {
			t.Errorf("%s of the site was %s, and is now %s", column, value, after[column])
		}
	}
	if text(before["searches_per_day"]) != "50" || text(before["fetches_per_day"]) != "20" {
		t.Errorf("the limits before were %s and %s, so nothing shows that they stay", before["searches_per_day"], before["fetches_per_day"])
	}
	used := find(state.before["indexer_site_uses"], "site_id", text(before["id"]))
	if kept := find(s.snapshot(ctx, t)["indexer_site_uses"], "id", text(used["id"])); used == nil || !maps.Equal(kept, used) {
		t.Errorf("the used search of the site was %v, and is now %v", used, kept)
	}
	if s.indexerNamed(ctx, t, "Off site").Enabled {
		t.Error("the site that was off is on after the return")
	}
	calls := s.indexer.Calls("", "")
	off := s.indexer.Calls("", "/torznab")
	if len(off) == 0 || off[len(off)-1].At.After(state.backAt) {
		t.Errorf("the site that is off got %d calls, the last one after the step back", len(off))
	}
	onOlder := slices.ContainsFunc(calls, func(call standin.Call) bool { return call.At.After(state.backAt) && call.At.Before(state.forwardAt) })
	if before == nil || onOlder && !olderHas(t, "/indexers/sites") {
		t.Errorf("the site was stored: %t, and the older version called it: %t", before != nil, onOlder)
	}
	var search releaseSearch
	s.do(ctx, t, http.StatusOK, "search-after-return", http.MethodGet, "/indexers/searches/"+state.search.ID, nil, &search)
	if search.state("New site") != "site done" || search.Found == 0 || search.Found != state.search.Found {
		t.Errorf("the search of before the step back was %+v, and is now %+v", state.search, search)
	}
	var roles struct {
		Items []struct {
			Name        string
			Permissions []string
		}
	}
	s.do(ctx, t, http.StatusOK, "roles-after-return", http.MethodGet, "/roles", nil, &roles)
	if !slices.ContainsFunc(roles.Items, func(role struct {
		Name        string
		Permissions []string
	},
	) bool {
		return role.Name == "Searchers" && slices.Equal(role.Permissions, []string{"releases.search"})
	}) {
		t.Errorf("the custom role lost its permission: %+v", roles.Items)
	}
	s.do(ctx, t, http.StatusOK, "indexer-after-return", http.MethodPost, "/indexers/sites/"+text(before["id"])+"/test", nil, nil)
}

// limitIndexer gives a site both limits.
func (s *site) limitIndexer(ctx context.Context, t *testing.T, site indexerSite) {
	t.Helper()
	change := s.newIndexer(site.Name, "newznab", "/newznab/api", "")
	change["revision"], change["searches_per_day"], change["fetches_per_day"] = site.Revision, 50, 20
	s.do(ctx, t, http.StatusOK, "indexer-limits", http.MethodPut, "/indexers/sites/"+site.ID, change, nil)
}

// leaveSiteOff saves a site and turns it off. An older version must not call it either.
func (s *site) leaveSiteOff(ctx context.Context, t *testing.T) {
	t.Helper()
	var saved indexerSite
	s.do(ctx, t, http.StatusCreated, "indexer-off-site", http.MethodPost, "/indexers/sites", s.newIndexer("Off site", "torznab", "/torznab/api", standin.IndexerKey), &saved)
	s.do(ctx, t, http.StatusOK, "indexer-off-switch", http.MethodPut, "/indexers/sites/"+saved.ID+"/enabled", object{"enabled": false}, nil)
}

// leaveSearchers makes a role with a permission that an older version can be without.
func (s *site) leaveSearchers(ctx context.Context, t *testing.T) {
	t.Helper()
	s.do(ctx, t, http.StatusCreated, "role-searchers", http.MethodPost, "/roles", object{"name": "Searchers", "permissions": []string{"releases.search"}}, nil)
}

// leaveSearch does a search as the owner.
func (s *site) leaveSearch(ctx context.Context, t *testing.T) releaseSearch {
	t.Helper()
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "search-left", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "ubuntu"}, &search)
	s.wait(ctx, t, shortPass, "the search is finished", func(context.Context) error {
		if s.do(ctx, t, http.StatusOK, "search-left", http.MethodGet, "/indexers/searches/"+search.ID, nil, &search); !search.Finished {
			return fmt.Errorf("it is %+v", search)
		}
		return nil
	})
	return search
}
