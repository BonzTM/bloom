package indexer_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
)

// watch runs the worker for a time, and returns when the site got its calls, counted
// from the start.
func (h *harness) watch(t *testing.T, length time.Duration) []time.Duration {
	t.Helper()
	began, before := time.Now(), len(h.world.all())
	ctx, stop := context.WithTimeout(t.Context(), length)
	defer stop()
	if err := h.service.Run(ctx); err != nil {
		t.Errorf("Run: %v", err)
	}
	made := h.world.all()[before:]
	calls := make([]time.Duration, 0, len(made))
	for _, call := range made {
		calls = append(calls, call.at.Sub(began).Round(time.Minute))
	}
	return calls
}

func (h *harness) failure(t *testing.T, id string) core.IndexerFailure {
	t.Helper()
	site, err := h.store.GetIndexerSite(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if site.Failure == nil {
		return core.IndexerFailure{}
	}
	return *site.Failure
}

// The operator tests a dead site again and again. Each failure makes Bloom itself wait
// longer, and the time of the first one stays.
func TestTheWaitGrowsWithEachFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.refuses["capabilities"] = &core.IndexerError{Operation: "capabilities", Kind: core.IndexerUnavailable}
		var first time.Time
		for index, minutes := range []int{1, 5, 10, 20, 40, 60, 60} {
			if _, err := h.service.Test(t.Context(), site.ID); err == nil {
				t.Fatal("the test of a dead site passed")
			}
			failure := h.failure(t, site.ID)
			if index == 0 {
				first = failure.Since
			}
			if wait := time.Until(failure.WaitUntil); wait != time.Duration(minutes)*time.Minute || failure.Count != index+1 || !failure.Since.Equal(first) || failure.Reason != "unavailable" {
				t.Errorf("failure %d: %+v waits %s, want %d minutes", index+1, failure, wait, minutes)
			}
			time.Sleep(time.Minute)
		}
		delete(h.world.refuses, "capabilities")
		tested, err := h.service.Test(t.Context(), site.ID)
		if err != nil || tested.Failure != nil || h.failure(t, site.ID).Count != 0 {
			t.Errorf("a good test during the wait: %+v, %v", tested.Failure, err)
		}
		if logs := h.logs.String(); strings.Count(logs, "indexer site failed") != 1 || strings.Count(logs, "works again") != 1 {
			t.Errorf("the log must have one line for the failure and one for its end: %s", logs)
		}
	})
}

// IX-8 with the worker, also across a restart of Bloom.
func TestASiteThatAsksForAWaitGetsNoCallBefore(t *testing.T) {
	for name, test := range map[string]struct {
		failed      core.IndexerError
		first, last time.Duration
	}{
		"10 minutes":  {core.IndexerError{Kind: core.IndexerLimited, RetryAfter: 20 * time.Minute}, 20 * time.Minute, 22 * time.Minute},
		"three days":  {core.IndexerError{Kind: core.IndexerLimited, RetryAfter: 72 * time.Hour}, 24 * time.Hour, 24*time.Hour + 2*time.Minute},
		"a wrong key": {core.IndexerError{Kind: core.IndexerUnauthorized}, 6 * time.Hour, 6*time.Hour + 2*time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.create(t, usual())
				time.Sleep(time.Minute)
				h.world.refuses["search"] = &test.failed
				if _, err := h.service.Test(t.Context(), site.ID); err == nil {
					t.Fatal("the test passed")
				}
				calls := append(h.watch(t, test.first/2), h.watch(t, test.first)...)
				if len(calls) == 0 || calls[0] < test.first/2 || calls[0] > test.last-test.first/2 {
					t.Errorf("the calls came after %s, want the first one between %s and %s", calls, test.first, test.last)
				}
			})
		})
	}
}

