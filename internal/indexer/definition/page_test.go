package definition

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

func pageRow(title, category, date, more string) string {
	return `<tr><td><a href="?cat=` + category + `"><img src="c.png"></a><td><a href="details.php?id=7&amp;hit=1"><span>new</span> ` + title + `</a> ` + more +
		` <a href="get.php?id=7">get</a><td>` + date + `<td>1.5 GB<td>12<td>3`
}

// As many sites write it: no end of a cell or a row, and no tbody.
func browsePage(rows ...string) string {
	return `<!doctype html><html><head><title>Browse</title><style>td > a { color: red }</style></head><body><table id=list><tr><th>Name` + strings.Join(rows, "\n") + `</table></body></html>`
}

func readPage(t *testing.T, d *Definition, run Run, page string) (Answer, error) {
	t.Helper()
	return patientReader().ReadAnswer(t.Context(), d, d.Search.Paths[0], run, []byte(page))
}

// withRows returns the definition with other rows and fields.
func withRows(t *testing.T, rest string) *Definition {
	t.Helper()
	head, _, _ := strings.Cut(fixture(t, "browse"), "  rows:")
	d, err := Read([]byte(head + rest))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// SD-3: a web page with its results. A changed page does not give the same ones.
func TestSD3AnswerAsAWebPage(t *testing.T) {
	t.Parallel()
	d := answerDefinition(t, "browse")
	film := "A Film 2026|details.php?id=7&hit=1|get.php?id=7||1610612736|2026-12-30T10:00:00Z|[2000]|12/15\n"
	show := "A Show S01|details.php?id=7&hit=1|get.php?id=7||1610612736|2026-12-31T23:59:00Z|[5000]|12/15\n"
	page := browsePage(pageRow("A Film 2026", "1", "2026-12-30 10:00", `<b class=f>Free</b>`), pageRow("A Show S01", "2", "2026-12-31 23:59", `<b>freeze</b>`))
	for name, test := range map[string]struct{ page, free, want string }{
		"both":                        {page, "", film + show},
		"free only, in these letters": {page, "True", film},
		"control: a changed page":     {strings.ReplaceAll(page, "details.php", "show.php"), "", ""},
	} {
		answer, err := readPage(t, d, answerRun("Config.free", test.free), test.page)
		if got := lines(answer); err != nil || got != test.want {
			t.Errorf("%s: %v\n%swant\n%s", name, err, got, test.want)
		}
	}
}

// What a page without results says. One that reports a failure is not an empty list.
func TestPagesWithoutResults(t *testing.T) {
	t.Parallel()
	d := answerDefinition(t, "browse")
	for name, test := range map[string]struct {
		page string
		want error
	}{
		"an empty list":   {browsePage(), nil},
		"a message":       {`<div class="error">Nothing here</div>`, nil},
		"an empty answer": {"", nil},
		"a failure":       {`<div class="error">The database is down</div>`, ErrSiteFailed},
		"a failure, and a script with the message": {`<script>const empty = "Nothing here"</script><div class="error">The database is down</div>`, ErrSiteFailed},
	} {
		if answer, err := readPage(t, d, answerRun(), test.page); !errors.Is(err, test.want) || len(answer.Results) != 0 {
			t.Errorf("%s: %+v, %v, want %v", name, answer, err, test.want)
		}
	}
	// A release can have the words of the failure in its name.
	page := `<div class="error">x</div>` + browsePage(pageRow("Error 2026", "1", "", ""))
	if answer, err := readPage(t, d, answerRun(), page); err != nil || len(answer.Results) != 1 {
		t.Errorf("a result beside a message: %+v, %v", answer, err)
	}
}

// SD-3: a result that goes over two rows, and the last one that the site has cut.
func TestSD3ResultsOverSeveralRows(t *testing.T) {
	t.Parallel()
	d := withRows(t, `  rows: {selector: tr.r, after: 1}
  fields:
    title: {selector: "td:nth-last-child(2)"}
    download: {selector: a, attribute: href}
    size: {selector: "td:last-child"}
`)
	page := `<table>` + strings.Repeat(`<tr class=r><td><a href=x>get</a></td></tr><tr class=r><td>One</td><td>5 MB</td></tr>`, 2) + `<tr class=r><td>Cut</td><td><a href=y>1 MB</a></td></tr></table>`
	answer, err := readPage(t, d, answerRun(), page)
	want := strings.Repeat("One||x||5242880|-|[]|-/-\n", 2) + "Cut||y||1048576|-|[]|-/-\n"
	if got := lines(answer); err != nil || got != want {
		t.Errorf("%v\n%swant\n%s", err, got, want)
	}
}

// SD-3: one date stands above the results of a day. A result with its own keeps it.
func TestSD3DateAboveAGroup(t *testing.T) {
	t.Parallel()
	d := withRows(t, `  rows:
    selector: tr:has(a)
    dateheaders:
      selector: td[colspan] > b
      filters:
        - {name: replace, args: ["Added ", ""]}
        - {name: dateparse, args: "yyyy-MM-dd"}
  fields:
    title: {selector: a}
    download: {selector: a, attribute: href}
    date: {selector: i, optional: true}
`)
	day := func(date string, rows ...string) string {
		return `<tr><td colspan=2><b>Added ` + date + `</b></td></tr>` + strings.Join(rows, "")
	}
	row := func(title, more string) string {
		return `<tr><td><a href=x>` + title + `</a>` + more + `</td></tr>`
	}
	page := `<table><tr><th>Name</th></tr>` + row("Before", "") + day("2026-12-30", row("One", ""), row("Two", "<i>2026-12-01</i>")) + `<tbody>` + row("Next part", "") + day("2026-12-29", row("Three", "")) + `</table>`
	answer, err := readPage(t, d, answerRun(), page)
	if err != nil || len(answer.Results) != 5 {
		t.Fatalf("%+v, %v", answer, err)
	}
	for index, want := range []string{"Before ", "One 2026-12-30", "Two 2026-12-01", "Next part 2026-12-30", "Three 2026-12-29"} {
		found, date := answer.Results[index], ""
		if !found.PublishedAt.IsZero() {
			date = found.PublishedAt.Format(time.DateOnly)
		}
		if got := found.Title + " " + date; got != want {
			t.Errorf("result %d is %q, want %q", index, got, want)
		}
	}
}

// SD-3: several days stand in the part of the table before. The nearest one above counts.
func TestSD3NearestDateAbove(t *testing.T) {
	t.Parallel()
	d := withRows(t, `  rows:
    selector: tr:has(a)
    dateheaders: {selector: "td[colspan] > b", filters: [{name: dateparse, args: yyyy-MM-dd}]}
  fields: {title: {selector: a}, download: {selector: a, attribute: href}}
`)
	day := func(date string) string { return `<tr><td colspan=2><b>` + date + `</b></td></tr>` }
	row := func(title string) string { return `<tr><td><a href=x>` + title + `</a></td></tr>` }
	page := `<table><tbody>` + row("None") + day("2026-12-31") + row("One") + day("2026-12-30") + day("2026-12-29") + `</tbody><tbody>` + row("Two") + row("Three") + `</tbody><tbody>` + day("2026-12-28") + `</table>`
	answer, err := readPage(t, d, answerRun(), page)
	got := make([]string, 0, len(answer.Results))
	for _, one := range answer.Results {
		got = append(got, one.Title+" "+one.PublishedAt.Format(time.DateOnly))
	}
	if want := []string{"None 0001-01-01", "One 2026-12-31", "Two 2026-12-29", "Three 2026-12-29"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%q, %v, want %q", got, err, want)
	}
}

// SD-3: a row can be the link itself, and the text of a selector means these letters only.
func TestSD3SelectorsAsTheFilesMeanThem(t *testing.T) {
	t.Parallel()
	page := `<p><a class=row href="one">Free "x" (1)</a></p><p><a class=row href="two">freeze` + "\u00a0" + `GB</a></p>`
	for selector, want := range map[string]string{
		`a`: "one two", `a:contains("Free")`: "one", `a:contains("free")`: "two", `a:contains(free)`: "two", `a:contains("FREE")`: "", `a:contains("\"x\" (")`: "one",
		`a:contains('(1)')`: "one", `a:contains(\00a0GB)`: "two", `a:contains("\0000a0GB")`: "two", `a:not(:contains("Free"))`: "two", `a:contains(".")`: "", `a:contains( 1 )`: "one",
	} {
		d := withRows(t, "  rows: {selector: a.row}\n  fields: {title: {selector: '"+strings.ReplaceAll(selector, "'", "''")+"', attribute: href}, download: {text: x}}\n")
		answer, err := readPage(t, d, answerRun(), page)
		var found []string
		for _, one := range answer.Results {
			found = append(found, one.Title)
		}
		if got := strings.Join(found, " "); err != nil || got != want {
			t.Errorf("%s finds %q, %v, want %q", selector, got, err, want)
		}
	}
}

// Pages that are not in UTF-8 are read in the encoding of the site.
func TestSD3PageInAnotherEncoding(t *testing.T) {
	t.Parallel()
	source := strings.Replace(fixture(t, "browse"), "type: public", "type: public\nencoding: windows-1251", 1)
	d, err := Read([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	page, err := d.Charset.NewEncoder().String(browsePage(pageRow("Фильм 2026", "1", "", "")))
	if err != nil {
		t.Fatal(err)
	}
	if answer, err := readPage(t, d, answerRun(), page); err != nil || len(answer.Results) != 1 || answer.Results[0].Title != "Фильм 2026" {
		t.Errorf("%+v, %v", answer, err)
	}
}

// reopened makes the parser open 400 elements again for each paragraph: 28 KB, and more than
// a million elements.
func reopened(tag string) string {
	var page strings.Builder
	page.WriteString("<p>")
	for index := range 400 {
		fmt.Fprintf(&page, "<%s a=%d>", tag, index)
	}
	return page.String() + "</p>" + strings.Repeat("<p>x</p>", 3000)
}

// SD-6: hostile pages end at a limit, and within little memory. Not parallel, because it
// counts memory.
func TestSD6HostilePagesStop(t *testing.T) {
	d := answerDefinition(t, "browse")
	at := func(parts int) string { return "<body>" + strings.Repeat("<p>", parts) }
	for name, test := range map[string]struct {
		page string
		want error
	}{
		"just below the limit":           {at(maxParts - 10), nil},
		"just above the limit":           {at(maxParts + 1), errTooManyParts},
		"10 MB of elements":              {at(maxAnswerBytes/3 - 10), errTooManyParts},
		"elements that open again":       {reopened("b"), errTooManyParts},
		"the same with a quote":          {reopened(`b x=">"`), errTooManyParts},
		"the same in a picture":          {"<svg><style>" + reopened("b"), errTooManyParts},
		"deep":                           {strings.Repeat("<div>", 600), errTooManyLevels},
		"a long text in many elements":   {strings.Repeat("<div>", 400) + strings.Repeat("y", 1<<20), errTooDeepText},
		"control: a long text in a few":  {"<div><div>" + strings.Repeat("y", 5<<20), nil},
		"control: an ordinary long list": {browsePage(strings.Repeat(pageRow("A Film", "1", "", "<b title='x'>Free</b>"), 3000)), nil},
	} {
		var err error
		used := memoryOf(func() { _, err = readPage(t, d, answerRun(), test.page) })
		t.Logf("%s: %d MB", name, used)
		if !errors.Is(err, test.want) || used > 55 {
			t.Errorf("%s: %v after %d MB, want %v", name, err, used, test.want)
		}
	}
	if refused, err := patientReader().RefusesLogin(t.Context(), answerDefinition(t, "pages"), answerRun(), []byte(reopened("b"))); refused || !errors.Is(err, errTooManyParts) {
		t.Errorf("the look for a refused login: %t, %v", refused, err)
	}
}

// The reading of a tag by hand does what this expression says, which is easier to read.
func TestPlainTag(t *testing.T) {
	t.Parallel()
	plain := regexp.MustCompile("^<(?:[a-zA-Z][a-zA-Z0-9]*(?:\\s+[^\\s\"'<>/=]+(?:=(?:\"[^\"<>]*\"|'[^'<>]*'|[^\\s\"'<>=`]+))?)*\\s*/?|/[a-zA-Z][a-zA-Z0-9]*\\s*)>")
	name := regexp.MustCompile(`^</?([a-zA-Z][^\s/><]*)`)
	pieces := []string{"<", ">", "/", "=", "`", "'", `"`, " ", "\n", "\t", "a", "B1", "x", "-", "é", "\x00", ` b="c"`, ` d='e'`, " f=g", " h", "!"}
	random, plainOnes := rand.New(rand.NewPCG(3, 4)), 0
	for range 200_000 {
		var tag strings.Builder
		tag.WriteString("<" + strings.Repeat("/", random.IntN(5)/4) + []string{"a", "b", "img", ""}[random.IntN(4)])
		for range random.IntN(7) {
			tag.WriteString(pieces[random.IntN(len(pieces))])
		}
		tag.WriteString(strings.Repeat(">", random.IntN(2)))
		text := tag.String()
		want := len(plain.FindString(text))
		if want > 0 {
			plainOnes++
		}
		if got := plainTagLength([]byte(text)); got != want {
			t.Fatalf("%q has the length %d, want %d", text, got, want)
		}
		wantName := ""
		if found := name.FindStringSubmatch(text); found != nil {
			wantName = strings.ToLower(found[1])
		}
		if got := tagName([]byte(text)); got != wantName {
			t.Fatalf("%q has the name %q, want %q", text, got, wantName)
		}
	}
	if plainOnes < 20_000 {
		t.Errorf("only %d of the tags were plain", plainOnes)
	}
}

// SD-6: whatever tags stand in a page, the count before the parser is never far below what
// the parser makes, also after an update of it. The pages repeat a few tags each, because
// only then do they add up.
func TestSD6CountBeforeTheParser(t *testing.T) {
	t.Parallel()
	names := slices.Concat(reopening, strings.Fields("p div table td tr th caption tbody span svg math mi desc title select option template button li object script style textarea body form hr pre iframe"))
	kinds := slices.Grow([]string{"x", "x", " ", "'", `"`, "<!--", "-->", "<![CDATA[", "]]>", "<img alt='>", `<img a"='" >`, "<br>", "</br>", `<annotation-xml encoding="text/html">`}, 2*len(names))
	for _, name := range names {
		kinds = append(kinds, "<"+name+">", "</"+name+">")
	}
	random := rand.New(rand.NewPCG(1, 2))
	for range 1500 {
		var page strings.Builder
		for index := range random.IntN(200) {
			fmt.Fprintf(&page, "<%s a=%d>", reopening[random.IntN(3)], index)
		}
		few := make([]string, 2+random.IntN(8))
		for index := range few {
			few[index] = kinds[random.IntN(len(kinds))]
		}
		for index := range 200 + random.IntN(600) {
			tag := few[random.IntN(len(few))]
			if random.IntN(4) == 0 {
				tag = strings.Replace(tag, ">", fmt.Sprintf(` y="%d">`, index), 1)
			}
			page.WriteString(tag)
		}
		document, err := html.Parse(strings.NewReader(page.String()))
		if err != nil {
			continue // It is too deep.
		}
		nodes := 0
		for range document.Descendants() {
			nodes++
		}
		if counted := countParts([]byte(page.String()), 1<<30); float64(nodes) > 1.1*float64(counted)+10 {
			t.Fatalf("counted %d, and the page has %d: %s", counted, nodes, page.String())
		}
	}
}

// A text of a selector can be empty, also after a setting is filled in. AngleSharp finds an
// empty text everywhere. Without any text, the selector is not valid.
func TestSelectorsWithAnEmptyText(t *testing.T) {
	t.Parallel()
	for source, valid := range map[string]bool{
		`a:contains("")`: true, `a:contains('')`: true, `a:contains( "" )`: true, `a:contains(" ")`: true, `a:contains("\"")`: true,
		`a:contains()`: false, `a:contains( )`: false, "a:contains(\n)": false,
	} {
		css, _, err := parseSelector(source, AnswerHTML)
		if (err == nil) != valid {
			t.Errorf("%q: %v, want valid %t", source, err, valid)
		}
		if page, parseErr := parsePage(t.Context(), []byte(`<a>x " y</a>`)); valid && (parseErr != nil || len(cascadia.QueryAll(page, css)) != 1) {
			t.Errorf("%q does not find the element, %v", source, parseErr)
		}
	}
	d := withRows(t, "  rows: {selector: \"tr:contains({{ .Keywords }})\"}\n  fields: {title: {selector: td}, download: {text: x}}\n")
	if _, err := readPage(t, d, answerRun("Keywords", " "), browsePage()); err == nil {
		t.Error("a search without words makes a selector that is valid")
	}
}

// A mistake in a parser costs one answer, and is in the log with its place, but without the
// text that it met. The turn is free again afterwards.
func TestPanicCostsOneAnswer(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	broken, good := answerDefinition(t, "browse"), answerDefinition(t, "browse")
	broken.Search.Rows.Selector.CSS, broken.Search.Rows.Selector.Source.Parts = cascadia.SelectorGroup{panicsWithText{}}, nil
	reader, page := patientReader(), []byte(browsePage(pageRow("A Film", "1", "", "")))
	reader.logger = slog.New(slog.NewJSONHandler(&log, nil))
	for range workers + 1 {
		if _, err := reader.ReadAnswer(t.Context(), broken, broken.Search.Paths[0], answerRun(), page); err == nil || err.Error() != "the answer cannot be read" {
			t.Fatalf("%v", err)
		}
	}
	text := log.String()
	if strings.Count(text, "\n") != workers+1 || !strings.Contains(text, `"level":"ERROR"`) || !strings.Contains(text, `"definition":"browse"`) ||
		!strings.Contains(text, "panicsWithText") || strings.Contains(text, "secret of the page") {
		t.Errorf("the log has %s", text)
	}
	log.Reset()
	if answer, err := reader.ReadAnswer(t.Context(), good, good.Search.Paths[0], answerRun(), page); err != nil || len(answer.Results) != 1 || log.Len() != 0 {
		t.Errorf("the next one: %+v, %v, log %s", answer, err, log.String())
	}
}

// panicsWithText is a selector whose mistake has a part of the page in its message.
type panicsWithText struct{ cascadia.Sel }

func (panicsWithText) Match(*html.Node) bool { panic("secret of the page") }

// The same for the reading of a definition. An ordinary reason is not in the log.
func TestPanicAndReasonOfADefinition(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	read := func(work func()) *Error {
		err := func() (err error) {
			defer recovered(&err, "the file cannot be read")
			work()
			return &Error{Text: "an ordinary reason"}
		}()
		problem, _ := errors.AsType[*Error](err)
		LogFault(slog.New(slog.NewJSONHandler(&log, nil)), "one", problem)
		return problem
	}
	if problem := read(func() {}); problem.Text != "an ordinary reason" || log.Len() != 0 {
		t.Errorf("%v is in the log: %s", problem, log.String())
	}
	if problem := read(func() { panic("secret of the file") }); problem.Text != "the file cannot be read" ||
		!strings.Contains(log.String(), "TestPanicAndReasonOfADefinition") || strings.Contains(log.String(), "secret of the file") {
		t.Errorf("%v, log %s", problem, log.String())
	}
}
