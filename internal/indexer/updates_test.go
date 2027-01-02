package indexer_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/own"
)

// version is alpha with a mark, and with these changes.
func version(mark string, changes ...string) string {
	return "description: " + mark + "\n" + strings.NewReplacer(changes...).Replace(alpha)
}

// publish puts another set in use. An empty text leaves the site out.
func (h *harness) publish(number, text string) {
	shelfLock.Lock()
	defer shelfLock.Unlock()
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
		"a bot check":       {refusal(core.IndexerNeedsHelper), core.DefinitionWaiting, "needs_helper", 3},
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
			if calls := h.update(t, 10*time.Minute); calls != 0 || h.updateOf(site.ID).State != core.DefinitionMoved || h.updateOf(site.ID).Host != address {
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

// The copy fails, and the light check always comes before the look for updates. The repair
// comes all the same: over the wait that Bloom set itself, and right after one that the site
// asked for.
func TestARepairIsNotMissedWhileTheSiteWaits(t *testing.T) {
	for name, test := range map[string]struct {
		refused *core.IndexerError
		within  time.Duration
		early   int // Calls with the new file before the wait ends.
	}{
		"a refused key for 6 hours":        {&core.IndexerError{Operation: "login", Kind: core.IndexerUnauthorized}, 2 * time.Minute, 2},
		"an answer that Bloom cannot read": {&core.IndexerError{Operation: "login", Kind: core.IndexerMalformed}, 2 * time.Minute, 2},
		"the site asks for an hour":        {&core.IndexerError{Operation: "login", Kind: core.IndexerLimited, RetryAfter: time.Hour}, time.Hour + 2*time.Minute, 0},
		"the old address gives 502":        {&core.IndexerError{Operation: "login", Kind: core.IndexerUnavailable, RetryAfter: time.Hour}, time.Hour + 2*time.Minute, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.createAlpha(t)
				h.world.versions = map[string]versionAnswer{"older": {capabilities: test.refused}, "newer": {titles: []string{"one"}}}
				row := h.store.rows[site.ID]
				row.DefinitionContent = []byte(version("older"))
				h.store.rows[site.ID] = row
				time.Sleep(time.Minute)
				if _, err := h.service.Test(t.Context(), site.ID); err == nil {
					t.Fatal("the site works")
				}
				h.publish("2", version("newer"))
				ctx, stop := context.WithTimeout(t.Context(), test.within)
				defer stop()
				var group sync.WaitGroup
				group.Go(func() { h.both(ctx, t) })
				before := len(h.world.all())
				time.Sleep(5 * time.Minute)
				if calls := len(h.world.all()) - before; test.within > time.Hour && calls != test.early {
					t.Errorf("%d calls while the site wants none", calls)
				}
				group.Wait()
				if row := h.store.rows[site.ID]; row.Failure != nil || row.Definition.Version != "2" {
					t.Errorf("the site has %+v with %+v", row.Failure, row.Definition.Update)
				}
				if text := h.logs.String(); strings.Contains(text, "could not be updated") {
					t.Errorf("the log says %s", text)
				}
			})
		})
	}
}

// Over the wait there is one try for each file. A second one keeps to the waits of the site.
func TestOnlyTheFirstTryGoesOverAWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		row := h.store.rows[site.ID]
		row.Failure = &core.IndexerFailure{Count: 1, Since: time.Now(), Reason: "unauthorized", WaitUntil: time.Now().Add(6 * time.Hour)}
		h.store.rows[site.ID] = row
		time.Sleep(time.Minute)
		h.world.versions = map[string]versionAnswer{"newer": {capabilities: refusal(core.IndexerTimeout)}}
		h.publish("2", version("newer"))
		if calls := h.update(t, 5*time.Hour); calls != 1 || h.updateOf(site.ID).State != core.DefinitionWaiting {
			t.Errorf("%d calls and %+v", calls, h.updateOf(site.ID))
		}
		if calls := h.update(t, 2*time.Hour); calls == 0 {
			t.Error("no try after the wait")
		}
	})
}

// both runs the two workers. The light check is always the first one of a minute.
func (h *harness) both(ctx context.Context, t *testing.T) {
	t.Helper()
	var group sync.WaitGroup
	group.Go(func() {
		if err := h.service.Run(ctx); err != nil {
			t.Error(err)
		}
	})
	time.Sleep(time.Second)
	group.Go(func() {
		if err := h.service.RunUpdates(ctx); err != nil {
			t.Error(err)
		}
	})
	group.Wait()
}

