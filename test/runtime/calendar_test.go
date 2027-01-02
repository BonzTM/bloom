//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// The titles of the calendar, by their TMDB number.
const (
	libraryShow, followedFilm, requestedFilm, brokenFilm, declinedFilm = 8001, 7001, 7002, 7003, 7004
	// The numbers of TMDB for the kinds of a release.
	inCinemas, digital, onDisc = 3, 4, 5
)

// calendarChecks run one after the other on the same installation (spec 0006).
var calendarChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *calendarSite)
}{
	{"dates", checkCalendarDates},
	{"access", checkCalendarAccess},
	{"page", checkCalendarPage},
	{"moved-date", checkMovedDate},
	{"two-processes", checkTwoProcesses},
	{"tmdb-away", checkCalendarWithoutTMDB},
	{"removed-request", checkRemovedRequest},
}

// calendarSite has A, who follows a movie, and B, who requested one. B is the
// member of the site, and the owner approves.
type calendarSite struct {
	*site

	a, stranger *harness.Client
	requestID   string
}

type calendarPage struct {
	Items []struct {
		Day         string
		ReleaseType string `json:"release_type"`
		ProviderID  string `json:"provider_id"`
		Title       string
		Episode     *struct {
			Season int `json:"season_number"`
			Number int `json:"episode_number"`
		}
	}
	ReadAt  *time.Time `json:"read_at"`
	Failure *string
	LeftOut int `json:"left_out"`
	Skipped int
}

