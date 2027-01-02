//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// The requests that the newer version leaves behind, by their TMDB number. A
// movie goes to Radarr and a season to Sonarr.
const (
	movieWaits, movieInterrupted, movieUnsent, movieFinished = 5001, 5002, 5003, 5004
	showWaits, showInterrupted, showUnsent, showFinished     = 6001, 6002, 6003, 6004
	movieDeclined                                            = 5005
	// The older version left this one itself, before the upgrade.
	movieInterruptedBefore = 3008
)

// rollbackChecks run one after the other (spec 0002, AC-2).
var rollbackChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *site, *rollback)
}{
	{"back-left-behind", checkLeftBehind},
	{"back-records", checkOlderRecords},
	{"back-accounts", checkOlderAccounts},
	{"back-keys", checkOlderRefusesKeys},
	{"back-tracker", checkTrackerOnOlder},
	{"back-own-site", checkOwnSitesOnOlder},
	{"back-backup", checkBackupOfOlder},
	{"back-before-lease-end", checkBeforeLeaseEnd},
	{"back-after-lease-end", checkAfterLeaseEnd},
	{"back-alerts", checkAlertsBack},
	{"back-trail", checkTrailBack},
	{"back-calendar", checkCalendarBack},
	{"back-schedule", checkScheduleBack},
	{"forward-trail", checkTrailForward},
	{"again-keys", checkKeysAfterSecondUpgrade},
	{"forward-modules", checkModulesAfterReturn},
	{"forward-tracker", checkTrackerAfterReturn},
	{"forward-own-site", checkOwnSitesAfterReturn},
	{"forward-downloads", checkDownloadsAfterReturn},
	{"forward-helper", checkHelperAfterReturn},
	{"alerts-up-again", checkAlertsUpAgain},
	{"forward-definitions", checkDefinitionsAfterReturn},
	{"forward-schedule", checkScheduleForward},
}

// rollback is one installation that goes back to the older version.
type rollback struct {
	people    []*signedIn
	everybody map[string]identity
	requests  map[int]string // Request identifiers by TMDB number.
	key       string         // An API key of the newer version.
	downloads leftDownloads
	// knowsSessions tells whether the older version has the table of the sessions.
	knowsSessions bool
	before        records.Snapshot
	source        *definitionSource
	backups       string        // The directory for the scheduled ones.
	search        releaseSearch // A finished search of the newer version.
	// backAt is when the older version started again.
	backAt time.Time
	// forwardAt is when the newer version started once more.
	forwardAt time.Time
}

func TestRollback(t *testing.T) {
	if *older == "" {
		return // TestWorkers is the one that runs.
	}
	t.Parallel() // The upgrade and the step back have their own installations.
	ctx := expect(t, len(rollbackChecks)*len(strings.Split(*engines, ",")), 20*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			backups := t.TempDir()
			s := newSite(ctx, t, engine, engine+"-back", *older, "BLOOM_BACKUP_DIR="+backups)
			filled := &upgrade{}
			s.fill(ctx, t, filled, time.Hour)
			knowsSessions := s.keepsSessions(ctx, t) // Before the newer version adds the table.
			if err := s.bloom.Start(ctx, *binary); err != nil {
				t.Fatal(err)
			}
			state := &rollback{knowsSessions: knowsSessions, people: filled.people, everybody: filled.everybody, requests: map[int]string{}, backups: backups}
			state.key = s.leaveKey(ctx, t)
			state.source = s.useDefinitionSource(ctx, t)
			s.switchModule(ctx, t, "indexers", true)
			s.limitIndexer(ctx, t, s.addIndexer(ctx, t, "New site"))
			s.leaveSiteOff(ctx, t)
			s.definitionsLoaded(ctx, t)
			s.leaveSearchers(ctx, t)
			state.search = s.leaveSearch(ctx, t)
			s.leaveTrackers(ctx, t)
			s.helperSaved(ctx, t, s.helper.URL)
			s.leaveOwnSites(ctx, t)
			s.leaveHelpedSite(ctx, t, "Helped site")
			s.switchModule(ctx, t, "downloaders", true)
			s.addClient(ctx, t, "New client")
			s.leaveDownloads(ctx, t, state)
			s.trackersCompared(ctx, t)
			s.leaveRequests(ctx, t, state) // It ends Bloom.
			s.leaveAlerts(ctx, t)
			waitBackups(ctx, t, s, backups, 1)
			state.before = s.stoppedSnapshot(ctx, t)
			for _, check := range rollbackChecks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s, state)
				})
			}
		})
	}
}

