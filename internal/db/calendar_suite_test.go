package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/calendar"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

// calendarSuite is an installation in which nobody wants a title yet.
type calendarSuite struct {
	pool      *sql.DB
	store     *db.CalendarStore
	accounts  core.AccountStore
	requests  core.RequestWriter
	follows   core.TitleSubscriptionStore
	profileID string
	serverID  string
	clock     *testutil.FakeClock
}

func runCalendarEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	for name, test := range map[string]func(*testing.T, *calendarSuite){
		"OP-4 each person sees the titles that they may see":     testCalendarVisibility,
		"OP-4 a follow without a kind counts for both":           testCalendarFollowWithoutKind,
		"OP-3 titles are read in order, and the rest is counted": testCalendarOrder,
		"OP-3 of 1,001 titles 1,000 are read":                    testCalendarLimit,
		"OP-3 a moved date, a broken title, and no provider":     testCalendarFailures,
		"two processes read each title once":                     testCalendarProcesses,
		"a stopped pass goes on where it was":                    testCalendarStop,
		"the lease protects every write":                         testCalendarLease,
		"a series that has ended waits for 30 days":              testCalendarEnded,
		"titles that nobody wants go without a provider":         testCalendarCleanup,
	} {
		t.Run("calendar: "+name, func(t *testing.T) { test(t, newCalendarSuite(t, pool, driver, accounts)) })
	}
}