// TestCalendar is the proof for OP-3 and OP-4 of spec 0006.
func TestCalendar(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	checks := calendarChecks
	if *manyTitles {
		checks = checks[:0:0]
		checks = append(checks, struct {
			name string
			run  func(context.Context, *testing.T, *calendarSite)
		}{"many-titles", checkManyTitles})
	}
	ctx := expect(t, len(checks)*len(strings.Split(*engines, ",")), 15*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newCalendarSite(ctx, t, engine)
			for _, check := range checks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

func newCalendarSite(ctx context.Context, t *testing.T, engine string) *calendarSite {
	t.Helper()
	s := &calendarSite{site: newSite(ctx, t, engine, engine+"-calendar", *binary)}
	s.a = s.person(ctx, t, "calendar-a", "requests.create", "requests.read.own", "notifications.manage.own")
	s.stranger = s.person(ctx, t, "calendar-stranger", "stats.read.own")
	return s
}

// person adds an account with these permissions and signs it in.
func (s *site) person(ctx context.Context, t *testing.T, name string, permissions ...string) *harness.Client {
	t.Helper()
	var role struct{ ID string }
	s.do(ctx, t, http.StatusCreated, name+"-role", http.MethodPost, "/roles",
		object{"name": name, "description": "", "permissions": permissions}, &role)
	s.do(ctx, t, http.StatusCreated, name, http.MethodPost, "/accounts",
		object{"username": name, "password": memberPassword, "role_ids": []string{role.ID}}, nil)
	client, err := s.bloom.SignIn(ctx, name, memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// startedAt is when this run began. Its day stays today for every check, because a run
// can pass midnight.
var startedAt = time.Now().UTC()

// inDays is the day that many days from the day of startedAt.
func inDays(days int) string { return startedAt.AddDate(0, 0, days).Format(time.DateOnly) }

func calendarPath() string { return "/calendar?from=" + inDays(-10) + "&to=" + inDays(50) }

// calendar reads the page of a person: the lines "day kind number", and the rest.
func (s *calendarSite) calendar(ctx context.Context, name string, person *harness.Client) ([]string, calendarPage, error) {
	var page calendarPage
	err := person.Expect(ctx, http.StatusOK, "calendar-"+name, http.MethodGet, calendarPath(), nil, &page)
	lines := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		line := item.Day + " " + item.ReleaseType + " " + item.ProviderID
		if item.Episode != nil {
			line += fmt.Sprintf(" S%dE%d", item.Episode.Season, item.Episode.Number)
		}
		lines = append(lines, line)
	}
	return lines, page, err
}

// shows compares a page with the expected lines, in any order.
func (s *calendarSite) shows(ctx context.Context, name string, person *harness.Client, want []string) error {
	got, _, err := s.calendar(ctx, name, person)
	want = slices.Clone(want)
	slices.Sort(got)
	slices.Sort(want)
	if err == nil && !slices.Equal(got, want) {
		err = fmt.Errorf("%s sees %q, want %q", name, got, want)
	}
	return err
}

func (s *calendarSite) follow(ctx context.Context, t *testing.T, person *harness.Client, number int) {
	t.Helper()
	path := "/titles/tmdb/" + strconv.Itoa(number) + "/subscription?kind=movie"
	if err := person.Expect(ctx, http.StatusNoContent, "calendar-follow", http.MethodPost, path, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func libraryLines() []string {
	lines := make([]string, 0, 4)
	lines = append(lines, inDays(20)+" episode "+strconv.Itoa(libraryShow)+" S0E1")
	for week := range 3 {
		lines = append(lines, fmt.Sprintf("%s episode %d S2E%d", inDays(3+7*week), libraryShow, week+1))
	}
	return lines
}

func requestedLines(digitalDay int) []string {
	number := " " + strconv.Itoa(requestedFilm)
	return []string{inDays(5) + " theatrical" + number, inDays(digitalDay) + " digital" + number, inDays(45) + " physical" + number}
}

func followedLines() []string { return []string{fmt.Sprint(inDays(12), " digital ", followedFilm)} }

// checkCalendarDates: a movie has three kinds of dates, a series three coming
// episodes and a special, and one title cannot be read (OP-3).
func checkCalendarDates(ctx context.Context, t *testing.T, s *calendarSite) {
	t.Helper()
	s.tmdb.Broadcast(libraryShow, 2, inDays(3), inDays(10), inDays(17))
	s.tmdb.Broadcast(libraryShow, 0, inDays(20))
	s.tmdb.Release(requestedFilm, map[int]string{inCinemas: inDays(5), digital: inDays(30), onDisc: inDays(45)})
	s.tmdb.Release(followedFilm, map[int]string{digital: inDays(12)})
	s.tmdb.Release(declinedFilm, map[int]string{digital: inDays(12)})
	s.tmdb.Break(brokenFilm)
	library := s.jellyfin.AddLibrary("Calendar shows", "tvshows")
	s.jellyfin.AddItem(library, "Series", "Title 8001", object{"ProviderIds": object{"Tmdb": strconv.Itoa(libraryShow)}})
	s.syncLibraries(ctx, t, map[string][]string{library: {"Title 8001"}})
	s.follow(ctx, t, s.a, followedFilm)
	s.follow(ctx, t, s.a, brokenFilm)
	s.requestID = s.ask(ctx, t, "movie", requestedFilm)
	s.do(ctx, t, http.StatusOK, "calendar-decline", http.MethodPost, "/requests/"+s.ask(ctx, t, "movie", declinedFilm)+"/decline", object{"reason": ""}, nil)
	s.pass(ctx, t, nil)
	s.wait(ctx, t, minutePass, "the calendar has every date", func(ctx context.Context) error {
		_, page, err := s.calendar(ctx, "owner", s.api)
		if err == nil && page.Skipped != 1 {
			err = fmt.Errorf("skipped %d titles, want the broken one", page.Skipped)
		}
		return errors.Join(err, s.shows(ctx, "owner", s.api, slices.Concat(libraryLines(), requestedLines(30))))
	})
	s.askedOnce(t, time.Time{}, requestedFilm, followedFilm)
	_, page, err := s.calendar(ctx, "owner", s.api)
	if err != nil || page.ReadAt == nil || time.Since(*page.ReadAt) > 5*time.Minute || page.Failure != nil || page.LeftOut != 0 {
		t.Errorf("the page says %+v (%v), want a new one without a failure", page, err)
	}
}

// datesCalls are the calls of the calendar. A title page asks for more at once.
func (s *calendarSite) datesCalls(since time.Time) []time.Time {
	var at []time.Time
	for _, call := range s.tmdb.Calls(http.MethodGet, "/3/") {
		if call.At.After(since) && call.Path != "/3/authentication" &&
			(call.Query == "append_to_response=release_dates" || strings.Contains(call.Path, "/season/")) {
			at = append(at, call.At)
		}
	}
	return at
}

func (s *calendarSite) askedOnce(t *testing.T, since time.Time, numbers ...int) {
	t.Helper()
	for _, number := range numbers {
		times := 0
		for _, call := range s.tmdb.Calls(http.MethodGet, "/3/movie/"+strconv.Itoa(number)) {
			if call.At.After(since) && call.Query == "append_to_response=release_dates" {
				times++
			}
		}
		if times != 1 {
			t.Errorf("asked TMDB %d times for the dates of %d, want once", times, number)
		}
	}
}

// checkCalendarAccess: OP-4, and what a person without a session or with a wrong
// range gets.
func checkCalendarAccess(ctx context.Context, t *testing.T, s *calendarSite) {
	t.Helper()
	err := errors.Join(
		s.shows(ctx, "a", s.a, slices.Concat(libraryLines(), followedLines())),
		s.shows(ctx, "b", s.member, slices.Concat(libraryLines(), requestedLines(30))),
		s.shows(ctx, "approver", s.api, slices.Concat(libraryLines(), requestedLines(30))),
		s.stranger.Expect(ctx, http.StatusForbidden, "calendar-stranger", http.MethodGet, calendarPath(), nil, nil),
		s.bloom.Visitor().Expect(ctx, http.StatusUnauthorized, "calendar-visitor", http.MethodGet, calendarPath(), nil, nil),
		s.a.Expect(ctx, http.StatusUnprocessableEntity, "calendar-range", http.MethodGet, "/calendar?from=2027-01-01&to=2028-01-01", nil, nil),
	)
	if err != nil {
		t.Error(err)
	}
}

var (
	dayPattern     = regexp.MustCompile(`(?s)<li class="calendar-day(?: calendar-today)?"[^>]*>(.*?)</li></ul>`)
	releasePattern = regexp.MustCompile(`(?s)<a class="calendar-release[^"]*"[^>]*href="/requests/(?:movies|series)/(\d+)"[^>]*>.*?calendar-release-what">([^<]*)<`)
	datePattern    = regexp.MustCompile(`datetime="(\d{4}-\d\d-\d\d)"`)
)

// onPage reads the calendar of a person in a browser, for each month that has one of
// these days. It returns the lines that calendar gives for the API.
func (s *calendarSite) onPage(ctx context.Context, t *testing.T, person *harness.Client) (lines, text []string) {
	t.Helper()
	months := slices.Compact([]string{inDays(0)[:7], inDays(20)[:7], inDays(30)[:7], inDays(45)[:7]})
	kinds := map[string]string{"Theatrical": "theatrical", "Digital": "digital", "Physical": "physical"}
	for _, month := range months {
		document, failed, err := s.browse(ctx, t, person.Cookie(), "/calendar?month="+month, "--dump-dom")
		if err != nil || len(failed) > 0 {
			t.Errorf("the calendar of %s: %v, failed requests %q", month, err, failed)
		}
		text = append(text, visibleText(document)...)
		for _, day := range dayPattern.FindAllStringSubmatch(document, -1) {
			for _, release := range releasePattern.FindAllStringSubmatch(day[1], -1) {
				what := strings.Fields(release[2])
				line := datePattern.FindStringSubmatch(day[1])[1]
				switch kind, isMovie := kinds[release[2]]; {
				case isMovie:
					line += " " + kind + " " + release[1]
				case what[0] == "Special":
					line += " episode " + release[1] + " S0E" + what[1]
				default:
					line += " episode " + release[1] + " " + what[0] + what[1]
				}
				lines = append(lines, line)
			}
		}
	}
	return lines, text
}

// screenshots keeps the page at the width of a phone and of a desk, in both themes.
func (s *site) screenshots(ctx context.Context, t *testing.T, name, path string, person *harness.Client) {
	t.Helper()
	for width, size := range map[string]string{"phone": "390,1400", "desk": "1440,1100"} {
		for theme, number := range map[string]string{"dark": "0", "light": "1"} {
			file := filepath.Join(s.evidence, name+"-"+width+"-"+theme+".png")
			_, _, err := s.browse(ctx, t, person.Cookie(), path, "--hide-scrollbars", "--window-size="+size,
				"--blink-settings=preferredColorScheme="+number, "--screenshot="+file)
			if err != nil {
				t.Errorf("no picture of %s: %v", name, err)
			}
		}
	}
}

// measurePage shows the calendar in a frame as wide as a window, and writes how wide
// its content is and how many titles do not fit in their place.
const measurePage = `<!doctype html><body><iframe width="%d" height="1400" src="/calendar?month=%s"></iframe><script>
setInterval(() => {
  const page = document.querySelector("iframe").contentDocument;
  const titles = [...page.querySelectorAll(".calendar-release-title")];
  const cut = titles.filter((title) => title.scrollWidth > title.clientWidth).length;
  if (titles.length > 0) document.body.dataset.size = page.documentElement.scrollWidth + " wide, " + cut + " cut";
}, 100);</script>`

// sizeWithLongTitle measures the page in a window of this width, when the title of
// the requested film is one long word.
func (s *calendarSite) sizeWithLongTitle(ctx context.Context, t *testing.T, window int) string {
	t.Helper()
	target, err := url.Parse(s.bloom.URL)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Header.Set("Cookie", s.member.Cookie())
			r.Out.Header.Del("Accept-Encoding")
		},
		ModifyResponse: func(r *http.Response) error {
			// Bloom does not allow a frame around its pages.
			r.Header.Del("X-Frame-Options")
			r.Header.Del("Content-Security-Policy")
			if r.Request.URL.Path != "/api/v1/calendar" {
				return nil
			}
			body, readErr := io.ReadAll(r.Body)
			body = bytes.ReplaceAll(body, []byte(fmt.Sprint("Title ", requestedFilm)), bytes.Repeat([]byte("Long"), 60))
			r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
			r.Header.Set("Content-Length", strconv.Itoa(len(body)))
			return readErr
		},
	})
	mux.HandleFunc("/measure", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if _, writeErr := fmt.Fprintf(w, measurePage, window, inDays(5)[:7]); writeErr != nil {
			t.Error(writeErr)
		}
	})
	front := httptest.NewServer(mux)
	defer front.Close()
	document, err := chrome(ctx, t, front.URL+"/measure", "--window-size=1600,1500", "--dump-dom")
	if err != nil {
		t.Error(err)
	}
	size := regexp.MustCompile(`data-size="([^"]+)"`).FindStringSubmatch(document)
	if size == nil {
		t.Fatalf("the page did not show a release in a window of %d pixels", window)
	}
	return size[1]
}

// checkCalendarPage: OP-3 and OP-4 in a browser. Each person finds the same dates on
// the page as in the API, and the page tells what is missing in it.
func checkCalendarPage(ctx context.Context, t *testing.T, s *calendarSite) {
	t.Helper()
	for _, person := range []struct {
		name   string
		client *harness.Client
		want   []string
	}{
		{"a", s.a, slices.Concat(libraryLines(), followedLines())},
		{"b", s.member, slices.Concat(libraryLines(), requestedLines(30))},
		{"approver", s.api, slices.Concat(libraryLines(), requestedLines(30))},
	} {
		got, text := s.onPage(ctx, t, person.client)
		slices.Sort(got)
		slices.Sort(person.want)
		if !slices.Equal(got, person.want) {
			t.Errorf("the page shows %s %q, want %q", person.name, got, person.want)
		}
		if !slices.ContainsFunc(text, func(line string) bool { return strings.HasPrefix(line, "1 title is skipped") }) {
			t.Errorf("the page does not tell %s about the skipped title: %q", person.name, text)
		}
	}
	document, _, err := s.browse(ctx, t, s.stranger.Cookie(), "/calendar", "--dump-dom")
	if text := visibleText(document); err != nil || !slices.Contains(text, "Access denied") || strings.Contains(document, "calendar-day") {
		t.Errorf("a person who may not browse sees %q (%v)", text, err)
	}
	// A phone shows the whole title. A month has no room for it, and cuts it.
	for window, want := range map[int]string{390: "390 wide, 0 cut", 1440: "1440 wide, "} {
		if size := s.sizeWithLongTitle(ctx, t, window); !strings.HasPrefix(size, want) {
			t.Errorf("with a title without spaces the page is %s, want %s", size, want)
		}
	}
	s.screenshots(ctx, t, "month", "/calendar?month="+inDays(5)[:7], s.api)
	s.screenshots(ctx, t, "empty-month", "/calendar?month=2030-01", s.a)
}

// yesterday moves every stored time back by a day, so that all titles are due.
func (s *calendarSite) yesterday(ctx context.Context, t *testing.T) time.Time {
	t.Helper()
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Truncate(time.Second)
	value := yesterday.Format(calendarStamp)
	s.exec(ctx, t, "UPDATE calendar_titles SET attempted_at = '"+value+"', read_at = '"+value+"' WHERE read_at IS NOT NULL")
	return yesterday
}

// pass stops Bloom, lets change work on its records, and starts it. Bloom reads the
// calendar when it starts, and then once a minute.
func (s *calendarSite) pass(ctx context.Context, t *testing.T, change func()) {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	// A stop in the middle of a pass leaves its lease for up to a minute.
	s.exec(ctx, t, "UPDATE calendar_reader SET lease_expires_at = NULL WHERE id = 1", mayMatchNothing)
	if change != nil {
		change()
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
}

const (
	mayMatchNothing = true
	// calendarStamp is how both databases take a time.
	calendarStamp = "2006-01-02T15:04:05.000000Z"
)

func (s *calendarSite) exec(ctx context.Context, t *testing.T, statement string, optional ...bool) {
	t.Helper()
	changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement)
	if err != nil || (changed == 0 && len(optional) == 0) {
		t.Fatalf("%s: changed %d rows (%v)", statement, changed, err)
	}
}

// checkMovedDate: a date that moved is right after the next daily read, and is not
// on its old day any more (OP-3).
func checkMovedDate(ctx context.Context, t *testing.T, s *calendarSite) {
	t.Helper()
	s.tmdb.Release(requestedFilm, map[int]string{inCinemas: inDays(5), digital: inDays(33), onDisc: inDays(45)})
	s.pass(ctx, t, func() { s.yesterday(ctx, t) })
	s.wait(ctx, t, minutePass, "the moved date is right", func(ctx context.Context) error {
		return s.shows(ctx, "b", s.member, slices.Concat(libraryLines(), requestedLines(33)))
	})
}

// checkTwoProcesses: with a second Bloom on the same database, each title is still
// asked once a day, and never more than four calls arrive in a second.
func checkTwoProcesses(ctx context.Context, t *testing.T, s *calendarSite) {
	t.Helper()
	more := make([]int, 0, 20)
	for number := 7100; number < 7120; number++ {
		more = append(more, number)
		s.follow(ctx, t, s.a, number)
	}
	folder := filepath.Join(s.evidence, "second")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := harness.NewBloom(ctx, s.database, folder, slices.Concat(s.proxy, settings)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, second.Stop) })
	s.pass(ctx, t, nil)
	s.allRead(ctx, t, more)
	// Both start at the same moment, on a day on which every title is due.
	both := func(change func()) {
		if err := second.Stop(); err != nil {
			t.Fatal(err)
		}
		started := make(chan error, 1)
		s.pass(ctx, t, func() {
			change()
			go func() { started <- second.Start(ctx, *binary) }()
		})
		if err := <-started; err != nil {
			t.Fatal(err)
		}
	}
	since := time.Now()
	want := len(more) + 2 + 2 // Two more movies, and the season on air and the specials of the series.
	var yesterday time.Time
	both(func() { yesterday = s.yesterday(ctx, t) })
	s.wait(ctx, t, minutePass, "the next day is read", func(context.Context) error {
		if calls := len(s.datesCalls(since)); calls < want {
			return fmt.Errorf("%d calls", calls)
		}
		return s.allStored(ctx, t, yesterday)
	})
	both(func() {}) // One more pass of each process.
	select {
	case <-time.After(3 * time.Second):
	case <-ctx.Done():
	}
	if calls := len(s.datesCalls(since)); calls != want {
		t.Errorf("two processes made %d calls, want %d", calls, want)
	}
	s.askedOnce(t, since, append(more, requestedFilm, followedFilm)...)
	s.fourASecond(t, s.datesCalls(time.Time{}))
}

