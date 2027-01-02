//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

const allIndexers = "All indexers"

var searchAlerts = flag.Bool("search-alerts", false, "only the alerts after 5 searches, in real time: takes about 55 minutes")

var errNoCall = errors.New("no such call at the sites")

// searchAlertChecks are OP-5 of spec 0006 in real time, each on its own installation.
var searchAlertChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *site)
}{
	{"sites-fail", checkSitesFail},
	{"sites-ask-for-a-day", checkSitesAskForADay},
	{"one-site-works", checkOneSiteWorks},
	{"no-site", checkNoSite},
	{"module-off", checkModuleOffAfterFailures},
}

// TestSearchAlerts takes about 55 minutes, nearly all of it waiting, and runs only when asked for.
func TestSearchAlerts(t *testing.T) {
	if !*searchAlerts {
		return
	}
	t.Parallel()
	ctx := expect(t, len(searchAlertChecks)*len(strings.Split(*engines, ",")), 90*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		for _, check := range searchAlertChecks {
			t.Run(engine+"/"+check.name, func(t *testing.T) {
				t.Parallel()
				s := newSite(ctx, t, engine, engine+"-"+check.name, *binary)
				t.Cleanup(func() { record(t, s.evidence) })
				s.switchModule(ctx, t, "indexers", true)
				s.addProvenChannel(ctx, t, "alerts-wanted", true)
				s.addProvenChannel(ctx, t, "alerts-off", false)
				check.run(ctx, t, s)
			})
		}
	}
}

// addProvenChannel sends a test message too, so that silence later means that no alert came.
func (s *site) addProvenChannel(ctx context.Context, t *testing.T, name string, wants bool) {
	t.Helper()
	id := s.addAlertChannel(ctx, t, name, wants)
	before := len(s.webhook.Calls(http.MethodPost, "/"+name)) // Saving a channel sends one too.
	s.do(ctx, t, http.StatusOK, name+"-test", http.MethodPost, "/notification-channels/"+id+"/test", nil, nil)
	if got := len(s.webhook.Calls(http.MethodPost, "/"+name)); got != before+1 {
		t.Fatalf("%s got %d messages after the test, want %d", name, got, before+1)
	}
}

func (s *site) addSites(ctx context.Context, t *testing.T, paths ...string) []indexerSite {
	t.Helper()
	saved := make([]indexerSite, len(paths))
	for index, path := range paths {
		s.do(ctx, t, http.StatusCreated, "site-"+path, http.MethodPost, "/indexers/sites", s.newIndexer("Site "+path, "newznab", "/"+path+"/api", standin.IndexerKey), &saved[index])
	}
	return saved
}

