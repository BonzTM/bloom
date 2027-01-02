package definition

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// quiet is for the tests that are not about the log.
var quiet = slog.New(slog.DiscardHandler)

func answerDefinition(t *testing.T, name string) *Definition {
	t.Helper()
	definition, err := Read([]byte(fixture(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func answerRun(values ...string) Run {
	run := Run{Now: testNow, Values: map[string]string{"Config.sitelink": "https://tracker.test/", "Config.apikey": "key", "Config.free": ""}}
	for index := 0; index < len(values); index += 2 {
		run.Values[values[index]] = values[index+1]
	}
	return run
}

// lines writes each result in one line.
func lines(answer Answer) string {
	var text strings.Builder
	for _, r := range answer.Results {
		number := func(value *int) string {
			if value == nil {
				return "-"
			}
			return strconv.Itoa(*value)
		}
		date := "-"
		if !r.PublishedAt.IsZero() {
			date = r.PublishedAt.Format(time.RFC3339)
		}
		fmt.Fprintf(&text, "%s|%s|%s|%s|%d|%s|%v|%s/%s\n", r.Title, r.Details, r.Download+r.Magnet, r.InfoHash, r.Size, date, r.Categories, number(r.Seeders), number(r.Peers))
	}
	return text.String()
}

const trackerAnswer = `{"data":[
 {"type":"torrent","id":"7","attributes":{"name":"A Film 2026","category_id":1,"files":[{"name":"A.Film.2026.mkv"}],"download_link":"https://tracker.test/dl/7","info_hash":"AB","meta":{"genres":["Action","Drama"]},
  "internal":true,"seeders":12,"leechers":3,"created_at":"2026-12-15T19:52:15.389850+00:00","size":5368709120,"freeleech":"100%"}},
 {"type":"torrent","id":"8","attributes":{"name":"A Show S01","category_id":2,"files":[],"download_link":"https://tracker.test/dl/8","info_hash":null,"meta":{"genres":""},
  "internal":false,"seeders":0,"leechers":0,"created_at":"2026-12-15T21:52:15+02:00","size":1.5e3,"freeleech":"0%"}},
 {"type":"torrent","id":"9","attributes":{"name":null,"category_id":2,"download_link":"https://tracker.test/dl/9"}},
 {"type":"torrent","id":"10","attributes":{"name":"No link","category_id":9}}
],"total":4}`

// SD-3: an answer in JSON, with its lists, numbers, dates, missing values, and broken results.
func TestSD3AnswerInJSON(t *testing.T) {
	t.Parallel()
	film := "A.Film.2026.mkv|https://tracker.test/torrents/7|https://tracker.test/dl/7|AB|5368709120|2026-12-15T19:52:15Z|[2000]|12/15\n"
	show := "A Show S01|https://tracker.test/torrents/8|https://tracker.test/dl/8||1500|2026-12-15T19:52:15Z|[5000]|0/0\n"
	d := answerDefinition(t, "tracker")
	answer, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(trackerAnswer))
	if got := lines(answer); err != nil || got != film+show {
		t.Errorf("%v\n%swant\n%s", err, got, film+show)
	}
	if answer.Skipped[core.IndexerSkipTitle] != 1 || answer.Skipped[core.IndexerSkipLink] != 1 {
		t.Errorf("skipped %v, want one without a title and one without a link", answer.Skipped)
	}
	// A setting changes the selector of the rows.
	answer, err = NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun("Config.free", "True"), []byte(trackerAnswer))
	if got := lines(answer); err != nil || got != film {
		t.Errorf("free only: %v\n%s", err, got)
	}
}

// SD-3: each kind of value in JSON, as it arrives in a field. The title shows it.
func TestSD3ValuesInJSON(t *testing.T) {
	t.Parallel()
	const answer = `{"total":"7","data":[{"id":5,"yes":true,"no":false,"null":null,"text":" a [b] \"c\" ","whole":1.0,"half":0.5,"big":5368709120,
		"list":["x","y"],"objects":[{"n":"first","free":true},{"n":"second"}],"none":[],"date":"2026-12-31T23:30:00-01:00","day":"2026-12-31","inner":{"deep":{"er":"z"}}}]}`
	for block, want := range map[string]string{
		"selector: yes": "True", "selector: no": "False", "selector: 'null'": "", "selector: missing": "", "selector: text": `a [b] "c"`,
		"selector: whole": "1", "selector: half": "0.5", "selector: big": "5368709120", "selector: list": "x, y", "selector: 'list[1]'": "y", "selector: 'list[2]'": "",
		"selector: inner.deep.er": "z", "selector: $.total": "7", "selector: ..id": "5", "selector: inner": "",
		"selector: 'objects[1].n'": "second", "selector: 'objects:has(free)[0].n'": "first", "selector: 'objects:not(free)[0].n'": "second",
		"selector: 'whole:contains(.)'": "", "selector: 'half:contains(.)'": "0.5", "selector: 'inner:has(deep.er:contains(z)).deep.er'": "z",
		"selector: '$.data:has(objects:has(n:contains(second)))[0].id'": "5", "selector: '$.data:has(objects:has(n:contains(third)))[0].id'": "",
		"selector: date": "01/01/2027 00:30:00", "selector: day": "2026-12-31",
		"{selector: 'null', default: d}": "d", "{selector: missing, default: '{{ .Result._before }}'}": "before",
		"{selector: text, filters: [{name: regexp, args: '(z)'}], default: d}":   "d",
		"{selector: text, filters: [{name: split, args: ['|', 3]}], default: d}": "d",
		"{selector: list, default: d, filters: [{name: append, args: '!'}]}":     "x, y!",
		"{selector: missing, default: d, filters: [{name: append, args: '!'}]}":  "d",
		"{selector: yes, case: {'True': 'on', 'False': 'off'}}":                  "on",
		"{selector: half, case: {'1': 'full', '*': 'other'}}":                    "other",
		"{selector: half, case: {'1': 'full'}, default: d}":                      "d",
		"{selector: 'null', case: {'1': 'full'}, default: d}":                    "d",
		"{selector: no, case: {'False': '{{ .Result._before }}'}}":               "before",
		"{text: '{{ .Result._before }} and {{ .Config.apikey }}'}":               "before and key",
	} {
		if !strings.HasPrefix(block, "{") {
			block = "{" + block + "}"
		}
		source := fixture(t, "tracker")
		start, end := strings.Index(source, "  rows:"), len(source)
		source = source[:start] + "  rows: {selector: data}\n  fields:\n    _before: {text: before}\n    _value: " + block +
			"\n    title: {text: '<{{ .Result._value }}>'}\n    download: {text: x}\n" + source[end:]
		d, err := Read([]byte(source))
		if err != nil {
			t.Errorf("%s: %v", block, err)
			continue
		}
		got, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(answer))
		if err != nil || len(got.Results) != 1 || got.Results[0].Title != "<"+want+">" {
			t.Errorf("%s: %+v, %v, want %s", block, got.Results, err, want)
		}
	}
}

// SD-3: one film with two files, and one without any.
func TestSD3AnswerWithListsInResults(t *testing.T) {
	t.Parallel()
	d := answerDefinition(t, "movies")
	answer, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(`{"data":{"movies":[
		{"title":"One","date_uploaded_unix":1700000000,"torrents":[{"quality":"1080p","hash":"AA","size_bytes":10,"seeds":5,"peers":2},{"quality":"3D","hash":"BB","size_bytes":20}]},
		{"title":"Two","date_uploaded_unix":1700000000}]}}`))
	want := "One.1080p|||AA|10|2023-11-14T22:13:20Z|[2000]|5/7\nOne.3D|||BB|20|2023-11-14T22:13:20Z|[2000]|1/1\n"
	if got := lines(answer); err != nil || got != want {
		t.Errorf("%v\n%swant\n%s", err, got, want)
	}
}