// allStored: the stand-in counts a call before it answers. A restart before the answer is
// stored reads that one title again, and that is right.
func (s *calendarSite) allStored(ctx context.Context, t *testing.T, before time.Time) error {
	t.Helper()
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	var old int
	err := pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM calendar_titles WHERE attempted_at = '"+before.Format(calendarStamp)+"'").Scan(&old)
	if err == nil && old > 0 {
		err = fmt.Errorf("%d titles are not stored yet", old)
	}
	return err
}

func (s *calendarSite) allRead(ctx context.Context, t *testing.T, numbers []int) {
	t.Helper()
	s.wait(ctx, t, minutePass, "the new titles are read", func(context.Context) error {
		for _, number := range numbers {
			if len(s.tmdb.Calls(http.MethodGet, "/3/movie/"+strconv.Itoa(number))) == 0 {
				return fmt.Errorf("the title %d was not read", number)
			}
		}
		return nil
	})
}

// fourASecond allows 50 milliseconds for the way of a call to the stand-in.
func (s *calendarSite) fourASecond(t *testing.T, calls []time.Time) {
	t.Helper()
	if len(calls) < 10 {
		t.Errorf("only %d calls, too few to prove a limit", len(calls))
	}
	for index := 4; index < len(calls); index++ {
		if gap := calls[index].Sub(calls[index-4]); gap < 950*time.Millisecond {
			t.Errorf("5 calls within %s at %s", gap, calls[index].Format(time.TimeOnly))
		}
	}
}