// A bot check stands before the search, and the page for the light check has none. Bloom waits
// as after any failure and not the 6 hours of a refused key, and the failure stays until a
// search works.
func TestSD9ABotCheckWaitsAndStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.refuses["search"] = &core.IndexerError{Operation: "search", Kind: core.IndexerNeedsHelper}
		if _, err := h.service.Test(t.Context(), site.ID); err == nil {
			t.Fatal("the test passed")
		}
		if failure := h.failure(t, site.ID); failure.Reason != "needs_helper" || failure.WaitUntil.Sub(failure.Since) != time.Minute {
			t.Errorf("after the first failure: %+v, want a wait of a minute", failure)
		}
		h.watch(t, time.Hour)
		if failure := h.failure(t, site.ID); failure.Count < 2 || failure.Reason != "needs_helper" {
			t.Errorf("after an hour: %+v, want more failures", failure)
		}
		delete(h.world.refuses, "search")
		h.watch(t, 2*time.Hour)
		if failure := h.failure(t, site.ID); failure.Count != 0 {
			t.Errorf("the check is gone, and the site shows %+v", failure)
		}
	})
}

// The site gives the list of what it offers for any key. That must not look like an end
// of the refused key.
func TestAGoodListDoesNotHideARefusedKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.refuses["search"] = &core.IndexerError{Operation: "search", Kind: core.IndexerUnauthorized}
		if _, err := h.service.Test(t.Context(), site.ID); err == nil {
			t.Fatal("the test passed")
		}
		h.watch(t, 7*time.Hour)
		if failure := h.failure(t, site.ID); failure.Count != 2 || failure.Reason != "unauthorized" {
			t.Errorf("after the next check: %+v, want the second failure", failure)
		}
		delete(h.world.refuses, "search")
		h.watch(t, 7*time.Hour)
		if failure := h.failure(t, site.ID); failure.Count != 0 {
			t.Errorf("the key works again, and the site shows %+v", failure)
		}
	})
}

// A site is not to blame when the operator turns the module off or leaves the page.
func TestAnEndFromOutsideIsNoFailureOfTheSite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		time.Sleep(time.Minute)
		h.world.delay = 10 * time.Second
		ctx, leave := context.WithTimeout(t.Context(), time.Second)
		defer leave()
		if _, err := h.service.Test(ctx, site.ID); err == nil {
			t.Error("the test passed for somebody who left")
		}
		h.switched = time.Now()
		time.Sleep(time.Minute)
		if calls := h.watch(t, 5*time.Second); len(calls) != 1 { // the worker stops during its call
			t.Errorf("the worker made %d calls, want one", len(calls))
		}
		h.gate.set(true)
		if _, err := h.service.Test(t.Context(), site.ID); !errors.Is(err, core.ErrModuleOff) {
			t.Errorf("Test = %v", err)
		}
		if failure := h.failure(t, site.ID); failure.Count != 0 {
			t.Errorf("the site has %+v", failure)
		}
	})
}

// A process of Bloom died during a call, and its lease holds the site for 40 seconds. A test
// in that time asks nobody, so it says nothing about the site.
func TestATestWithoutATurnIsNoFailureOfTheSite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		time.Sleep(time.Minute)
		claim := core.IndexerCallClaim{SiteID: site.ID, Connection: h.store.rows[site.ID].Connection, At: time.Now(), QuietSince: time.Now(), WaitsUntil: time.Now(), Until: time.Now().Add(40 * time.Second)}
		if claimed, err := h.store.ClaimIndexerCall(t.Context(), claim); err != nil || !claimed {
			t.Fatalf("the call of the other process: %t, %v", claimed, err)
		}
		before := len(h.world.all())
		_, err := h.service.Test(t.Context(), site.ID)
		if calls := len(h.world.all()) - before; !errors.Is(err, core.ErrIndexerBusy) || calls != 0 {
			t.Errorf("Test = %v after %d calls, want busy after none", err, calls)
		}
		if failure := h.failure(t, site.ID); failure.Count != 0 {
			t.Errorf("the site has %+v", failure)
		}
		time.Sleep(15 * time.Second) // The lease is over.
		if _, err := h.service.Test(t.Context(), site.ID); err != nil {
			t.Errorf("the next test: %v", err)
		}
	})
}