// SD-3: a feed in XML. The filter andmatch leaves out what the search did not ask for.
func TestSD3AnswerInXML(t *testing.T) {
	t.Parallel()
	d := answerDefinition(t, "feed")
	item := func(title string) string {
		return `<item><title>` + title + `</title><comments>https://feed.test/1</comments><pubDate>Thu, 15 Jan 2026 16:24:34 +0100</pubDate>
			<enclosure url="https://feed.test/1.torrent?a=1&amp;b=2" length="5"/><torznab:attr name="category" value="5000"/><torznab:attr name="category" value="5070"/>
			<torznab:attr name="size" value="1024"/><torznab:attr name="seeders" value="4"/><torznab:attr name="peers" value="9"/></item>`
	}
	feed := `<?xml version="1.0" encoding="UTF-8"?><rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><title>Feed</title>` +
		item("Blade Runner 2049") + item("Blade Runner 1982") + `</channel></rss>`
	answer, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun("Query.Keywords", "blade runner 2049"), []byte(feed))
	want := "Blade Runner 2049|https://feed.test/1|https://feed.test/1.torrent?a=1&b=2||1024|2026-01-15T15:24:34Z|[5070]|4/9\n"
	if got := lines(answer); err != nil || got != want {
		t.Errorf("%v\n%swant\n%s", err, got, want)
	}
}