// The first try gets no answer in time, and the site works with the file later. The light
// check, which fails with the copy each time, does not take the turn of the next try.
func TestALaterTryIsNotMissedEither(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		row := h.store.rows[site.ID]
		row.DefinitionContent = []byte(version("older"))
		h.store.rows[site.ID] = row
		h.world.versions = map[string]versionAnswer{"older": {capabilities: refusal(core.IndexerMalformed)}, "newer": {capabilities: refusal(core.IndexerTimeout)}}
		time.Sleep(time.Minute)
		if _, err := h.service.Test(t.Context(), site.ID); err == nil {
			t.Fatal("the site works")
		}
		h.publish("2", version("newer"))
		ctx, stop := context.WithTimeout(t.Context(), 12*time.Hour)
		defer stop()
		time.AfterFunc(5*time.Hour, func() { // By now both wait for an hour each time.
			h.world.mu.Lock()
			defer h.world.mu.Unlock()
			h.world.versions["newer"] = versionAnswer{titles: []string{"one"}}
		})
		h.both(ctx, t)
		if row := h.store.rows[site.ID]; row.Failure != nil || row.Definition.Version != "2" {
			t.Errorf("the site has %+v with %+v", row.Failure, row.Definition.Update)
		}
	})
}

// Another call has the turn of the site all the time, so the try did not reach it. It is still
// the first one.
func TestATryWithoutATurnIsNoTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		row := h.store.rows[site.ID]
		row.Failure = &core.IndexerFailure{Count: 1, Since: time.Now(), Reason: "unauthorized", WaitUntil: time.Now().Add(6 * time.Hour)}
		h.store.rows[site.ID] = row
		time.Sleep(time.Minute)
		h.publish("2", version("newer"))
		h.store.free[site.ID] = time.Now().Add(40 * time.Second)
		if calls := h.update(t, 50*time.Second); calls != 0 || h.updateOf(site.ID).Checksum != "" {
			t.Errorf("%d calls and %+v", calls, h.updateOf(site.ID))
		}
		if calls := h.update(t, 3*time.Minute); calls == 0 || h.store.rows[site.ID].Definition.Version != "2" {
			t.Errorf("%d calls, and the site has %+v", calls, h.store.rows[site.ID].Definition)
		}
	})
}

// The newer file finds nothing. Only a copy that answers well, and finds nothing either, says
// that this is right.
func TestOnlyAGoodAnswerIsASecondOpinion(t *testing.T) {
	for name, test := range map[string]struct {
		older  versionAnswer
		state  core.DefinitionUpdateState
		nextAt time.Duration
	}{
		"no answer in time": {versionAnswer{search: refusal(core.IndexerTimeout)}, core.DefinitionWaiting, time.Minute},
		"a limit":           {versionAnswer{search: &core.IndexerError{Operation: "search", Kind: core.IndexerLimited, RetryAfter: time.Hour}}, core.DefinitionWaiting, time.Hour},
		"a broken copy":     {versionAnswer{search: refusal(core.IndexerMalformed)}, core.DefinitionWaiting, time.Minute},
		"nothing either":    {versionAnswer{}, core.DefinitionCurrent, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			site := h.createAlpha(t)
			row := h.store.rows[site.ID]
			row.DefinitionContent = []byte(version("older"))
			h.store.rows[site.ID] = row
			time.Sleep(time.Minute)
			h.world.versions = map[string]versionAnswer{"older": test.older, "newer": {}}
			h.publish("2", version("newer"))
			calls := h.update(t, 50*time.Second)
			got := h.updateOf(site.ID)
			if calls != 3 || got.State != test.state || (h.store.rows[site.ID].Revision == 1) != (test.state == core.DefinitionWaiting) || (h.store.rows[site.ID].Failure != nil) != (name == "a limit") {
				t.Errorf("%s: %d calls and %+v", name, calls, got)
			}
			if got.NextAt != nil && (got.Tries != 1 || got.NextAt.Sub(h.world.all()[len(h.world.all())-1].ended).Round(time.Second) != test.nextAt) {
				t.Errorf("%s: %+v, want the next try after %s", name, got, test.nextAt)
			}
		})
	}
}