// New settings that work end the failure of the old ones. A new name does not, and a
// change that does not pass leaves the stored site alone.
func TestAChangeAndTheFailureOfASite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.refuses["search"] = &core.IndexerError{Operation: "search", Kind: core.IndexerUnauthorized}
		if _, err := h.service.Test(t.Context(), site.ID); err == nil {
			t.Fatal("the test passed")
		}
		settings := usual()
		settings.APIKey = core.NewSecretText("still-wrong-key")
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err == nil || h.failure(t, site.ID).Count != 1 {
			t.Errorf("a change that does not pass: %v, and the stored site has %+v", err, h.failure(t, site.ID))
		}
		settings.APIKey, settings.Name = core.SecretText{}, "New name"
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil || h.failure(t, site.ID).Count != 1 {
			t.Errorf("another name: %v, and the site has %+v", err, h.failure(t, site.ID))
		}
		delete(h.world.refuses, "search")
		settings.APIKey = core.NewSecretText("the-right-key")
		if changed, err := h.service.Update(t.Context(), site.ID, 2, settings); err != nil || changed.Failure != nil || h.failure(t, site.ID).Count != 0 {
			t.Errorf("the right key: %+v, %v", changed.Failure, err)
		}
	})
}

// A site that is off gets no call of any kind. Another one goes on as before.
func TestASiteThatIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		second := usual()
		second.Name, second.Address = "Other", "https://other.test/api"
		h.create(t, second)
		if off, err := h.service.Switch(t.Context(), site.ID, false); err != nil || !off.Off {
			t.Fatalf("Switch = %+v, %v", off, err)
		}
		before := len(h.world.all())
		_, testErr := h.service.Test(t.Context(), site.ID)
		_, moveErr := h.service.Update(t.Context(), site.ID, 1, indexer.Settings{Protocol: core.IndexerNewznab, Name: "Site", Address: "https://site.test/other"})
		if !errors.Is(testErr, core.ErrIndexerSiteOff) || !errors.Is(moveErr, core.ErrIndexerSiteOff) {
			t.Errorf("a test: %v, another address: %v; want that it is off", testErr, moveErr)
		}
		if _, err := h.service.Update(t.Context(), site.ID, 1, indexer.Settings{Protocol: core.IndexerNewznab, Name: "Renamed", Address: "https://site.test/api"}); err != nil {
			t.Errorf("another name: %v", err)
		}
		h.watch(t, time.Hour)
		calls := h.world.all()[before:]
		if slices.ContainsFunc(calls, func(call siteCall) bool { return call.address == "https://site.test/api" }) || len(calls) == 0 {
			t.Errorf("the calls are %+v, want only those of the other site", calls)
		}
		if on, err := h.service.Switch(t.Context(), site.ID, true); err != nil || on.Off {
			t.Fatalf("Switch = %+v, %v", on, err)
		}
		before = len(h.world.all())
		h.watch(t, 59*time.Second)
		if calls := h.world.all()[before:]; len(calls) != 1 || calls[0].address != "https://site.test/api" {
			t.Errorf("within a minute after the on: %+v, want one call to the site", calls)
		}
	})
}

// The site refuses the key. Six hours later it is down for a moment, and then its list
// answers again. The key is still wrong, so the site must not look well.
func TestAnotherFailureDoesNotHideARefusedKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.refuses["search"] = &core.IndexerError{Operation: "search", Kind: core.IndexerUnauthorized}
		if _, err := h.service.Test(t.Context(), site.ID); err == nil {
			t.Fatal("the test passed")
		}
		h.world.refuses["capabilities"] = &core.IndexerError{Operation: "capabilities", Kind: core.IndexerUnavailable}
		h.watch(t, 6*time.Hour+2*time.Minute)
		if failure := h.failure(t, site.ID); failure.Reason != "unavailable" || failure.Count != 2 {
			t.Fatalf("while the site is down: %+v", failure)
		}
		delete(h.world.refuses, "capabilities")
		h.watch(t, time.Hour)
		if failure := h.failure(t, site.ID); failure.Reason != "unauthorized" || failure.Count != 3 {
			t.Errorf("the site is up, and still refuses the key: %+v", failure)
		}
		delete(h.world.refuses, "search")
		if _, err := h.service.Test(t.Context(), site.ID); err != nil || h.failure(t, site.ID).Count != 0 {
			t.Errorf("the key works again: %v, %+v", err, h.failure(t, site.ID))
		}
	})
}