// What sites answer when there is nothing, and when something is wrong.
func TestAnswersWithoutResults(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		definition, answer string
		fails              bool
	}{
		"a row without its values":      {"tracker", `{"data":[{"id":"1"},"x"],"total":2}`, false},
		"an empty list":                 {"tracker", `{"data":[],"total":0}`, false},
		"a count of 0 and no list":      {"tracker", `{"total":0}`, false},
		"a message that the file knows": {"movies", `{"status":"nothing found"}`, false},
		"an empty feed":                 {"feed", `<rss><channel><title>Feed</title></channel></rss>`, false},
		"a wrong key":                   {"tracker", `{"message":"Unauthenticated."}`, true},
		"a web page":                    {"tracker", `<html><body>Just a moment...</body></html>`, true},
		"a web page for a feed":         {"feed", `<html><head><meta charset="utf-8"></head><body>Sign in</body></html>`, true},
		"an error of the feed":          {"feed", `<error code="100" description="Incorrect user credentials"/>`, true},
		"a cut answer":                  {"tracker", trackerAnswer[:len(trackerAnswer)/2], true},
		"a warning after the answer":    {"tracker", `{"data":[],"total":0}<br />Warning: cannot modify header`, true},
		"two answers in one":            {"tracker", `{"data":[],"total":0} {"data":[]}`, true},
		"nothing at all":                {"tracker", ``, true},
	} {
		d := answerDefinition(t, test.definition)
		answer, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(test.answer))
		if (err != nil) != test.fails || len(answer.Results) != 0 || err != nil && strings.Contains(err.Error(), "credentials") {
			t.Errorf("%s: %+v, %v", name, answer, err)
		}
	}
}

// patientReader has so much time that only the other limits end its work, on any computer.
// TestSD6SlowDefinitionsDoNotHoldUpAGoodOne proves the limit for the time.
func patientReader() *Reader {
	reader := NewReader(quiet)
	reader.short, reader.whole = time.Hour, 2*time.Hour
	return reader
}

// SD-6: a site that sends a huge answer, one that is nested without end, or a great many
// small values. Not parallel, because it counts memory.
func TestSD6LargeAnswersStop(t *testing.T) {
	for name, test := range map[string]struct{ definition, answer, want string }{
		"more than 10 MB":      {"tracker", `{"data":"` + strings.Repeat("a", maxAnswerBytes) + `"}`, "larger than 10 MB"},
		"deep lists":           {"tracker", strings.Repeat("[", 1<<20), "too many levels"},
		"deep objects":         {"tracker", strings.Repeat(`{"data":`, 1<<20), "too many levels"},
		"millions of values":   {"tracker", `{"data":[` + strings.Repeat("[],", 3<<20) + `[]]}`, "too many parts"},
		"deep elements":        {"feed", strings.Repeat("<a>", 1<<20), "too many levels"},
		"millions of elements": {"feed", "<rss>" + strings.Repeat("<a/>", 2<<20) + "</rss>", "too many parts"},
	} {
		d := answerDefinition(t, test.definition)
		var err error
		used := memoryOf(func() {
			_, err = patientReader().ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(test.answer))
		})
		if err == nil || !strings.Contains(err.Error(), test.want) || used > 55 {
			t.Errorf("%s: %v after %d MB", name, err, used)
		}
	}
	// Control: a large answer of a real shape, with names that the site has cut. Only the
	// first results count.
	d := answerDefinition(t, "tracker")
	row := strings.Replace(strings.TrimSuffix(strings.Split(trackerAnswer, "\n {")[1], ","), "A Film 2026", "A Film [2026", 1)
	large := `{"data":[` + strings.Repeat("{"+row+",", 999) + "{" + row + `],"total":1000}`
	answer, err := patientReader().ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(large))
	if err != nil || len(answer.Results) != maxResults {
		t.Errorf("control: %d results, %v", len(answer.Results), err)
	}
}