// Tries do not count as a call of the site, so its copy gets its light check in time.
func TestATryDoesNotDelayTheLightCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		before := h.store.called[site.ID]
		time.Sleep(10 * time.Minute)
		h.world.versions = map[string]versionAnswer{"newer": {capabilities: refusal(core.IndexerUnauthorized)}}
		h.publish("2", version("newer"))
		if calls := h.update(t, time.Minute); calls != 1 || !h.store.called[site.ID].Equal(before) {
			t.Errorf("%d calls, and the last one counts from %s, want %s", calls, h.store.called[site.ID], before)
		}
	})
}

// Two gaps of 20 seconds do not fit into the time of a try.
func TestAGapThatIsTooLongForATry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		h.publish("2", "requestDelay: 20\n"+version("newer"))
		if calls := h.update(t, 10*time.Minute); calls != 0 || h.updateOf(site.ID).State != core.DefinitionBroken || h.updateOf(site.ID).Reason != "gap_too_long" {
			t.Errorf("%d calls and %+v", calls, h.updateOf(site.ID))
		}
		h.publish("3", "requestDelay: 10\n"+version("newest")) // The longest one of the public set.
		if calls := h.update(t, 2*time.Minute); calls == 0 || h.updateOf(site.ID).State != core.DefinitionCurrent {
			t.Errorf("10 seconds: %d calls and %+v", calls, h.updateOf(site.ID))
		}
	})
}

// The operator goes back to the set before during a try. The discarded file is not taken.
func TestGoingBackDuringATry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		h.store.setInUse = func() string {
			set, err := h.definitions.Set(t.Context())
			if err != nil {
				t.Error(err)
			}
			return set.ID
		}
		h.world.versions = map[string]versionAnswer{"newer": {titles: []string{"one"}}}
		h.world.delay = 5 * time.Second
		h.publish("2", version("newer"))
		time.AfterFunc(7*time.Second, func() { h.publish("1", alpha) })
		h.update(t, 50*time.Second)
		if row := h.store.rows[site.ID]; string(row.DefinitionContent) != alpha || row.Revision != 1 {
			t.Errorf("the site has revision %d and %+v", row.Revision, row.Definition)
		}
		if calls := h.update(t, 2*time.Minute); calls != 0 || h.updateOf(site.ID).State != core.DefinitionCurrent || strings.Contains(h.logs.String(), "could not be updated") {
			t.Errorf("%d calls after it, %+v, and the log %s", calls, h.updateOf(site.ID), h.logs)
		}
	})
}

// A person searches during a try of three calls. Their search is the next call.
func TestASearchGoesBeforeATry(t *testing.T) {
	// Both look for the turn each quarter of a second, so each of them can be the first one.
	for offset := range 5 {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			site := h.createAlpha(t)
			time.Sleep(time.Minute)
			h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
			h.world.versions = map[string]versionAnswer{"newer": {}}
			h.world.delay = 3 * time.Second
			h.publish("2", version("newer"))
			before := len(h.world.all())
			var group sync.WaitGroup
			group.Go(func() { h.update(t, 50*time.Second) })
			for range 2 {
				time.Sleep(time.Second + time.Duration(offset)*60*time.Millisecond)
				began := len(h.world.all())
				if _, err := h.service.SearchSite(t.Context(), site.ID, anything, time.Now().Add(28*time.Second)); err != nil {
					t.Errorf("the search: %v", err)
				}
				if calls := len(h.world.all()) - began; calls != 1 {
					t.Errorf("%d calls until the search had its answer, want its own", calls)
				}
				time.Sleep(4 * time.Second) // The next call of the try has begun.
			}
			group.Wait()
			if calls := len(h.world.all()) - before; calls != 5 || h.updateOf(site.ID).State != core.DefinitionBroken {
				t.Errorf("%d calls and %+v", calls, h.updateOf(site.ID))
			}
		})
	}
}

// The API shows what the copy in use asks for. The rest stays stored for the way back.
func TestOnlyFieldsOfTheCopyAreShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.world.speaks = core.IndexerTorznab
		settings := usualAlpha()
		settings.Values = given("apikey", siteKey, "passkey", "pass", "sort", "big", "user", "me")
		site := h.create(t, settings)
		time.Sleep(time.Minute)
		h.publish("2", version("newer", "  - {name: user, type: text, label: User}\n", "", "  - {name: passkey, type: password, label: Passkey}\n", ""))
		h.update(t, time.Minute)
		tested, err := h.service.Test(t.Context(), site.ID)
		sites, listErr := h.service.List(t.Context(), "", 10)
		if err = errors.Join(err, listErr); err != nil {
			t.Fatal(err)
		}
		for _, used := range []*core.IndexerSiteDefinition{tested.Definition, sites[0].Definition} {
			if !reflect.DeepEqual(used.Settings, map[string]string{"sort": "big"}) || !slices.Equal(used.SecretNames, []string{"apikey"}) {
				t.Errorf("shown are %v and %v", used.Settings, used.SecretNames)
			}
		}
		if kept := h.store.rows[site.ID].Definition; len(kept.Settings) != 2 || len(kept.SecretNames) != 2 {
			t.Errorf("stored are %v and %v", kept.Settings, kept.SecretNames)
		}
	})
}