// leaveKey makes an API key on the newer version and uses it once.
func (s *site) leaveKey(ctx context.Context, t *testing.T) string {
	t.Helper()
	var created struct{ Key string }
	s.do(ctx, t, http.StatusCreated, "api-key", http.MethodPost, "/me/api-keys", object{"name": "Script"}, &created)
	s.keyAnswers(ctx, t, created.Key, http.StatusOK)
	return created.Key
}

// keyAnswers calls with both headers that carry a key.
func (s *site) keyAnswers(ctx context.Context, t *testing.T, key string, want int) {
	t.Helper()
	for header, value := range map[string]string{"X-Api-Key": key, "Authorization": "Bearer " + key} {
		if status, body, err := s.bloom.Holder(header, value).Send(ctx, http.MethodGet, "/accounts", nil); err != nil || status != want {
			t.Errorf("a key in %s gets %d %s (%v), want %d", header, status, body, err, want)
		}
	}
}

// checkOlderRefusesKeys (OP-18 in spec 0006): a version without API keys accepts none.
func checkOlderRefusesKeys(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	if !olderHas(t, "/me/api-keys") {
		s.keyAnswers(ctx, t, state.key, http.StatusUnauthorized)
	}
}

// checkKeysAfterSecondUpgrade: the key is as it was, and works again.
func checkKeysAfterSecondUpgrade(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	keys := records.Snapshot{"api_keys": state.before["api_keys"]}
	if changed := records.Compare(keys, s.stoppedSnapshot(ctx, t)); len(keys["api_keys"].Rows) == 0 || len(changed) != 0 {
		t.Errorf("%d keys were stored, and these changed: %v", len(keys["api_keys"].Rows), changed)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	s.keyAnswers(ctx, t, state.key, http.StatusOK)
}

// leaveRequests makes the four kinds of request on the newer version, and kills it
// after both managers have a title and before Bloom recorded that.
func (s *site) leaveRequests(ctx context.Context, t *testing.T, state *rollback) {
	t.Helper()
	request := func(number int) string {
		if isShow(number) {
			state.requests[number] = s.ask(ctx, t, "series", number, 2)
		} else {
			state.requests[number] = s.ask(ctx, t, "movie", number)
		}
		return state.requests[number]
	}
	s.tmdb.Release(movieFinished, map[int]string{digital: inDays(9)})
	arrivals := s.jellyfin.AddLibrary("New arrivals", "movies")
	s.jellyfin.AddMovie(arrivals, "Title 5004", movieFinished)
	show := s.jellyfin.AddItem(arrivals, "Series", "Title 6004", object{"ProviderIds": object{"Tmdb": strconv.Itoa(showFinished)}})
	for episode := range 2 {
		s.jellyfin.AddItem(show, "Episode", fmt.Sprint("Episode ", episode+1), object{"ParentIndexNumber": 2, "IndexNumber": episode + 1})
	}
	for _, number := range []int{movieFinished, showFinished} {
		id := request(number)
		s.approve(ctx, t, id)
		s.waitStatus(ctx, t, id, "available")
	}
	s.wait(ctx, t, minutePass, "the calendar has the finished movie", func(ctx context.Context) error {
		lines, _, err := (&calendarSite{site: s}).calendar(ctx, "before-back", s.member)
		if err == nil && !slices.Contains(lines, fmt.Sprint(inDays(9), " digital ", movieFinished)) {
			err = fmt.Errorf("it has %q", lines)
		}
		return err
	})
	request(movieWaits)
	request(showWaits)
	s.do(ctx, t, http.StatusOK, "new-declined", http.MethodPost, "/requests/"+request(movieDeclined)+"/decline", object{"reason": "Not now"}, nil)

	// Each manager has its own queue. While it holds the answer for one title,
	// Bloom sends it nothing else.
	movie, season := s.radarr.Hold(movieInterrupted), s.sonarr.Hold(showInterrupted)
	s.approve(ctx, t, request(movieInterrupted))
	s.approve(ctx, t, request(showInterrupted))
	for _, accepted := range []<-chan struct{}{movie, season} {
		select {
		case <-accepted:
		case <-time.After(shortPass):
			t.Fatal("the newer version did not send the requests to both managers")
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	s.approve(ctx, t, request(movieUnsent))
	s.approve(ctx, t, request(showUnsent))
	if err := s.bloom.Kill(); err != nil {
		t.Fatal(err)
	}
	s.leaveObservation(ctx, t, state.requests[movieFinished])
}

// checkCalendarBack: an older version has no calendar. It asks TMDB for no dates and
// leaves the stored ones alone. One that has a calendar goes on with it, and loses no
// date. After the second upgrade they show at once.
func checkCalendarBack(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	calendar := &calendarSite{site: s}
	if before, since := calendar.datesCalls(time.Time{}), calendar.datesCalls(state.backAt); len(before) == 0 || len(since) != 0 && !olderHas(t, "/calendar") {
		t.Errorf("asked TMDB for dates %d times, %d of them on the older version, want some and none", len(before), len(since))
	}
	after := s.stoppedAfter(ctx, t)
	for _, name := range []string{"calendar_titles", "calendar_dates"} {
		if len(state.before[name].Rows) == 0 {
			t.Errorf("the table %s was empty before the step back, so nothing is proven", name)
		}
		for _, difference := range records.Compare(records.Snapshot{name: state.before[name]}, records.Snapshot{name: after[name]}) {
			if difference.What == records.LostRow || !olderHas(t, "/calendar") {
				t.Errorf("the older version changed the calendar: %s", difference)
			}
		}
	}
	s.tmdb.SetAway(true) // What shows now was stored before the step back.
	state.forwardAt = time.Now()
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	lines, _, err := calendar.calendar(ctx, "forward", s.member)
	if want := fmt.Sprint(inDays(9), " digital ", movieFinished); err != nil || !slices.Contains(lines, want) {
		t.Errorf("after the second upgrade the calendar has %q (%v), want %q", lines, err, want)
	}
	s.tmdb.SetAway(false)
}

func (s *site) stoppedAfter(ctx context.Context, t *testing.T) records.Snapshot {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	return s.stoppedSnapshot(ctx, t)
}

// requestRow returns the stored record of a request.
func (r *rollback) requestRow(t *testing.T, number int) records.Row {
	t.Helper()
	row := find(r.before["requests"], "provider_id", strconv.Itoa(number))
	if row == nil {
		t.Fatalf("no request for the title %d", number)
	}
	return row
}

// checkLeftBehind: the database has the four kinds of request. Without this, a
// later check could pass because a case never existed.
func checkLeftBehind(_ context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	for number, want := range map[int]string{
		movieWaits: "pending", showWaits: "pending", movieFinished: "available", showFinished: "available",
		movieUnsent: "approved", showUnsent: "approved",
		movieInterrupted: "approved leased", showInterrupted: "approved leased", movieInterruptedBefore: "approved leased",
	} {
		row := state.requestRow(t, number)
		got := text(row["status"])
		if text(row["dispatch_lease_token"]) != "" {
			got += " leased"
		}
		if got != want || (want != "available" && text(row["download_manager_item_id"]) != "") {
			t.Errorf("the request for %d is %q with the item %s, want %q without one", number, got, row["download_manager_item_id"], want)
		}
	}
	s.sent(t, map[int]standin.Sent{
		movieInterrupted: {Added: 1}, showInterrupted: {Added: 1}, movieInterruptedBefore: {Added: 1},
		movieFinished: {Added: 1}, showFinished: {Added: 1},
		movieWaits: {}, showWaits: {}, movieUnsent: {}, showUnsent: {},
	})
}

func leaseEnd(t *testing.T, row records.Row) time.Time {
	t.Helper()
	value := text(row["dispatch_lease_expires_at"])
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999-07"} {
		if end, err := time.Parse(layout, value); err == nil {
			return end
		}
	}
	t.Fatalf("the end of the lease is %q", value)
	return time.Time{}
}

// sentEarlier are the titles that the older version sent before the upgrade. It
// counts the one that Radarr refused too.
var sentEarlier = map[int]standin.Sent{
	3004: {Added: 1}, 3005: {Added: 1}, 3006: {Added: 1}, 3007: {Added: 1}, approvedUnsent: {Added: 1}, 4001: {Added: 1},
}

// sent compares everything that both managers got with what they should have. A
// title at the wrong manager, or one that nobody expects, is a difference too. The
// searches are at most the expected ones, because an interrupted one can run again.
func (s *site) sent(t *testing.T, want map[int]standin.Sent) {
	t.Helper()
	all := maps.Clone(sentEarlier)
	maps.Copy(all, want)
	for name, manager := range map[string]*standin.Manager{"Radarr": s.radarr, "Sonarr": s.sonarr} {
		got := manager.Sent()
		for number := range all {
			if _, ok := got[number]; !ok {
				got[number] = standin.Sent{}
			}
		}
		for number, count := range got {
			expected := all[number]
			if isShow(number) != (manager == s.sonarr) {
				expected = standin.Sent{}
			}
			if count.Added != expected.Added || count.Updated != expected.Updated || count.Searched > expected.Searched || count.Wrong != 0 {
				t.Errorf("%s got the title %d as %+v, want %+v", name, number, count, expected)
			}
		}
	}
}

// checkOlderAccounts: on the older version everybody is still signed in and can
// sign in again, with the permissions from before the upgrade.
func checkOlderAccounts(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	unchanged := func(before identity) identity { return before }
	sameSessions(ctx, t, state.people, unchanged)
	sameIdentities(t, state.everybody, s.identities(ctx, t))
}

// checkOlderRecords: the older version starts on the newer database without a down
// migration, and has every record. Its workers change only what those of the
// newer version change after an upgrade. Nobody used a session yet, so the
// sessions must be the same too.
func checkOlderRecords(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	state.backAt = time.Now()
	if err := s.bloom.Start(ctx, *older); err != nil {
		t.Fatal(err)
	}
	s.wait(ctx, t, minutePass, "the older version sends the requests that were not sent", func(ctx context.Context) error {
		movies, shows := s.radarr.Sent()[movieUnsent].Added, s.sonarr.Sent()[showUnsent].Added
		if movies == 0 || shows == 0 {
			return fmt.Errorf("sent the movie %d times and the season %d times", movies, shows)
		}
		return nil
	})
	time.Sleep(3 * time.Second) // The workers record what they sent.
	s.compare(ctx, t, "after-back", state.before, func(after records.Snapshot) []records.Expected {
		return s.workerChanges(state.before, after, movieUnsent, showUnsent)
	})
}

// beforeLeaseEnd has each title that Bloom may have sent while a lease runs.
var beforeLeaseEnd = map[int]standin.Sent{
	movieUnsent: {Added: 1}, showUnsent: {Added: 1},
	movieInterrupted: {Added: 1}, showInterrupted: {Added: 1}, movieInterruptedBefore: {Added: 1},
	movieFinished: {Added: 1}, showFinished: {Added: 1}, movieWaits: {}, showWaits: {},
}

// checkBeforeLeaseEnd: the request that was approved and not sent is sent once. An
// interrupted one waits for the end of its lease. The others stay as they are.
func checkBeforeLeaseEnd(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	s.waitStatus(ctx, t, state.requests[movieUnsent], "processing")
	s.waitStatus(ctx, t, state.requests[showUnsent], "processing")
	s.sent(t, beforeLeaseEnd)
	s.areStatus(ctx, t, state, map[int]string{
		movieWaits: "pending", showWaits: "pending", movieFinished: "available", showFinished: "available",
		movieInterrupted: "approved", showInterrupted: "approved",
	})
}

func (s *site) areStatus(ctx context.Context, t *testing.T, state *rollback, want map[int]string) {
	t.Helper()
	for number, status := range want {
		if err := s.isStatus(ctx, state.requests[number], status); err != nil {
			t.Errorf("the title %d: %v", number, err)
		}
	}
}

// checkAfterLeaseEnd: each interrupted request ends up at its manager once. Bloom
// finds the title there, changes it and searches once more, and adds nothing.
func checkAfterLeaseEnd(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	if *realLease {
		s.waitLease(ctx, t, state)
	} else {
		s.moveLease(ctx, t)
	}
	for _, number := range []int{movieInterrupted, showInterrupted} {
		s.waitStatus(ctx, t, state.requests[number], "processing")
	}
	s.waitLaterPass(ctx, t)
	resumed := standin.Sent{Added: 1, Updated: 1, Searched: 1}
	s.sent(t, map[int]standin.Sent{
		1006: {Added: 1}, 1007: {Added: 1}, 2006: {Added: 1}, 2007: {Added: 1}, // The titles that show the later pass.
		movieInterrupted: resumed, showInterrupted: resumed, movieInterruptedBefore: resumed,
		movieUnsent: {Added: 1}, showUnsent: {Added: 1}, movieFinished: {Added: 1}, showFinished: {Added: 1}, movieWaits: {}, showWaits: {},
	})
	s.areStatus(ctx, t, state, map[int]string{
		movieWaits: "pending", showWaits: "pending", movieFinished: "available", showFinished: "available",
	})
}

// moveLease ends the leases in the database while Bloom is stopped. It proves what
// happens after the end, and not that Bloom waits the ten minutes.
func (s *site) moveLease(ctx context.Context, t *testing.T) {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	moved, err := records.Exec(ctx, s.database.Driver, s.database.DSN,
		`UPDATE requests SET dispatch_lease_expires_at = '2020-01-01T00:00:00.000000Z' WHERE status = 'approved' AND dispatch_lease_token <> ''`)
	if err != nil || moved != 3 {
		t.Fatalf("moved %d leases (%v), want 3", moved, err)
	}
	if err := s.bloom.Start(ctx, *older); err != nil {
		t.Fatal(err)
	}
}

// waitLease waits for the clock. The calls of the manager have their times, so a
// title that was sent again before the end of its own lease shows.
func (s *site) waitLease(ctx context.Context, t *testing.T, state *rollback) {
	t.Helper()
	for _, number := range []int{movieInterrupted, showInterrupted, movieInterruptedBefore} {
		end, manager := leaseEnd(t, state.requestRow(t, number)), s.radarr
		if isShow(number) {
			manager = s.sonarr
		}
		s.wait(ctx, t, time.Until(end)+2*time.Minute, "the interrupted title is sent again", func(ctx context.Context) error {
			if len(manager.UpdatedAt(number)) == 0 {
				return fmt.Errorf("the title %d was not sent again", number)
			}
			return nil
		})
		at := manager.UpdatedAt(number)[0]
		if at.Before(end) {
			t.Errorf("the title %d was sent again at %s, before the end of its lease at %s", number, at, end)
		}
		fmt.Printf("NOTE\t%s\tthe lease of the title %d ended at %s, and it was sent again at %s\n",
			t.Name(), number, end.Local().Format(time.TimeOnly), at.Local().Format(time.TimeOnly))
	}
}