// SD-6: a hundred definitions whose work has no end, and a good one that comes last. Each of the
// others ends at its own limit. The good one waits only for the short turns before it, and for
// what is running: that is a count, and not a time, so a slow computer changes nothing. With the
// limits of Bloom, those turns are 100 × 50 ms for two at a time, far below the 10 seconds.
// Not parallel, because another test looks for matches that go on.
func TestSD6SlowDefinitionsDoNotHoldUpAGoodOne(t *testing.T) {
	slow := answerDefinition(t, "tracker")
	endless, err := newFilter(valueFilters, "re_replace", []Template{{Source: "^(a|aa)+$"}, {Source: ""}})
	if err != nil {
		t.Fatal(err)
	}
	for index := range slow.Search.Fields {
		if slow.Search.Fields[index].Name == "title_optional" {
			slow.Search.Fields[index].Block.Filters = []Filter{endless}
		}
	}
	answer := []byte(`{"data":[{"id":"1","attributes":{"name":"` + strings.Repeat("a", 60) + `!"}}],"total":1}`)
	reader, good := NewReader(quiet), answerDefinition(t, "tracker")
	started := time.Now()
	if _, err = reader.ReadAnswer(t.Context(), slow, slow.Search.Paths[0], answerRun(), answer); !errors.Is(err, ErrTooSlow) || time.Since(started) > 2*maxWork {
		t.Errorf("a slow one alone: %v after %s", err, time.Since(started))
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if turns := 100 * shortWork / workers; turns+maxWork > 10*time.Second {
		t.Errorf("with these limits, a hundred short turns take %s", turns)
	}
	var running sync.WaitGroup
	var ended atomic.Int64
	for range 100 {
		running.Go(func() {
			_, slowErr := reader.ReadAnswer(ctx, slow, slow.Search.Paths[0], answerRun(), answer)
			if !errors.Is(slowErr, ErrTooSlow) && !errors.Is(slowErr, context.Canceled) {
				t.Errorf("a slow one: %v", slowErr)
			}
			ended.Add(1)
		})
	}
	for reader.waitingFor() < 90 {
		time.Sleep(time.Millisecond)
	}
	// One comes when all are new, and one when many of the slow ones have had their short turn.
	for range 2 {
		started = time.Now()
		before := ended.Load()
		got, err := reader.ReadAnswer(t.Context(), good, good.Search.Paths[0], answerRun(), []byte(trackerAnswer))
		// Those that run already, and as many that end before this line is reached.
		if passed := ended.Load() - before; err != nil || len(got.Results) != 2 || passed > 2*workers {
			t.Errorf("the good one: %d results, %v, after the end of %d slow ones", len(got.Results), err, passed)
		}
		t.Logf("the good one waited %s", time.Since(started).Round(time.Millisecond))
	}
	stop()
	running.Wait()
}

// Whoever leaves the queue leaves no gap in it.
func TestTurnsGoToWhoStillWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turns := newTurns(1)
		if err := turns.take(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		order := make(chan string, 3)
		wait := func(name string, long bool) {
			go func() {
				if turns.take(t.Context(), long) == nil {
					order <- name
					turns.give()
				}
			}()
			synctest.Wait()
		}
		wait("long", true)
		left, leave := context.WithCancel(t.Context())
		go func() { _ = turns.take(left, false) }() //nolint:errcheck // It leaves.
		synctest.Wait()
		wait("short", false)
		leave()
		synctest.Wait()
		turns.give()
		synctest.Wait()
		if first, second := <-order, <-order; first != "short" || second != "long" {
			t.Errorf("turns went to %s and %s", first, second)
		}
		if err := turns.take(t.Context(), true); err != nil {
			t.Errorf("the place is lost: %v", err)
		}
	})
}

