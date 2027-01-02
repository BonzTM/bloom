package indexer_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
)

// version is alpha with a mark, and with these changes.
func version(mark string, changes ...string) string {
	return "description: " + mark + "\n" + strings.NewReplacer(changes...).Replace(alpha)
}

// publish puts another set in use. An empty text leaves the site out.
func (h *harness) publish(number, text string) {
	h.definitions["version"] = number
	if h.definitions["alpha"] = text; text == "" {
		delete(h.definitions, "alpha")
	}
}

// update runs the worker for this time, and returns the calls that it made.
func (h *harness) update(t *testing.T, length time.Duration) int {
	t.Helper()
	before := len(h.world.all())
	ctx, stop := context.WithTimeout(t.Context(), length)
	defer stop()
	if err := h.service.RunUpdates(ctx); err != nil {
		t.Errorf("RunUpdates: %v", err)
	}
	return len(h.world.all()) - before
}

func (h *harness) updateOf(id string) core.DefinitionUpdate {
	return h.store.rows[id].Definition.Update
}

func refusal(kind core.IndexerErrorKind) error {
	return &core.IndexerError{Operation: "search", Kind: kind}
}

// SD-7: a site works with version 1, is gone in 2, broken in 3, and good in 4. It has its copy
// of version 1 until 4 has worked, with its login and its limits.
func TestSD7FourVersions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		limit := 7
		settings := usualAlpha()
		settings.SearchesPerDay = &limit
		h.world.speaks = core.IndexerTorznab
		site := h.create(t, settings)
		h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
		h.world.versions = map[string]versionAnswer{"bad": {search: refusal(core.IndexerMalformed)}, "good": {titles: []string{"one"}}}
		for _, step := range []struct {
			name, text string
			calls      int
			state      core.DefinitionUpdateState
			reason     string
			copy       string
		}{
			{"1", alpha, 0, core.DefinitionCurrent, "", alpha},
			{"2", "", 0, core.DefinitionGone, "", alpha},
			{"3", version("bad"), 2, core.DefinitionBroken, "malformed", alpha},
			{"3 again", version("bad"), 0, core.DefinitionBroken, "malformed", alpha}, // Another set with the same file.
			{"4", version("good"), 2, core.DefinitionCurrent, "", version("good")},
			{"back to 1", alpha, 2, core.DefinitionCurrent, "", alpha},
		} {
			h.publish(step.name, step.text)
			time.Sleep(time.Minute)
			if calls := h.update(t, 10*time.Minute); calls != step.calls {
				t.Errorf("version %s: %d calls, want %d", step.name, calls, step.calls)
			}
			row := h.store.rows[site.ID]
			if got := row.Definition.Update; got.State != step.state || got.Reason != step.reason || string(row.DefinitionContent) != step.copy {
				t.Errorf("version %s: %+v, and the copy is the wanted one: %t", step.name, got, string(row.DefinitionContent) == step.copy)
			}
			if row.Failure != nil || *row.SearchesPerDay != limit || row.Connection != 0 || row.Definition.Settings["sort"] != "big" || !slices.Equal(row.Definition.SecretNames, []string{"apikey"}) {
				t.Errorf("version %s: the site is %+v with %+v", step.name, row.IndexerSite, row.Definition)
			}
			if _, err := h.service.Test(t.Context(), site.ID); err != nil {
				t.Errorf("version %s: the site does not work: %v", step.name, err)
			}
		}
		if got := h.store.rows[site.ID].Definition; got.Version != "back to 1" || got.Source != "https://sets.test/set.zip" {
			t.Errorf("the copy is of %s from %s", got.Version, got.Source)
		}
	})
}