// Somebody changes the name while a check runs. Its failure is still about this site. After
// a change of the address it is not.
func TestAChangeDuringACheck(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*indexer.Settings)
		want   int
	}{
		"another name":    {func(s *indexer.Settings) { s.Name = "New name" }, 1},
		"another address": {func(s *indexer.Settings) { s.Address = "https://site.test/other" }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.create(t, usual())
				time.Sleep(time.Minute)
				h.world.delay = 5 * time.Second
				h.world.refuses["capabilities"] = &core.IndexerError{Operation: "capabilities", Kind: core.IndexerUnavailable}
				done := make(chan error, 1)
				go func() { _, err := h.service.Test(t.Context(), site.ID); done <- err }()
				time.Sleep(time.Second)
				h.world.mu.Lock() // The check under way already has its answer.
				delete(h.world.refuses, "capabilities")
				h.world.mu.Unlock()
				settings := usual()
				settings.APIKey = core.SecretText{}
				test.change(&settings)
				if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil {
					t.Fatalf("Update: %v", err)
				}
				if err := <-done; err == nil {
					t.Error("the failed check passed")
				}
				if failure := h.failure(t, site.ID); failure.Count != test.want {
					t.Errorf("the site has %+v, want %d failures", failure, test.want)
				}
			})
		})
	}
}

// The site leads to another host, and the operator allows that host. Bloom checks the site
// with the change, so nobody waits for the next try. Without that failure, or for a site
// that is off, a change of the hosts needs no call.
func TestAllowingTheRefusedHostChecksTheSiteAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		settings := usual()
		settings.APIKey = core.SecretText{}
		allow := func(revision int64, hosts ...string) int {
			t.Helper()
			before := len(h.world.all())
			settings.Hosts = hosts
			if _, err := h.service.Update(t.Context(), site.ID, revision, settings); err != nil {
				t.Fatalf("Update: %v", err)
			}
			return len(h.world.all()) - before
		}
		if calls := allow(1, "cdn.test"); calls != 0 {
			t.Errorf("a site that works got %d calls", calls)
		}
		h.world.refuses["search"] = &core.IndexerError{Operation: "search", Kind: core.IndexerBlocked, Reason: "host_not_allowed", Host: "files.test"}
		if _, err := h.service.Test(t.Context(), site.ID); err == nil {
			t.Fatal("the test passed")
		}
		delete(h.world.refuses, "search")
		if calls := allow(2, "cdn.test", "files.test"); calls == 0 || h.failure(t, site.ID).Count != 0 {
			t.Errorf("after %d calls the site has %+v, want a check and no failure", calls, h.failure(t, site.ID))
		}
	})
}

// Two processes check the site one after the other, and both checks fail.
func TestTwoProcessesCountEachFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.refuses["capabilities"] = &core.IndexerError{Operation: "capabilities", Kind: core.IndexerUnavailable}
		h.watch(t, 16*time.Minute)
		h.watch(t, 16*time.Minute)
		if failure := h.failure(t, site.ID); failure.Count != 2 {
			t.Errorf("the site has %+v, want 2 failures", failure)
		}
	})
}

// Two people press Test at the same moment.
func TestTwoTestsAtOnceCountEachFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.refuses["capabilities"] = &core.IndexerError{Operation: "capabilities", Kind: core.IndexerUnavailable}
		var group sync.WaitGroup
		for range 2 {
			group.Go(func() {
				if _, err := h.service.Test(t.Context(), site.ID); err == nil {
					t.Error("the test passed")
				}
			})
		}
		group.Wait()
		if failure := h.failure(t, site.ID); failure.Count != 2 {
			t.Errorf("the site has %+v, want 2 failures", failure)
		}
	})
}

// The operator turns the site off, or changes its address, while a call is under way. A
// redirect is a new call, and must not start any more.
func TestARedirectOfASiteThatIsOff(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *harness, string){
		"turned off": func(t *testing.T, h *harness, id string) {
			t.Helper()
			if _, err := h.service.Switch(t.Context(), id, false); err != nil {
				t.Fatal(err)
			}
		},
		"removed": func(t *testing.T, h *harness, id string) {
			t.Helper()
			if err := h.service.Delete(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.create(t, usual())
				time.Sleep(time.Minute)
				h.world.delay, h.world.redirects = 5*time.Second, true
				before := len(h.world.all())
				done := make(chan error, 1)
				go func() { _, err := h.service.Test(t.Context(), site.ID); done <- err }()
				time.Sleep(time.Second)
				change(t, h, site.ID)
				err := <-done
				if calls := h.world.all()[before:]; err == nil || len(calls) != 1 {
					t.Errorf("Test = %v with the calls %+v, want only the first one", err, calls)
				}
			})
		})
	}
}