func TestSizesAndNumbersOfSites(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]int64{
		"5368709120": 5368709120, "25GB": 25 << 30, "1.5 GiB": 3 << 29, "512 MB": 512 << 20, "0 B": 0, "700 KB": 700 << 10, "2 TB": 2 << 40,
		"1,024.5 MB": 1024<<20 + 1<<19, "1.024,5 MB": 1024<<20 + 1<<19, "1,5 GB": 3 << 29, "1,024 MB": 1 << 30, "1 024 MB": 1 << 30, "1\u00a0024,5 Mo": 1024<<20 + 1<<19, "3 files, 2 MB": 2 << 20, "Size: 2 MB": 2 << 20, "3 Mo": 3 << 20, "1\u00a0GB": 1 << 30,
	} {
		if got, ok := parseSize(text); !ok || got != want {
			t.Errorf("%q = %d, %v, want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "-", "unknown", "5 apples", "99999999999 TB", "-1", "-1 MB", "Size: - 5 GB"} {
		if got, ok := parseSize(text); ok {
			t.Errorf("%q = %d", text, got)
		}
	}
	for text, want := range map[string]int{"12": 12, "1,234": 1234, "1.234": 1234, "7 seeders": 7, "1 234": 1234} {
		if got := parseCount(text); got == nil || *got != want {
			t.Errorf("%q = %v, want %d", text, got, want)
		}
	}
	for _, text := range []string{"none", "-1", "- 3", ""} {
		if got := parseCount(text); got != nil {
			t.Errorf("%q = %d", text, *got)
		}
	}
}

// SD-6: a selector that searches below each element again and again, on a deep document.
// The limits of the reader are its own here, so that no speed of a computer matters.
func TestSD6DeepSearchesStop(t *testing.T) {
	d := answerDefinition(t, "feed")
	deep := []byte("<rss>" + strings.Repeat(strings.Repeat("<a>", 95)+strings.Repeat("</a>", 95), 500) + "</rss>")
	for name, test := range map[string]struct {
		selector     string
		short, whole time.Duration
		want         error
	}{
		"it stops at its limit":         {"rss a:has(a:has(a + b))", 10 * time.Millisecond, 100 * time.Millisecond, ErrTooSlow},
		"it ends in the second attempt": {"a:has(b)", time.Nanosecond, time.Hour, errNoRows},
	} {
		css, _, err := parseSelector(test.selector, AnswerXML)
		if err != nil {
			t.Fatal(err)
		}
		d.Search.Rows.Selector = Selector{Answer: AnswerXML, CSS: css}
		reader := NewReader(quiet)
		reader.short, reader.whole = test.short, test.whole
		if _, err = reader.ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), deep); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
	if _, _, err := parseSelector("a:has(a:has(a:has(b)))", AnswerXML); err == nil {
		t.Error("three levels of :has are accepted")
	}
}

// SD-6: the limit also ends the reading of a large answer itself, and not only the search.
func TestSD6ReadingStops(t *testing.T) {
	t.Parallel()
	ended, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := parseJSON(ended, []byte(trackerAnswer)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("JSON: %v", err)
	}
	if _, err := parseXML(ended, []byte("<rss><channel/></rss>")); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("XML: %v", err)
	}
	feed, err := parseXML(t.Context(), []byte("<rss><channel/></rss>"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = matchesBelow(ended, feed, feedRoot, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("search: %v", err)
	}
	reader := NewReader(quiet)
	reader.short, reader.whole = time.Nanosecond, 2*time.Nanosecond
	d := answerDefinition(t, "tracker")
	if _, err := reader.ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(trackerAnswer)); !errors.Is(err, ErrTooSlow) {
		t.Errorf("both attempts: %v", err)
	}
}

// SD-6: a condition on all results for each result, again and again, and one long text
// that each of many results shows.
func TestSD6WorkOnJSONStops(t *testing.T) {
	t.Parallel()
	head, _, _ := strings.Cut(fixture(t, "tracker"), "  rows:")
	for name, test := range map[string]struct {
		reader       *Reader
		rows, answer string
		want         error
	}{
		"conditions": {
			NewReader(quiet), "'" + strings.Repeat("$.data:has(", 7) + "$.data" + strings.Repeat(")", 7) + "'",
			`{"data":[` + strings.Repeat("1,", 60) + `1]}`, ErrTooSlow,
		},
		"a long text": {patientReader(), "data", `{"text":"` + strings.Repeat("a", 1<<20) + `","data":[` + strings.Repeat("{},", 20) + `{}]}`, ErrTooMuchOutput},
	} {
		d, err := Read([]byte(head + "  rows: {selector: " + test.rows + "}\n  fields: {title: {selector: $.text}, download: {text: x}}\n"))
		if err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		_, err = test.reader.ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(test.answer))
		if took := time.Since(started); !errors.Is(err, test.want) || took > 2*maxWork {
			t.Errorf("%s: %v after %s", name, err, took)
		}
	}
}

// A page has the limit of its reader too, and NewReader gives it the one for every answer.
func TestPagesHaveTheLimitOfTheirReader(t *testing.T) {
	t.Parallel()
	d := answerDefinition(t, "tracker")
	d.Download = &Download{}
	for limit, want := range map[time.Duration]error{time.Nanosecond: ErrTooSlow, time.Hour: nil} {
		if _, err := NewReaderWithin(limit, quiet).ReadFileLinks(t.Context(), d, answerRun(), []byte("<p>page</p>")); !errors.Is(err, want) {
			t.Errorf("within %s: %v, want %v", limit, err, want)
		}
	}
	if reader := NewReader(quiet); reader.whole != maxWork {
		t.Errorf("the limit of Bloom is %s, want %s", reader.whole, maxWork)
	}
}