// A try says something about the new file only. The site has the same failure after it, or none,
// and its waits are the ones of its copy.
func TestATryLeavesTheHealthAlone(t *testing.T) {
	for name, test := range map[string]struct {
		refused error
		state   core.DefinitionUpdateState
		reason  string
		calls   int // in 10 minutes
	}{
		"a refused login":   {refusal(core.IndexerUnauthorized), core.DefinitionBroken, "unauthorized", 1},
		"no answer in time": {refusal(core.IndexerTimeout), core.DefinitionWaiting, "timeout", 3}, // at 0, 1, and 6 minutes
		"another host":      {&core.IndexerError{Operation: "login", Kind: core.IndexerBlocked, Reason: "host_not_allowed", Host: "new.test"}, core.DefinitionBroken, "host_not_allowed", 1},
	} {
		for _, failure := range []*core.IndexerFailure{nil, {Count: 2, Since: time.Now(), Reason: "limited", NeedsSearch: true}} {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.createAlpha(t)
				row := h.store.rows[site.ID]
				row.Failure = failure
				h.store.rows[site.ID] = row
				time.Sleep(time.Minute)
				h.world.versions = map[string]versionAnswer{"newer": {capabilities: test.refused}}
				h.publish("2", version("newer"))
				if calls := h.update(t, 10*time.Minute); calls != test.calls {
					t.Errorf("%s: %d calls, want %d", name, calls, test.calls)
				}
				after := h.store.rows[site.ID]
				if !reflect.DeepEqual(after.Failure, failure) || after.Revision != 1 || string(after.DefinitionContent) != alpha {
					t.Errorf("%s: the site has %+v, want %+v", name, after.Failure, failure)
				}
				if got := h.updateOf(site.ID); got.State != test.state || got.Reason != test.reason || (got.Host == "") != (test.reason != "host_not_allowed") {
					t.Errorf("%s: %+v", name, got)
				}
				if causes, err := h.service.AlertCauses(t.Context()); err != nil || failure == nil && causes[0].Presence == core.AlertPresent {
					t.Errorf("%s: the causes of alerts are %+v, %v", name, causes, err)
				}
				// The copy can still sign in.
				if _, err := h.service.Test(t.Context(), site.ID); err != nil {
					t.Errorf("%s: with the copy: %v", name, err)
				}
			})
		}
	}
}

// The new definition answers, but finds nothing. It is broken only when the copy finds
// something: many sites are empty at times.
func TestAnEmptyAnswerNeedsASecondOpinion(t *testing.T) {
	for titles, want := range map[string]core.DefinitionUpdateState{"one": core.DefinitionBroken, "": core.DefinitionCurrent} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			h.world.speaks = core.IndexerTorznab
			h.definitions["alpha"] = version("older")
			settings := usualAlpha()
			settings.DefinitionChecksum = checksum(version("older"))
			site := h.create(t, settings)
			time.Sleep(time.Minute)
			h.world.versions = map[string]versionAnswer{"older": {titles: strings.Fields(titles)}, "newer": {}}
			h.publish("2", version("newer"))
			calls := h.update(t, time.Minute-time.Second)
			if got := h.updateOf(site.ID); calls != 3 || got.State != want || want == core.DefinitionBroken && got.Reason != "empty" {
				t.Errorf("the copy finds %q: %d calls and %+v", titles, calls, got)
			}
		})
	}
}

// What the operator entered goes along. A secret never becomes readable.
func TestSettingsInANewerDefinition(t *testing.T) {
	for name, test := range map[string]struct {
		changes  []string
		state    core.DefinitionUpdateState
		settings map[string]string
		secrets  []string
		sent     string
	}{
		"a text becomes a password": {
			[]string{"{name: user, type: text,", "{name: user, type: password,"},
			core.DefinitionCurrent,
			map[string]string{"sort": "big"},
			[]string{"apikey", "passkey", "user"},
			"apikey=" + siteKey + " passkey=pass sort=big user=me",
		},
		"a password becomes a text": {
			[]string{"{name: passkey, type: password,", "{name: passkey, type: text,"},
			core.DefinitionCurrent,
			map[string]string{"sort": "big", "user": "me"},
			[]string{"apikey", "passkey"},
			"apikey=" + siteKey + " passkey=pass sort=big user=me",
		},
		"a field is gone": {
			[]string{"  - {name: user, type: text, label: User}\n", ""},
			core.DefinitionCurrent,
			map[string]string{"sort": "big", "user": "me"},
			[]string{"apikey", "passkey"},
			"apikey=" + siteKey + " passkey=pass sort=big user=me",
		},
		"a choice is gone": {
			[]string{"big: Largest", "old: Oldest"},
			core.DefinitionNeedsSettings,
			map[string]string{"sort": "big", "user": "me"},
			[]string{"apikey", "passkey"},
			"",
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.world.speaks = core.IndexerTorznab
				settings := usualAlpha()
				settings.Values = given("apikey", siteKey, "passkey", "pass", "sort", "big", "user", "me")
				site := h.create(t, settings)
				time.Sleep(time.Minute)
				h.publish("2", version("newer", test.changes...))
				calls := h.update(t, time.Minute)
				used := h.store.rows[site.ID].Definition
				if used.Update.State != test.state || !reflect.DeepEqual(used.Settings, test.settings) || !slices.Equal(used.SecretNames, test.secrets) {
					t.Errorf("%+v with %v and %v", used.Update, used.Settings, used.SecretNames)
				}
				if all := h.world.all(); (calls == 0) != (test.sent == "") || calls > 0 && all[len(all)-calls].key != test.sent {
					t.Errorf("%d calls, the first one with %s", calls, all[len(all)-max(calls, 1)].key)
				}
				// Back to the definition before, with everything.
				h.publish("3", alpha)
				h.update(t, time.Minute)
				if _, err := h.service.Test(t.Context(), site.ID); err != nil {
					t.Errorf("back again: %v", err)
				}
			})
		})
	}
}