// checkCalendarWithoutTMDB: while TMDB is away, the last dates stay with their age,
// and no title counts as broken. They are new again after it answers (OP-3).
func checkCalendarWithoutTMDB(ctx context.Context, t *testing.T, s *calendarSite) {
	t.Helper()
	s.tmdb.SetAway(true)
	var read time.Time
	s.pass(ctx, t, func() { read = s.yesterday(ctx, t) })
	state := func(failure string, sameAge bool) func(context.Context) error {
		return func(ctx context.Context) error {
			_, page, err := s.calendar(ctx, "b", s.member)
			got := ""
			if page.Failure != nil {
				got = *page.Failure
			}
			if err == nil && (got != failure || page.Skipped != 1 || page.ReadAt == nil || page.ReadAt.Equal(read) != sameAge) {
				err = fmt.Errorf("failure %q, %d skipped, read at %s; want %q, 1, the time from before: %t", got, page.Skipped, page.ReadAt, failure, sameAge)
			}
			return errors.Join(err, s.shows(ctx, "b", s.member, slices.Concat(libraryLines(), requestedLines(33))))
		}
	}
	s.wait(ctx, t, minutePass, "the page says that TMDB is away", state("unavailable", true))
	if _, text := s.onPage(ctx, t, s.member); !slices.Contains(text, "TMDB does not answer. Bloom tries again within about 15 minutes. The last known dates stay.") {
		t.Errorf("the page does not say that TMDB is away: %q", text)
	}
	s.screenshots(ctx, t, "tmdb-away", "/calendar?month="+inDays(5)[:7], s.member)
	s.tmdb.SetAway(false)
	s.pass(ctx, t, func() { s.endPause(ctx, t) })
	s.wait(ctx, t, minutePass, "the dates are new again", state("", false))
}