// SD-3: a file adds to an earlier field, for example the year to the title. Some results
// do not have that part.
func TestSD3AppendedFields(t *testing.T) {
	t.Parallel()
	head, _, _ := strings.Cut(fixture(t, "tracker"), "  rows:")
	d, err := Read([]byte(head + `  rows: {selector: data}
  fields:
    title: {selector: name}
    title|append: {selector: year, optional: true}
    category: {selector: first}
    category|append: {selector: second, optional: true}
    download: {text: x}
`))
	if err != nil {
		t.Fatal(err)
	}
	answer, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(`{"data":[{"name":"A","year":2026,"first":1,"second":2},{"name":"B","first":2},{"year":2026}]}`))
	want := "A,2026||x||0|-|[2000 5000]|-/-\nB||x||0|-|[5000]|-/-\n2026||x||0|-|[]|-/-\n"
	if got := lines(answer); err != nil || got != want {
		t.Errorf("%v\n%swant\n%s", err, got, want)
	}
}

// One broken row costs only itself: a site has removed the file, but not its entry.
func TestBrokenRowsCostOnlyThemselves(t *testing.T) {
	t.Parallel()
	d := answerDefinition(t, "tracker")
	broken := strings.Replace(trackerAnswer, `{"data":[`, `{"data":[{"type":"torrent","id":"6"},{"type":"torrent","id":"5","attributes":null},`, 1)
	answer, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(broken))
	if err != nil || len(answer.Results) != 2 || answer.Skipped[core.IndexerSkipUnreadable] != 2 {
		t.Errorf("%d results, skipped %v, %v", len(answer.Results), answer.Skipped, err)
	}
}

// A film can have the words in its title that a site sends for an empty list.
func TestTitleWithTheMessageForNoResults(t *testing.T) {
	t.Parallel()
	d := answerDefinition(t, "movies")
	answer, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), []byte(`{"data":{"movies":[{"title":"Nothing: nothing found","torrents":[{"quality":"3D","hash":"AA"}]}]}}`))
	if err != nil || len(answer.Results) != 1 {
		t.Errorf("%+v, %v", answer, err)
	}
}

// SD-3: a case can depend on a setting, and a value can have a part that is none of it.
func TestSD3CasesAndRemovedPartsInXML(t *testing.T) {
	t.Parallel()
	head, _, _ := strings.Cut(fixture(t, "feed"), "  rows:")
	head = strings.Replace(head, "caps:", "settings:\n  - {name: kind, type: text, label: Kind}\ncaps:", 1)
	d, err := Read([]byte(head + `  rows: {selector: item}
  fields:
    _free:
      case:
        "[name=\"{{ .Config.kind }}\"]": free
        "*": paid
    title: {selector: title, remove: span, filters: [{name: append, args: " {{ .Result._free }}"}]}
    details: {selector: title}
    download: {text: x}
`))
	if err != nil {
		t.Fatal(err)
	}
	feed := `<rss><channel><item><title>A <span>new</span>Film</title><attr name="gold"/></item><item><title>B</title></item></channel></rss>`
	answer, err := NewReader(quiet).ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun("Config.kind", "gold"), []byte(feed))
	if want := "A Film free|A newFilm|x||0|-|[]|-/-\nB paid|B|x||0|-|[]|-/-\n"; err != nil || lines(answer) != want {
		t.Errorf("%v\n%swant\n%s", err, lines(answer), want)
	}
}

// DL-12: a definition can say how long its site wants a torrent seeded.
func TestResultHasTheWishForSeeding(t *testing.T) {
	t.Parallel()
	reader := &answerReader{definition: &Definition{}}
	result, skip := reader.build(map[string]string{
		"Result.title": "A Film", "Result.download": "https://tracker.test/dl/7", "Result.minimumseedtime": "172800", "Result.minimumratio": "1.0",
	}, nil)
	if want := (core.Seeding{Time: 48 * time.Hour, Percent: 100}); skip != "" || result.Seeding != want {
		t.Errorf("the wish is %+v (%s), want %+v", result, skip, want)
	}
}
