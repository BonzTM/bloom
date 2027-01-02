package indexer_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

var anything = core.ReleaseQuery{Kind: core.ReleaseText, Text: "ubuntu"}

// searchAtOnce starts searches at the same moment.
func (h *harness) searchAtOnce(t *testing.T, id string, count int) []error {
	t.Helper()
	failures := make([]error, count)
	var group sync.WaitGroup
	for index := range failures {
		group.Go(func() {
			_, failures[index] = h.service.SearchSite(t.Context(), id, anything, time.Now().Add(30*time.Second))
		})
	}
	group.Wait()
	return failures
}

func paused(err error) core.IndexerPauseError {
	if pause, ok := errors.AsType[*core.IndexerPauseError](err); ok {
		return *pause
	}
	return core.IndexerPauseError{}
}

// IX-7 for searches.
func TestADailyLimitOfSearches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		limit := 5
		settings := usual()
		settings.SearchesPerDay = &limit
		site := h.create(t, settings)
		time.Sleep(time.Minute)
		if _, err := h.service.Test(t.Context(), site.ID); err != nil { // It does not count.
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		before, began := len(h.world.all()), time.Now()
		refused := slices.DeleteFunc(h.searchAtOnce(t, site.ID, 10), func(err error) bool { return err == nil })
		calls := h.world.all()[before:]
		if len(calls) != 5 || len(refused) != 5 {
			t.Fatalf("%d calls, and %d refused; want 5 and 5", len(calls), len(refused))
		}
		for index := 1; index < len(calls); index++ {
			if gap := calls[index].at.Sub(calls[index-1].at); gap < 2*time.Second {
				t.Errorf("call %d came %s after the one before", index, gap)
			}
		}
		for _, err := range refused {
			if pause := paused(err); pause.Pause != core.IndexerPauseLimit || pause.Until.Sub(began).Round(time.Minute) != 24*time.Hour {
				t.Errorf("refused with %v until %s", err, pause.Until)
			}
		}
		time.Sleep(24*time.Hour - time.Since(calls[0].at) + time.Second) // Only the first one is a day old.
		one, two := h.searchAtOnce(t, site.ID, 1)[0], h.searchAtOnce(t, site.ID, 1)[0]
		if one != nil || paused(two).Pause != core.IndexerPauseLimit {
			t.Errorf("a day after the first search, one more: %v, and a second one: %v", one, two)
		}
		settings.APIKey, settings.SearchesPerDay = core.SecretText{}, nil
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil {
			t.Fatal(err)
		}
		if got := h.searchAtOnce(t, site.ID, 1); got[0] != nil {
			t.Errorf("without the limit: %v", got[0])
		}
	})
}

// The operator lowers the limit while searches wait for their turn.
func TestALowerLimitCountsForSearchesThatWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		limit, lower := 5, 2
		settings := usual()
		settings.SearchesPerDay = &limit
		site := h.create(t, settings)
		time.Sleep(time.Minute)
		before := len(h.world.all())
		go func() {
			time.Sleep(time.Second)
			settings.APIKey, settings.SearchesPerDay = core.SecretText{}, &lower
			if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil {
				t.Error(err)
			}
		}()
		h.searchAtOnce(t, site.ID, 5)
		if calls := len(h.world.all()) - before; calls != 2 {
			t.Errorf("%d searches went out, want the 2 of the new limit", calls)
		}
	})
}

// A site asks for a pause, and its daily limit is reached too. Only the later end helps.
func TestTheLaterEndOfAWaitAndALimit(t *testing.T) {
	for name, test := range map[string]struct {
		wait, limit time.Duration
		want        core.IndexerPause
	}{
		"the wait ends later":  {10 * time.Minute, 5 * time.Minute, core.IndexerPauseWait},
		"the limit ends later": {10 * time.Minute, 3 * time.Hour, core.IndexerPauseLimit},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				limit := 1
				settings := usual()
				settings.SearchesPerDay = &limit
				site := h.create(t, settings)
				time.Sleep(time.Minute)
				h.world.refuses["search"] = &core.IndexerError{Operation: "search", Kind: core.IndexerLimited, RetryAfter: test.wait}
				if _, err := h.service.Test(t.Context(), site.ID); err == nil {
					t.Fatal("the site did not ask for a pause")
				}
				now := time.Now()
				h.store.uses = append(h.store.uses, core.IndexerUse{ID: "one", SiteID: site.ID, Kind: core.IndexerUseSearch, At: now.Add(test.limit - core.IndexerLimitPeriod)})
				pause := paused(h.searchAtOnce(t, site.ID, 1)[0])
				if pause.Pause != test.want || pause.Until.Sub(now).Round(time.Minute) != max(test.wait, test.limit) || (pause.Reason != "") != (test.want == core.IndexerPauseWait) {
					t.Errorf("the pause is %+v, want %s for %s", pause, test.want, max(test.wait, test.limit))
				}
			})
		})
	}
}