// endPause moves the end of the wait for TMDB into the past.
func (s *calendarSite) endPause(ctx context.Context, t *testing.T) {
	t.Helper()
	s.exec(ctx, t, "UPDATE calendar_reader SET retry_at = '2020-01-01T00:00:00.000000Z' WHERE retry_at IS NOT NULL", mayMatchNothing)
}

// checkRemovedRequest: without the request, its title is gone at once.
func checkRemovedRequest(ctx context.Context, t *testing.T, s *calendarSite) {
	t.Helper()
	if err := s.member.Expect(ctx, http.StatusOK, "calendar-cancel", http.MethodPost, "/requests/"+s.requestID+"/cancel", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.shows(ctx, "b", s.member, libraryLines()), s.shows(ctx, "approver", s.api, libraryLines())); err != nil {
		t.Error(err)
	}
	if err := s.shows(ctx, "a", s.a, slices.Concat(libraryLines(), followedLines())); err != nil {
		t.Errorf("the control: %v", err)
	}
}

// checkManyTitles: of 1,001 titles the newest 1,000 are read, at most four a
// second, and the page says that one is left out (OP-3). Three people follow them,
// because one can follow 500.
func checkManyTitles(ctx context.Context, t *testing.T, s *calendarSite) {
	t.Helper()
	people := []*harness.Client{s.a, s.member, s.person(ctx, t, "calendar-c", "requests.read.own", "notifications.manage.own")}
	s.tmdb.SetAway(true) // Nothing is read before all are there.
	const first, titles = 100_000, 1001
	for index := range titles {
		s.tmdb.Release(first+index, map[int]string{digital: inDays(1 + index%40)})
		s.follow(ctx, t, people[index/400], first+index)
	}
	var since time.Time
	s.pass(ctx, t, func() { // Bloom is stopped, so no title is read before the time.
		s.tmdb.SetAway(false)
		s.endPause(ctx, t)
		since = time.Now()
	})
	s.wait(ctx, t, 8*time.Minute, "1,000 titles are read", func(ctx context.Context) error {
		_, page, err := s.calendar(ctx, "many", s.a)
		if calls := len(s.datesCalls(since)); err == nil && (calls < titles-1 || page.LeftOut != 1) {
			err = fmt.Errorf("%d titles read, %d left out", calls, page.LeftOut)
		}
		return err
	})
	calls := s.datesCalls(since)
	if oldest := s.tmdb.Calls(http.MethodGet, "/3/movie/"+strconv.Itoa(first)); len(calls) != titles-1 || slices.ContainsFunc(
		oldest, func(call standin.Call) bool { return call.At.After(since) }) {
		t.Errorf("%d titles were read, and the oldest %d times, want 1000 and 0", len(calls), len(oldest))
	}
	s.fourASecond(t, calls)
	fmt.Printf("NOTE\t%s\tread %d titles in %s\n", t.Name(), len(calls), calls[len(calls)-1].Sub(calls[0]).Round(time.Second))
}