func newCalendarSuite(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) *calendarSuite {
	t.Helper()
	// Other suites share the database. Nothing of theirs is wanted here.
	for _, statement := range []string{
		"DELETE FROM library_items", "DELETE FROM title_availability_subscriptions", "DELETE FROM media_server_exclusions",
		"UPDATE requests SET status = 'declined'", "DELETE FROM calendar_titles", "DELETE FROM calendar_reader",
	} {
		if _, err := pool.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	s := &calendarSuite{pool: pool, accounts: accounts, serverID: mustID(t), clock: testutil.NewFakeClock(now)}
	createCatalogServer(t, pool, driver, s.serverID, "Calendar "+s.serverID, now)
	_, profiles, profileErr := db.NewRequestProfileStores(pool, driver)
	_, requests, _, _, _, requestErr := db.NewRequestStores(pool, driver)
	_, follows, followErr := db.NewNotificationRoutingStore(pool, driver)
	store, storeErr := db.NewCalendarStore(pool, driver)
	if err := errors.Join(profileErr, requestErr, followErr, storeErr); err != nil {
		t.Fatal(err)
	}
	s.requests, s.follows, s.store = requests, follows, store
	profile := core.RequestProfile{
		ID: mustID(t), Name: "Calendar " + mustID(t), Kinds: []core.MediaKind{core.MediaKindMovie, core.MediaKindSeries},
		DownloadManagerKind: "placeholder", DownloadManagerInstance: "future", QualityProfile: "Any", RootFolder: "/media",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := profiles.CreateRequestProfile(t.Context(), profile); err != nil {
		t.Fatal(err)
	}
	s.profileID = profile.ID
	return s
}

func (s *calendarSuite) account(t *testing.T, name string) string {
	t.Helper()
	return requestTestAccount(t, s.accounts, s.clock.Now(), "calendar-"+name).ID
}

func (s *calendarSuite) request(t *testing.T, accountID string, kind core.MediaKind, number int, age time.Duration) string {
	t.Helper()
	at := s.clock.Now().Add(-age)
	request := requestFixture(t, accountID, s.profileID, strconv.Itoa(number), at)
	if kind == core.MediaKindSeries {
		request = seriesRequestFixture(t, accountID, s.profileID, strconv.Itoa(number), []int{1}, at)
	}
	if err := s.requests.CreateRequest(t.Context(), request, at, core.RequestAdmission{QuotaExempt: true}); err != nil {
		t.Fatal(err)
	}
	return request.ID
}

func (s *calendarSuite) follow(t *testing.T, accountID string, kind core.MediaKind, number int, age time.Duration) {
	t.Helper()
	if err := s.follows.SubscribeTitle(t.Context(), core.TitleSubscription{
		AccountID: accountID, Provider: core.MetadataProviderTMDB, ProviderID: strconv.Itoa(number), Kind: kind,
		CreatedAt: s.clock.Now().Add(-age),
	}); err != nil {
		t.Fatal(err)
	}
}

func (s *calendarSuite) librarySeries(t *testing.T, library string, number int, age time.Duration) {
	t.Helper()
	added := s.clock.Now().Add(-age).Format("2006-01-02T15:04:05.000000Z")
	_, err := s.pool.ExecContext(t.Context(), `INSERT INTO library_items
(media_server_id, item_id, library_id, item_type, name, tmdb_id, date_created, first_seen_at, last_seen_at, updated_at)
VALUES ($1, $2, $3, 'Series', $4, $5, $6, $7, $8, $9)`,
		s.serverID, fmt.Sprint("item-", number), library, fmt.Sprint("Item ", number), number, added, added, added, added)
	if err != nil {
		t.Fatal(err)
	}
}

// titles is a provider with one date for each title, and with more for some.
type titles struct {
	mu     sync.Mutex
	asked  []string
	dates  map[string][]core.MetadataDate
	errors map[string]error
	ended  map[string]bool
	away   error
	noKey  bool
	before func(key string)
}

func (p *titles) HasKey(context.Context, core.MetadataProviderKind) (bool, error) {
	return !p.noKey, nil
}
func (p *titles) Probe(context.Context) error { return p.away }

func (p *titles) read(kind core.MediaKind, number string, standard core.MetadataDate) (core.MetadataDates, error) {
	key := string(kind) + " " + number
	if p.before != nil {
		p.before(key)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, key)
	if err := errors.Join(p.away, p.errors[key]); err != nil {
		return core.MetadataDates{}, err
	}
	dates := p.dates[key]
	if dates == nil {
		dates = []core.MetadataDate{standard}
	}
	return core.MetadataDates{
		Ended: p.ended[key], Dates: dates,
		Kind: kind, Provider: core.MetadataProviderTMDB, ProviderID: number, Title: "Title " + number, Year: 2027, PosterPath: "/p.jpg",
	}, nil
}

func (p *titles) MovieDates(_ context.Context, number string) (core.MetadataDates, error) {
	return p.read(core.MediaKindMovie, number, core.MetadataDate{Day: "2027-03-10", Type: core.MetadataReleaseDigital})
}

func (p *titles) SeriesDates(_ context.Context, number string) (core.MetadataSeriesDates, error) {
	dates, err := p.read(core.MediaKindSeries, number, core.MetadataDate{
		Day: "2027-03-11", Type: core.CalendarReleaseEpisode, Season: 2, Episode: 3, EpisodeName: "Third",
	})
	return core.MetadataSeriesDates{MetadataDates: dates}, err
}

// take returns what was asked since the last time.
func (p *titles) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	asked := p.asked
	p.asked = nil
	return asked
}

func (s *calendarSuite) worker(t *testing.T, source *titles) *calendar.Worker {
	t.Helper()
	worker, err := calendar.NewWorker(calendar.WorkerDependencies{
		Queue: s.store, Leases: s.store, Writer: s.store, Source: source, Clock: s.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func (s *calendarSuite) pass(t *testing.T, source *titles) []string {
	t.Helper()
	if err := s.worker(t, source).RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	return source.take()
}

// seen lists the entries of a viewer as "day type title", with the episode.
func (s *calendarSuite) seen(t *testing.T, accountID string, all bool) []string {
	t.Helper()
	entries, err := s.store.CalendarEntries(t.Context(), core.CalendarViewer{AccountID: accountID, AllRequests: all},
		core.CalendarRange{From: "2027-03-01", To: "2027-04-30"}, core.MaxCalendarEntries)
	if err != nil {
		t.Fatal(err)
	}
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		line := fmt.Sprintf("%s %s %s %s", entry.Day, entry.Type, entry.Title.Kind, entry.Title.ProviderID)
		if entry.Type == core.CalendarReleaseEpisode {
			line += fmt.Sprintf(" S%dE%d %s", entry.Season, entry.Episode, entry.EpisodeName)
		}
		lines = append(lines, line)
	}
	return lines
}

func (s *calendarSuite) summary(t *testing.T) core.CalendarSummary {
	t.Helper()
	summary, err := s.store.CalendarSummary(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return summary
}

func wantLines(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %s\nwant %s", what, strings.Join(got, " | "), strings.Join(want, " | "))
	}
}

func testCalendarVisibility(t *testing.T, s *calendarSuite) {
	t.Helper()
	a, b := s.account(t, "a"), s.account(t, "b")
	s.librarySeries(t, "shows", 1, 0)
	s.librarySeries(t, "hidden", 2, 0)
	s.follow(t, a, core.MediaKindMovie, 3, 0)
	wanted := s.request(t, b, core.MediaKindMovie, 4, 0)
	declined := s.request(t, b, core.MediaKindMovie, 5, 0)
	s.pass(t, &titles{})
	// The second and the fifth are read first and hidden later, so their dates are there.
	if _, err := s.pool.ExecContext(t.Context(),
		"INSERT INTO media_server_exclusions (media_server_id, kind, external_id) VALUES ($1, 'library', 'hidden')", s.serverID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.requests.TransitionRequest(t.Context(), declined, core.RequestPending, core.RequestDeclined, a, "", s.clock.Now()); err != nil {
		t.Fatal(err)
	}
	const inLibrary, followed, requested = "2027-03-11 episode series 1 S2E3 Third", "2027-03-10 digital movie 3", "2027-03-10 digital movie 4"
	wantLines(t, "A", s.seen(t, a, false), followed, inLibrary)
	wantLines(t, "B", s.seen(t, b, false), requested, inLibrary)
	wantLines(t, "an approver", s.seen(t, s.account(t, "approver"), true), requested, inLibrary)
	wantLines(t, "somebody else", s.seen(t, s.account(t, "else"), false), inLibrary)

	// A removed request hides the title at once, and the next pass forgets it.
	if _, err := s.pool.ExecContext(t.Context(), "DELETE FROM requests WHERE id = $1", wanted); err != nil {
		t.Fatal(err)
	}
	wantLines(t, "B without the request", s.seen(t, b, false), inLibrary)
	wantLines(t, "the next pass reads", s.pass(t, &titles{}))
	states, err := s.store.CalendarTitleStates(t.Context())
	if err != nil || len(states) != 2 {
		t.Errorf("%d titles are left (%v), want the library one and the followed one", len(states), err)
	}
}

// A follow from before migration 00043 has no kind, and so has one of an older version.
func testCalendarFollowWithoutKind(t *testing.T, s *calendarSuite) {
	t.Helper()
	a, b := s.account(t, "no-kind"), s.account(t, "one-kind")
	s.follow(t, a, "", 90, 0)
	s.follow(t, b, core.MediaKindMovie, 90, 0)
	s.pass(t, &titles{})
	const movie, series = "2027-03-10 digital movie 90", "2027-03-11 episode series 90 S2E3 Third"
	wantLines(t, "without a kind", s.seen(t, a, false), movie, series)
	wantLines(t, "with a kind", s.seen(t, b, false), movie)
	if err := s.follows.UnsubscribeTitle(t.Context(), a, core.MetadataProviderTMDB, "90", core.MediaKindMovie); err != nil {
		t.Fatal(err)
	}
	wantLines(t, "without the movie", s.seen(t, a, false), series)
	if err := s.follows.UnsubscribeTitle(t.Context(), a, core.MetadataProviderTMDB, "90", ""); err != nil {
		t.Fatal(err)
	}
	wantLines(t, "after the unfollow", s.seen(t, a, false))
	s.pass(t, &titles{})
	if states, err := s.store.CalendarTitleStates(t.Context()); err != nil || len(states) != 1 || states[0].Key.Kind != core.MediaKindMovie {
		t.Errorf("left are %v (%v), want the movie that the other account follows", states, err)
	}
}

// Without a credential, and while the provider is away, unused records still go. What
// people want stays with its dates.
func testCalendarCleanup(t *testing.T, s *calendarSuite) {
	t.Helper()
	a := s.account(t, "cleanup")
	for number := 95; number < 98; number++ {
		s.follow(t, a, core.MediaKindMovie, number, 0)
	}
	source := &titles{}
	s.pass(t, source)
	unfollow := func(number string) {
		if err := s.follows.UnsubscribeTitle(t.Context(), a, core.MetadataProviderTMDB, number, core.MediaKindMovie); err != nil {
			t.Fatal(err)
		}
	}
	left := func() int {
		states, err := s.store.CalendarTitleStates(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return len(states)
	}
	unfollow("95")
	source.noKey = true
	wantLines(t, "without a credential", s.pass(t, source))
	if got := left(); got != 2 {
		t.Errorf("%d titles are left without a credential, want 2", got)
	}
	source.noKey, source.away = false, core.ErrMetadataUnreachable
	s.clock.Advance(24 * time.Hour)
	s.pass(t, source)
	unfollow("96")
	wantLines(t, "during the pause", s.pass(t, source))
	if got := left(); got != 1 || s.summary(t).Failure != core.CalendarUnavailable {
		t.Errorf("%d titles are left during the pause, with %+v, want 1 and the failure", got, s.summary(t))
	}
	wantLines(t, "what stays", s.seen(t, a, false), "2027-03-10 digital movie 97")
}

func testCalendarOrder(t *testing.T, s *calendarSuite) {
	t.Helper()
	a := s.account(t, "order")
	s.librarySeries(t, "shows", 10, time.Hour)
	s.librarySeries(t, "shows", 11, 0)
	s.librarySeries(t, "shows", 12, 2*time.Hour)
	s.follow(t, a, core.MediaKindSeries, 13, 2*time.Hour)
	s.follow(t, a, core.MediaKindMovie, 14, time.Hour)
	s.request(t, a, core.MediaKindMovie, 15, 9*time.Hour)
	s.request(t, a, core.MediaKindSeries, 12, 8*time.Hour) // Also in the library, so it counts once.
	s.follow(t, a, core.MediaKindMovie, 15, 0)             // Also requested.
	wantLines(t, "order", s.pass(t, &titles{}), "series 12", "movie 15", "movie 14", "series 13", "series 11", "series 10")
	wanted, total, err := s.store.WantedCalendarTitles(t.Context(), s.clock.Now(), 4)
	if err != nil || total != 6 || len(wanted) != 4 || wanted[3].ProviderID != "13" {
		t.Errorf("with a limit of 4: %v of %d (%v)", wanted, total, err)
	}
	if got := s.summary(t); got.LeftOut != 0 || got.Skipped != 0 || got.ReadAt == nil || !got.ReadAt.Equal(s.clock.Now()) {
		t.Errorf("summary = %+v", got)
	}
}

func testCalendarLimit(t *testing.T, s *calendarSuite) {
	t.Helper()
	for number := range 1001 {
		s.librarySeries(t, "shows", number+1, time.Duration(number)*time.Minute)
	}
	source := &titles{}
	asked := s.pass(t, source)
	if len(asked) != 1000 || asked[0] != "series 1" || asked[999] != "series 1000" {
		t.Fatalf("read %d titles from %s to %s", len(asked), asked[0], asked[len(asked)-1])
	}
	if got := s.summary(t); got.LeftOut != 1 {
		t.Errorf("left out %d, want 1", got.LeftOut)
	}
	wantLines(t, "a minute later", s.pass(t, source))
	// A newer title takes the last place. The one that had it goes, with its dates.
	a := s.account(t, "limit")
	s.request(t, a, core.MediaKindMovie, 5000, 0)
	wantLines(t, "a new request", s.pass(t, source), "movie 5000")
	if got, entries := s.summary(t), s.seen(t, a, false); got.LeftOut != 2 || len(entries) != 1000 {
		t.Errorf("left out %d and %d dates, want 2 and 1000", got.LeftOut, len(entries))
	}
}

func testCalendarFailures(t *testing.T, s *calendarSuite) {
	t.Helper()
	a := s.account(t, "failures")
	for number := 20; number < 23; number++ {
		s.request(t, a, core.MediaKindMovie, number, time.Duration(number)*time.Hour)
	}
	source := &titles{dates: map[string][]core.MetadataDate{"movie 20": {
		{Day: "2027-03-05", Type: core.MetadataReleaseTheatrical},
		{Day: "2027-04-05", Type: core.MetadataReleaseDigital},
		{Day: "2027-04-20", Type: core.MetadataReleasePhysical},
	}}}
	s.pass(t, source)
	first := s.clock.Now()
	before := []string{
		"2027-03-05 theatrical movie 20", "2027-03-10 digital movie 21", "2027-03-10 digital movie 22",
		"2027-04-05 digital movie 20", "2027-04-20 physical movie 20",
	}
	wantLines(t, "first day", s.seen(t, a, false), before...)

	source.dates["movie 20"][1].Day = "2027-04-07"
	source.errors = map[string]error{"movie 21": core.ErrNotFound, "movie 22": core.ErrMetadataMalformed}
	s.clock.Advance(22 * time.Hour)
	wantLines(t, "within a day", s.pass(t, source))
	s.clock.Advance(2 * time.Hour)
	wantLines(t, "a day later", s.pass(t, source), "movie 20", "movie 21", "movie 22")
	moved := slices.Clone(before)
	moved[3] = "2027-04-07 digital movie 20"
	wantLines(t, "a day later", s.seen(t, a, false), moved...)
	if got := s.summary(t); got.Skipped != 2 || got.Failure != "" || !got.ReadAt.Equal(first.Add(24*time.Hour)) {
		t.Errorf("with two broken titles: %+v", got)
	}
	s.providerAway(t, a, source, moved)
}

// providerAway: nothing is lost, nothing counts as broken, and the age grows.
func (s *calendarSuite) providerAway(t *testing.T, accountID string, source *titles, want []string) {
	t.Helper()
	read := s.clock.Now()
	source.away = core.ErrMetadataUnreachable
	s.clock.Advance(24 * time.Hour)
	wantLines(t, "a provider that is away", s.pass(t, source), "movie 20")
	wantLines(t, "a provider that is away", s.seen(t, accountID, false), want...)
	if got := s.summary(t); got.Failure != core.CalendarUnavailable || got.Skipped != 2 || !got.ReadAt.Equal(read) {
		t.Errorf("without a provider: %+v", got)
	}
	wantLines(t, "a minute later", s.pass(t, source))
	source.away, source.errors = nil, nil
	s.clock.Advance(15 * time.Minute)
	wantLines(t, "after the pause", s.pass(t, source), "movie 20", "movie 21", "movie 22")
	if got := s.summary(t); got.Failure != "" || got.Skipped != 0 || !got.ReadAt.Equal(s.clock.Now()) {
		t.Errorf("with a provider again: %+v", got)
	}
}

func testCalendarProcesses(t *testing.T, s *calendarSuite) {
	t.Helper()
	for number := 30; number < 60; number++ {
		s.librarySeries(t, "shows", number, 0)
	}
	source := &titles{before: func(string) { time.Sleep(time.Millisecond) }}
	var running sync.WaitGroup
	for range 4 {
		worker := s.worker(t, source)
		running.Go(func() {
			for range 3 {
				if err := worker.RunOnce(t.Context()); err != nil {
					t.Error(err)
				}
			}
		})
	}
	running.Wait()
	asked := source.take()
	slices.Sort(asked)
	if distinct := len(slices.Compact(slices.Clone(asked))); len(asked) != 30 || distinct != 30 {
		t.Errorf("asked %d times for %d titles, want 30 and 30", len(asked), distinct)
	}
}

func testCalendarStop(t *testing.T, s *calendarSuite) {
	t.Helper()
	for number := 60; number < 64; number++ {
		s.librarySeries(t, "shows", number, time.Duration(number)*time.Hour)
	}
	ctx, stop := context.WithCancel(t.Context())
	source := &titles{before: func(key string) {
		if key == "series 62" {
			stop()
		}
	}}
	if err := s.worker(t, source).RunOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("the stopped pass = %v", err)
	}
	wantLines(t, "before the stop", source.take(), "series 60", "series 61", "series 62")
	wantLines(t, "after the start", s.pass(t, &titles{}), "series 62", "series 63")
}

func testCalendarLease(t *testing.T, s *calendarSuite) {
	t.Helper()
	now := s.clock.Now()
	lease := func(end time.Duration) core.CalendarLease {
		return core.CalendarLease{Token: mustID(t), ExpiresAt: now.Add(end)}
	}
	claim := func(value core.CalendarLease, at time.Time, want bool) {
		t.Helper()
		if got, err := s.store.ClaimCalendar(t.Context(), value, at); err != nil || got != want {
			t.Errorf("claim at %s = %t, %v, want %t", at.Sub(now), got, err, want)
		}
	}
	first, second := lease(time.Minute), lease(3*time.Minute)
	claim(first, now, true)
	claim(second, now.Add(30*time.Second), false)
	claim(second, now.Add(time.Minute), true)
	title, err := (&titles{}).MovieDates(t.Context(), "70")
	if err != nil {
		t.Fatal(err)
	}
	keys := []core.MetadataTitleKey{core.MetadataKey(title.MetadataTitle)}
	for name, failure := range map[string]error{
		"save": s.store.SaveCalendarTitle(t.Context(), first, title, now), "fail": s.store.FailCalendarTitles(t.Context(), first, keys, now),
		"drop": s.store.DropCalendarTitles(t.Context(), first, keys), "release": s.store.ReleaseCalendar(t.Context(), first.Token, core.CalendarReaderState{}),
	} {
		if !errors.Is(failure, core.ErrCalendarLeaseLost) {
			t.Errorf("%s with a lost lease = %v", name, failure)
		}
	}
	if states, err := s.store.CalendarTitleStates(t.Context()); err != nil || len(states) != 0 {
		t.Errorf("a lost lease wrote %v (%v)", states, err)
	}
	if err := s.store.SaveCalendarTitle(t.Context(), second, title, now); err != nil {
		t.Errorf("save with the lease: %v", err)
	}
	// A clock that was a year ahead must not stop the calendar for a year.
	wrong := lease(365 * 24 * time.Hour)
	claim(wrong, now.Add(364*24*time.Hour), true)
	claim(lease(time.Minute), now, true)
}

func testCalendarEnded(t *testing.T, s *calendarSuite) {
	t.Helper()
	s.librarySeries(t, "shows", 80, 0)
	s.librarySeries(t, "shows", 81, time.Hour)
	source := &titles{ended: map[string]bool{"series 80": true}}
	wantLines(t, "first day", s.pass(t, source), "series 80", "series 81")
	s.clock.Advance(24 * time.Hour)
	wantLines(t, "second day", s.pass(t, source), "series 81")
	viewer := s.account(t, "ended")
	wantLines(t, "the last episode stays", s.seen(t, viewer, false),
		"2027-03-11 episode series 80 S2E3 Third", "2027-03-11 episode series 81 S2E3 Third")
	s.request(t, viewer, core.MediaKindSeries, 80, 0)
	s.clock.Advance(24 * time.Hour)
	wantLines(t, "once requested", s.pass(t, source), "series 80", "series 81")
	if _, err := s.pool.ExecContext(t.Context(), "UPDATE requests SET status = 'declined'"); err != nil {
		t.Fatal(err)
	}
	s.clock.Advance(30 * 24 * time.Hour)
	wantLines(t, "after 30 days", s.pass(t, source), "series 80", "series 81")
}