// The control of IX-7.
func TestWithoutALimitAllSearchesArrive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		before, began := len(h.world.all()), time.Now()
		if failures := errors.Join(h.searchAtOnce(t, site.ID, 10)...); failures != nil || len(h.world.all())-before != 10 || time.Since(began) > 30*time.Second {
			t.Errorf("%d of 10 searches arrived in %s: %v", len(h.world.all())-before, time.Since(began), failures)
		}
	})
}

// The module goes off while a search waits for its turn. It was never sent, so it does not count.
func TestASearchThatWasNotSentDoesNotCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		limit := 1
		settings := usual()
		settings.SearchesPerDay = &limit
		site := h.create(t, settings)
		h.gate.set(true)
		if got := h.searchAtOnce(t, site.ID, 1); !errors.Is(got[0], core.ErrModuleOff) {
			t.Errorf("while the module is off: %v", got[0])
		}
		h.gate.set(false)
		if got := h.searchAtOnce(t, site.ID, 1); got[0] != nil {
			t.Errorf("the one search of the day: %v", got[0])
		}
	})
}

// A search at a site that fails, and the next ones.
func TestASearchAndTheStateOfItsSite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.refuses["search"] = &core.IndexerError{Operation: "search", Kind: core.IndexerLimited, RetryAfter: 10 * time.Minute}
		var failed *core.IndexerError
		if got := h.searchAtOnce(t, site.ID, 1); !errors.As(got[0], &failed) || h.failure(t, site.ID).Count != 1 {
			t.Errorf("a refused search: %v, and the site has %+v", got[0], h.failure(t, site.ID))
		}
		before := len(h.world.all())
		pause := paused(h.searchAtOnce(t, site.ID, 1)[0])
		if pause.Pause != core.IndexerPauseWait || pause.Reason != "limited" || !pause.Until.Equal(h.failure(t, site.ID).WaitUntil) || len(h.world.all()) != before {
			t.Errorf("during the wait: %+v with %d calls", pause, len(h.world.all())-before)
		}
		delete(h.world.refuses, "search")
		time.Sleep(11 * time.Minute)
		if got := h.searchAtOnce(t, site.ID, 1); got[0] != nil || h.failure(t, site.ID).Count != 0 {
			t.Errorf("after the wait: %v, and the site has %+v", got[0], h.failure(t, site.ID))
		}
		if _, err := h.service.Switch(t.Context(), site.ID, false); err != nil {
			t.Fatal(err)
		}
		if got := h.searchAtOnce(t, site.ID, 1); !errors.Is(got[0], core.ErrIndexerSiteOff) {
			t.Errorf("a site that is off: %v", got[0])
		}
	})
}

// A slow site keeps one search for 20 seconds. Those behind it end in time, and the site is
// not blamed for the one that never got its turn.
func TestASearchEndsInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.delay = 20 * time.Second
		began := time.Now()
		got := h.searchAtOnce(t, site.ID, 3)
		var results, timeouts, turnless int
		for _, err := range got {
			switch {
			case err == nil:
				results++
			case errors.Is(err, context.DeadlineExceeded):
				timeouts++
			case errors.Is(err, core.ErrIndexerBusy) || paused(err).Pause == core.IndexerPauseWait: // It waits since the timeout.
				turnless++
			}
		}
		if results != 1 || timeouts != 1 || turnless != 1 || time.Since(began) > 31*time.Second {
			t.Errorf("after %s: %v; want one result, one timeout, and one without a turn", time.Since(began), got)
		}
	})
}

// A site moves to another program behind the same address, and answers for torrents now. That
// is no good answer, and it does not end a failure for the same reason.
func TestASearchAtASiteThatSpeaksTheOtherProtocol(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		time.Sleep(time.Minute)
		h.world.speaks = core.IndexerTorznab
		for count := 1; count <= 2; count++ {
			var failed *core.IndexerError
			if err := h.searchAtOnce(t, site.ID, 1)[0]; !errors.As(err, &failed) || failed.Kind != core.IndexerWrongProtocol {
				t.Errorf("search %d: %v, want the wrong protocol", count, err)
			}
			if failure := h.failure(t, site.ID); failure.Count != count || failure.Reason != string(core.IndexerWrongProtocol) || !failure.NeedsSearch {
				t.Errorf("after search %d the site has %+v", count, failure)
			}
			time.Sleep(6 * time.Minute)
		}
		h.world.speaks = core.IndexerNewznab
		if err := h.searchAtOnce(t, site.ID, 1)[0]; err != nil || h.failure(t, site.ID).Count != 0 {
			t.Errorf("after the repair: %v, and the site has %+v", err, h.failure(t, site.ID))
		}
	})
}
