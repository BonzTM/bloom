package runtime

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/helper"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/secrets"
)

// These scenarios of OP-5 use the real worker of the sites. Nobody searches, so each site
// gets one light call in 15 minutes.

// addIndexers gives the module its sites. Only what the sites answer is fake.
func (r *alertRig) addIndexers(module *module, clock core.Clock, logger *slog.Logger) {
	r.Helper()
	store, err := db.NewIndexerSiteStore(r.pool, r.driver)
	if err != nil {
		r.Fatal(err)
	}
	cipher, err := secrets.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		r.Fatal(err)
	}
	r.indexers, err = indexer.NewService(indexer.Dependencies{
		Store: store, Cipher: cipher, Gate: module.gate, Clock: clock, Logger: logger,
		SwitchedAt: func(context.Context) (time.Time, error) { return time.Time{}, nil },
		// None of these sites has a definition.
		Definitions: &sets.Catalog{}, NewDefinitionSite: indexer.NewDefinitionSites(nil, nil, nil), Helper: &helper.Service{},
		NewSite: func(site core.IndexerSite, _ core.SecretText, _ func(context.Context) error) (indexer.SiteClient, error) {
			return alertSite{r, site.Name}, nil
		},
	})
	if err != nil {
		r.Fatal(err)
	}
	module.workers = []worker{{name: "indexer sites", run: r.indexers.Run}}
	module.alerts = []core.AlertSource{r.indexers}
}

type alertSite struct {
	rig  *alertRig
	name string
}

func (s alertSite) answer() error {
	s.rig.mu.Lock()
	defer s.rig.mu.Unlock()
	if failure := s.rig.down[s.name]; failure != nil {
		return failure
	}
	return nil
}

func (s alertSite) Capabilities(context.Context) (core.IndexerCapabilities, error) {
	return core.IndexerCapabilities{}, s.answer()
}

func (s alertSite) Search(context.Context, core.IndexerQuery) (core.IndexerResults, error) {
	return core.IndexerResults{Protocol: core.IndexerNewznab}, s.answer()
}

func (alertSite) Fetch(context.Context, core.SecretText) (core.IndexerFile, error) {
	return core.IndexerFile{}, errors.New("not used")
}

func (alertSite) HoldsSecret(string) bool { return false }