// SD-8: scheme, host, and port. The new address gets nothing, and the site works with its copy.
func TestASiteThatMovedWaitsForTheOperator(t *testing.T) {
	for _, address := range []string{"http://alpha.test/", "https://beta.test/", "https://alpha.test:8443/"} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			site := h.createAlpha(t)
			time.Sleep(time.Minute)
			h.publish("2", version("newer", "https://alpha.test/", address))
			if calls := h.update(t, 10*time.Minute); calls != 0 || h.updateOf(site.ID).State != core.DefinitionMoved {
				t.Errorf("%s: %d calls and %+v", address, calls, h.updateOf(site.ID))
			}
		})
	}
	synctest.Test(t, func(t *testing.T) { // The operator chose an address of their own.
		h := newHarness(t)
		h.world.speaks = core.IndexerTorznab
		settings := usualAlpha()
		settings.Address = "https://own.test/"
		site := h.create(t, settings)
		time.Sleep(time.Minute)
		h.publish("2", version("newer", "https://alpha.test/", "https://beta.test/"))
		if calls := h.update(t, time.Minute); calls != 3 || h.updateOf(site.ID).State != core.DefinitionCurrent || h.store.rows[site.ID].Address != "https://own.test/" {
			t.Errorf("its own address: %d calls and %+v", calls, h.updateOf(site.ID))
		}
	})
}

// The site has changed, so the copy fails. The new definition is the repair.
func TestANewDefinitionRepairsASite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		h.world.versions = map[string]versionAnswer{"newer": {titles: []string{"one"}}, "id: alpha": {search: refusal(core.IndexerMalformed)}}
		if _, err := h.service.Test(t.Context(), site.ID); err == nil {
			t.Fatal("the site works")
		}
		delete(h.world.versions, "id: alpha")
		time.Sleep(2 * time.Minute)
		h.publish("2", version("newer"))
		h.update(t, time.Minute)
		if row := h.store.rows[site.ID]; row.Failure != nil || row.Definition.Update.State != core.DefinitionCurrent || row.Definition.Version != "2" {
			t.Errorf("the site has %+v with %+v", row.Failure, row.Definition)
		}
	})
}

// Two processes, and one of them stops in the middle of its try.
func TestTwoProcessesUpdateOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		h.world.versions = map[string]versionAnswer{"newer": {titles: []string{"one"}}}
		h.world.delay = 5 * time.Second
		h.publish("2", version("newer"))
		if calls := h.update(t, 9*time.Second); calls != 2 || h.store.rows[site.ID].Revision != 1 || h.updateOf(site.ID).State != core.DefinitionCurrent {
			t.Errorf("after a stop: %d calls and %+v", calls, h.updateOf(site.ID))
		}
		time.Sleep(2 * time.Minute)
		h.store.lookTime = time.Second
		before := len(h.world.all())
		ctx, stop := context.WithTimeout(t.Context(), 5*time.Minute)
		defer stop()
		var group sync.WaitGroup
		for range 2 {
			group.Go(func() {
				if err := h.service.RunUpdates(ctx); err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		if row := h.store.rows[site.ID]; row.Revision != 2 || row.Definition.Version != "2" {
			t.Errorf("the site has revision %d and %+v", row.Revision, row.Definition)
		}
		if calls := len(h.world.all()) - before; calls != 2 {
			t.Errorf("%d calls of two processes, want one try", calls)
		}
	})
}

// The operator changes the site during the try. Their change stays, and the next look decides.
func TestAChangeDuringATryWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		h.world.versions = map[string]versionAnswer{"newer": {titles: []string{"one"}}}
		h.world.delay = 5 * time.Second
		h.publish("2", version("newer"))
		var group sync.WaitGroup
		group.Go(func() { h.update(t, 50*time.Second) })
		time.Sleep(3 * time.Second)
		if _, err := h.service.Update(t.Context(), site.ID, 1, indexer.Settings{Name: "Renamed", Address: site.Address}); err != nil {
			t.Error(err)
		}
		group.Wait()
		if row := h.store.rows[site.ID]; row.Name != "Renamed" || row.Revision != 2 || string(row.DefinitionContent) != alpha {
			t.Errorf("the site is %+v", row.IndexerSite)
		}
		h.update(t, 2*time.Minute)
		if row := h.store.rows[site.ID]; row.Name != "Renamed" || row.Definition.Version != "2" {
			t.Errorf("after the next look: %+v with %+v", row.IndexerSite, row.Definition)
		}
	})
}