// The site begins to want a pause just when the look for updates has found it due.
func TestAPauseThatBeginsAfterTheLook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		h.store.lookTime = 2 * time.Second
		h.publish("2", version("newer"))
		time.AfterFunc(time.Second, func() {
			failure := core.IndexerFailure{Count: 1, Since: time.Now(), Reason: "limited", WaitUntil: time.Now().Add(time.Hour)}
			if err := h.store.RecordIndexerFailure(t.Context(), site.ID, 0, failure); err != nil {
				t.Error(err)
			}
		})
		if calls := h.update(t, 30*time.Minute); calls != 0 {
			t.Errorf("%d calls while the site wants none", calls)
		}
	})
}

// A site that Bloom itself can reach has no newer definition, whatever the sets have under its
// name. And no set can bring a site with a definition to the own code.
func TestOwnSitesAreNotCompared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.world.speaks = core.IndexerTorznab
		file, _ := own.File("filelist")
		mine := h.create(t, indexer.Settings{
			DefinitionID: "filelist", DefinitionChecksum: file.Checksum(), Name: "Mine", Address: "https://files.test/",
			Values: map[string]*string{"username": new("somebody"), "passkey": new(siteKey)},
		})
		alphaSite := h.createAlpha(t)
		for _, step := range []struct {
			name, filelist, alpha string
			state                 core.DefinitionUpdateState
		}{
			{"without it", "", alpha, core.DefinitionCurrent},
			{"with its name", version("good"), alpha, core.DefinitionCurrent},
			{"with that line", version("better"), string(file.Content), core.DefinitionUnusable},
		} {
			h.publish(step.name, step.alpha)
			if h.definitions["filelist"] = step.filelist; step.filelist == "" {
				delete(h.definitions, "filelist")
			}
			if calls := h.update(t, 10*time.Minute); calls != 0 {
				t.Errorf("%s: %d calls", step.name, calls)
			}
			if got := h.store.rows[mine.ID]; string(got.DefinitionContent) != string(file.Content) || got.Definition.Update.State != core.DefinitionCurrent || got.Definition.Version != own.Version {
				t.Errorf("%s: the own site has %+v", step.name, got.Definition)
			}
			if got := h.store.rows[alphaSite.ID]; string(got.DefinitionContent) != alpha || got.Definition.Update.State != step.state {
				t.Errorf("%s: the other site has %+v", step.name, got.Definition)
			}
		}
		// The version before this one looked for it in the set, and noted that it is gone.
		h.store.rows[mine.ID].Definition.Update = core.DefinitionUpdate{State: core.DefinitionGone}
		sites, err := h.service.List(t.Context(), "", 10)
		if index := slices.IndexFunc(sites, func(site core.IndexerSite) bool { return site.ID == mine.ID }); err != nil || index < 0 || sites[index].Definition.Update.State != core.DefinitionCurrent {
			t.Errorf("the list after a step back: %+v, %v", sites, err)
		}
		// When such a site fails, its light checks go on, and wait for no newer file.
		h.world.versions = map[string]versionAnswer{"newest": {titles: []string{"one"}}}
		h.definitions["filelist"] = version("newest")
		row := h.store.rows[mine.ID]
		row.Failure = &core.IndexerFailure{Reason: string(core.IndexerMalformed), Count: 1, Since: time.Now(), WaitUntil: time.Now()}
		h.store.rows[mine.ID] = row
		ctx, stop := context.WithTimeout(t.Context(), time.Hour)
		defer stop()
		h.both(ctx, t)
		if row = h.store.rows[mine.ID]; row.Failure != nil || string(row.DefinitionContent) != string(file.Content) {
			t.Errorf("after an hour, the own site has %+v and %+v", row.Failure, row.Definition)
		}
	})
}