// useIndexers adds three sites that work, in place of the download manager.
func (r *alertRig) useIndexers() {
	r.Helper()
	r.useSites, r.deleted, r.labels = true, true, []string{"All indexers", "Alpha", "Beta", "Gamma"}
	store, err := db.NewIndexerSiteStore(r.pool, r.driver)
	if err != nil {
		r.Fatal(err)
	}
	now := core.NormalizeTime(time.Now())
	for _, name := range r.labels[1:] {
		id, err := core.NewID()
		if err != nil {
			r.Fatal(err)
		}
		if err := store.CreateIndexerSite(r.Context(), core.IndexerSiteRecord{
			ID: id, Protocol: core.IndexerNewznab, Name: name, Address: "https://10.9.8.7:7878/api", Revision: 1, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			r.Fatal(err)
		}
	}
}

// fail makes sites fail, and returns when Bloom knows it of each one.
func (r *alertRig) fail(failure core.IndexerError, names ...string) {
	r.Helper()
	r.set(func() {
		r.down = make(map[string]*core.IndexerError)
		for _, name := range names {
			r.down[name] = &failure
		}
	})
	for range 20 {
		failed := 0
		for _, site := range r.sites() {
			if site.Failure != nil {
				failed++
			}
		}
		if failed == len(names) {
			return
		}
		time.Sleep(time.Minute)
	}
	r.Fatal("the light calls did not show the failures within 20 minutes")
}

func (r *alertRig) recover(names ...string) {
	r.set(func() {
		for _, name := range names {
			delete(r.down, name)
		}
	})
}

func (r *alertRig) sites() []core.IndexerSite {
	r.Helper()
	sites, err := r.indexers.List(r.Context(), "", 100)
	if err != nil {
		r.Fatal(err)
	}
	return sites
}

// testAll is an operator who presses Test for each site.
func (r *alertRig) testAll() {
	r.Helper()
	for _, site := range r.sites() {
		if _, err := r.indexers.Test(r.Context(), site.ID); err != nil {
			r.Error(err)
		}
	}
}

var siteIsAway = core.IndexerError{Operation: "capabilities", Kind: core.IndexerUnavailable}

func alertNoIndexer(r *alertRig) {
	r.useIndexers()
	defer r.start(&movedClock{})()
	time.Sleep(time.Hour)
	r.fail(siteIsAway, "Alpha", "Beta", "Gamma")
	time.Sleep(28 * time.Minute)
	r.want("28 minutes after the failures")
	time.Sleep(4 * time.Minute)
	r.want("32 minutes after the failures", "wants opened")
	r.recover("Alpha", "Beta", "Gamma")
	time.Sleep(14 * time.Minute)
	r.want("no site can have worked for 15 minutes", "wants opened")
	time.Sleep(20 * time.Minute)
	r.want("the sites work again", "wants opened", "wants ended")
}

// alertIndexersAskForADay is the second run of OP-5: each site fails once, and its
// Retry-After forbids the second call.
func alertIndexersAskForADay(r *alertRig) {
	r.useIndexers()
	defer r.start(&movedClock{})()
	time.Sleep(time.Minute)
	busy := siteIsAway
	busy.RetryAfter = 24 * time.Hour
	r.fail(busy, "Alpha", "Beta", "Gamma")
	time.Sleep(28 * time.Minute)
	r.want("28 minutes after the failures")
	time.Sleep(4 * time.Minute)
	r.want("32 minutes after the failures", "wants opened")
	r.recover("Alpha", "Beta", "Gamma")
	time.Sleep(3 * time.Hour)
	r.want("the wait allows no call that could work", "wants opened")
	r.testAll()
	time.Sleep(14 * time.Minute)
	r.want("14 minutes after the test", "wants opened")
	time.Sleep(3 * time.Minute)
	r.want("17 minutes after the test", "wants opened", "wants ended")
}

func alertOneIndexerWorks(r *alertRig) {
	r.useIndexers()
	defer r.start(&movedClock{})()
	r.fail(siteIsAway, "Alpha", "Beta")
	r.wantFewWrites("while the day of a site is counted")
	time.Sleep(22*time.Hour + 55*time.Minute)
	r.want("almost a day with one good site")
	time.Sleep(10 * time.Minute)
	r.want("a day with one good site", "wants opened", "wants opened")
	if _, err := r.indexers.Switch(r.Context(), r.sites()[0].ID, false); err != nil { // Alpha is the first by name.
		r.Fatal(err)
	}
	time.Sleep(time.Hour)
	r.wantOpen(1)
	r.recover("Beta")
	time.Sleep(90 * time.Minute)
	r.want("one is off, and the other works again", "wants opened", "wants opened", "wants ended")
}

func alertIndexersRecover(r *alertRig) {
	r.useIndexers()
	defer r.start(&movedClock{})()
	r.fail(siteIsAway, "Alpha", "Beta", "Gamma")
	time.Sleep(26 * time.Hour)
	r.want("one message for all sites, and none for each", "wants opened")
	r.recover("Gamma")
	time.Sleep(90 * time.Minute)
	r.want("one works, and the others have failed for a day", "wants opened", "wants ended", "wants opened", "wants opened")
}

func alertIndexersOff(r *alertRig) {
	r.useIndexers()
	defer r.start(&movedClock{})()
	r.fail(siteIsAway, "Alpha", "Beta", "Gamma")
	time.Sleep(20 * time.Minute)
	r.set(func() { r.on = false })
	time.Sleep(2 * time.Hour)
	r.want("the module went off after 20 minutes")
	r.set(func() { r.on = true })
	time.Sleep(35 * time.Minute)
	r.want("the module is on again", "wants opened")
	for _, site := range r.sites() {
		if err := r.indexers.Delete(r.Context(), site.ID); err != nil {
			r.Fatal(err)
		}
	}
	time.Sleep(time.Hour)
	r.want("the operator removed all sites", "wants opened")
	r.wantOpen(0)
}

// alertIndexerWorksOnce: an operator presses Test, and the site answers. Seconds later it is
// away again. The looks at the alerts are 15 seconds apart, and none sees the good answer.
func alertIndexerWorksOnce(r *alertRig) {
	r.useIndexers()
	defer r.start(&movedClock{})()
	r.fail(siteIsAway, "Alpha", "Beta", "Gamma")
	time.Sleep(25*time.Minute + time.Second)
	alpha := r.sites()[0].ID
	began := time.Now()
	r.recover("Alpha")
	if _, err := r.indexers.Test(r.Context(), alpha); err != nil {
		r.Fatal(err)
	}
	r.set(func() { r.down["Alpha"] = &siteIsAway })
	if _, err := r.indexers.Test(r.Context(), alpha); err == nil {
		r.Fatal("the site works again")
	}
	if took := time.Since(began); took > 10*time.Second { // It began 4 seconds after a look.
		r.Fatalf("the answer and the next failure took %s, so a look could see the answer", took)
	}
	time.Sleep(28 * time.Minute)
	r.want("28 minutes after the good answer")
	time.Sleep(4 * time.Minute)
	r.want("32 minutes after the good answer", "wants opened")
}

// alertDatabaseAwayAfterFailure: the time in which Bloom could not check does not count.
func alertDatabaseAwayAfterFailure(r *alertRig) {
	r.useIndexers()
	defer r.start(&movedClock{})()
	r.fail(siteIsAway, "Alpha", "Beta", "Gamma")
	time.Sleep(time.Minute)
	r.databaseAway(30 * time.Minute)
	time.Sleep(26 * time.Minute)
	r.want("27 minutes of failures, and 30 minutes without a database")
	time.Sleep(5 * time.Minute)
	r.want("32 minutes of failures", "wants opened")
}

func alertDatabaseAwayWhileQuiet(r *alertRig) {
	r.useIndexers()
	defer r.start(&movedClock{})()
	r.fail(siteIsAway, "Alpha", "Beta", "Gamma")
	time.Sleep(32 * time.Minute)
	r.want("32 minutes of failures", "wants opened")
	alpha := r.sites()[0].ID
	r.recover("Alpha", "Beta", "Gamma")
	if _, err := r.indexers.Test(r.Context(), alpha); err != nil {
		r.Fatal(err)
	}
	time.Sleep(5 * time.Minute)
	r.databaseAway(30 * time.Minute)
	time.Sleep(8 * time.Minute)
	r.want("13 minutes with an indexer that works, and 30 minutes without a database", "wants opened")
	time.Sleep(4 * time.Minute)
	r.want("17 minutes with an indexer that works", "wants opened", "wants ended")
}

func alertIndexersStopped(r *alertRig) {
	r.useIndexers()
	stop := r.start(&movedClock{})
	r.fail(siteIsAway, "Alpha", "Beta", "Gamma")
	time.Sleep(20 * time.Minute)
	stop()
	time.Sleep(5 * time.Hour)
	defer r.start(&movedClock{})()
	time.Sleep(8 * time.Minute)
	r.want("28 minutes of failures, and 5 hours in which Bloom was stopped")
	time.Sleep(4 * time.Minute)
	r.want("32 minutes of failures", "wants opened")
}