// searchFiveTimes is a person who tries again each minute.
func (s *site) searchFiveTimes(ctx context.Context, t *testing.T) (began time.Time) {
	t.Helper()
	began = time.Now()
	for index := range 5 {
		sleepUntil(ctx, t, began.Add(time.Duration(index)*time.Minute))
		s.do(ctx, t, http.StatusAccepted, "search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "ubuntu"}, nil)
	}
	return began
}

func sleepUntil(ctx context.Context, t *testing.T, at time.Time) {
	t.Helper()
	select {
	case <-time.After(time.Until(at)):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// firstCall is the first call at the sites since a moment that got this status.
func (s *site) firstCall(status int, since time.Time) (standin.Call, error) {
	calls := s.indexer.Calls(http.MethodGet, "/")
	index := slices.IndexFunc(calls, func(call standin.Call) bool { return call.Status == status && !call.At.Before(since) })
	if index < 0 {
		return standin.Call{}, errNoCall
	}
	return calls[index], nil
}

// opensOnce waits until minute 35. It returns after one message, which came in time. opened
// runs when that message is there.
func (s *site) opensOnce(ctx context.Context, t *testing.T, began time.Time, opened func()) {
	t.Helper()
	failed, err := s.firstCall(http.StatusServiceUnavailable, began)
	if err != nil {
		t.Fatal(err)
	}
	sleepUntil(ctx, t, failed.At.Add(10*time.Minute))
	s.silent(t, "in the first 10 minutes", "/alerts-wanted", "/alerts-off")
	s.wait(ctx, t, time.Until(failed.At.Add(35*time.Minute)), "the alert opens by minute 35", s.gotAlerts("alert.opened"))
	s.openAlertOf(ctx, t, allIndexers, "", true)
	opened()
	sleepUntil(ctx, t, failed.At.Add(35*time.Minute))
	if err := s.gotAlerts("alert.opened")(ctx); err != nil {
		t.Fatalf("by minute 35: %v", err)
	}
	s.silent(t, "by minute 35", "/alerts-off")
	t.Logf("opened %s after the first failed call", s.alertCalls()[0].At.Sub(failed.At).Round(time.Second))
}

// longestWait is how long Bloom leaves a site alone after the failures of half an hour: 20
// minutes, until its next look for quiet sites.
const longestWait = 22 * time.Minute

// endsOnce waits for the end, 15 minutes after the first good call since a moment. A look
// every 15 seconds and the sender, which also takes up to 15, come on top.
func (s *site) endsOnce(ctx context.Context, t *testing.T, since time.Time) {
	t.Helper()
	var good standin.Call
	s.wait(ctx, t, longestWait, "a site gives a good answer", func(context.Context) (err error) {
		good, err = s.firstCall(http.StatusOK, since)
		return err
	})
	t.Logf("the first good call came %s after the sites worked again", good.At.Sub(since).Round(time.Second))
	s.wait(ctx, t, 18*time.Minute, "the alert ends", s.gotAlerts("alert.opened", "alert.ended"))
	took := s.alertCalls()[1].At.Sub(good.At)
	t.Logf("ended %s after the first good call", took.Round(time.Second))
	if took < 15*time.Minute-time.Second || took > 17*time.Minute {
		t.Errorf("the end came %s after the first good call, want 15 minutes", took)
	}
	s.openAlertOf(ctx, t, allIndexers, "", false)
	s.silent(t, "at the end", "/alerts-off")
	s.noSecretIn(t, allIndexers, s.indexer.URL)
}

// alertCalls are the messages about alerts, without the test message.
func (s *site) alertCalls() []standin.Call {
	return slices.DeleteFunc(s.webhook.Calls(http.MethodPost, "/alerts-wanted"), func(call standin.Call) bool {
		return !strings.Contains(call.Body, `"alert.`)
	})
}

func (s *site) silent(t *testing.T, when string, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if found, err := alertMessages(s.webhook, path); err != nil || len(found) != 0 {
			t.Errorf("%s: %s got %+v, %v", when, path, found, err)
		}
	}
}

// checkSitesFail: the alert ends after the next call that the waits allow. Nobody presses Test.
func checkSitesFail(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.addSites(ctx, t, "newznab", "empty", "three")
	s.indexer.Away(0)
	var works time.Time
	s.opensOnce(ctx, t, s.searchFiveTimes(ctx, t), func() {
		works = time.Now()
		s.indexer.Back()
	})
	s.endsOnce(ctx, t, works)
}

// checkSitesAskForADay: each site is called once, and then not before somebody presses Test.
func checkSitesAskForADay(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	sites := s.addSites(ctx, t, "newznab", "empty", "three")
	s.indexer.Away(24 * time.Hour)
	began := s.searchFiveTimes(ctx, t)
	s.opensOnce(ctx, t, began, func() {})
	for _, path := range []string{"/newznab", "/empty", "/three"} {
		calls := slices.DeleteFunc(s.indexer.Calls(http.MethodGet, path), func(call standin.Call) bool { return call.At.Before(began) })
		if len(calls) != 1 {
			t.Errorf("%s was called %d times in the 24 hours that it asked for, want once", path, len(calls))
		}
	}
	works := time.Now()
	s.indexer.Back()
	s.do(ctx, t, http.StatusOK, "test-site", http.MethodPost, "/indexers/sites/"+sites[0].ID+"/test", nil, nil)
	s.endsOnce(ctx, t, works)
}

// staysSilent is the control: no alert in 35 minutes.
func (s *site) staysSilent(ctx context.Context, t *testing.T, began time.Time) {
	t.Helper()
	sleepUntil(ctx, t, began.Add(35*time.Minute))
	s.silent(t, "in 35 minutes", "/alerts-wanted", "/alerts-off")
}

func checkOneSiteWorks(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.addSites(ctx, t, "newznab", "broken", "silent")
	s.indexer.Trouble(true)
	began := s.searchFiveTimes(ctx, t)
	s.staysSilent(ctx, t, began)
	if _, err := s.firstCall(http.StatusInternalServerError, began); err != nil {
		t.Errorf("no site failed, so the silence proves nothing: %v", err)
	}
	if _, err := s.firstCall(http.StatusOK, began); err != nil {
		t.Errorf("no site worked: %v", err)
	}
}

func checkNoSite(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.staysSilent(ctx, t, s.searchFiveTimes(ctx, t))
}

func checkModuleOffAfterFailures(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.addSites(ctx, t, "newznab", "empty", "three")
	s.indexer.Away(0)
	began := s.searchFiveTimes(ctx, t)
	if _, err := s.firstCall(http.StatusServiceUnavailable, began); err != nil {
		t.Fatalf("no site failed, so the silence would prove nothing: %v", err)
	}
	s.switchModule(ctx, t, "indexers", false)
	s.staysSilent(ctx, t, began)
}
