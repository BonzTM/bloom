package definition

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
)

// testNow is a Friday. No test reads the clock of the machine.
var testNow = time.Date(2027, 1, 1, 12, 30, 0, 0, time.UTC)

func testRun() Run {
	return Run{
		Now: testNow, Budget: NewBudget(1 << 20), Categories: []string{"1", "22"},
		Values: map[string]string{"Config.sort": "7", "Config.free": "", "Config.2facode": "9", "Result.title": "A Film", "Keywords": "a  b"},
	}
}

func filters(t *testing.T, steps ...[]string) []Filter {
	t.Helper()
	result := make([]Filter, 0, len(steps))
	for _, step := range steps {
		arguments := make([]Template, 0, len(step))
		for _, source := range step[1:] {
			template, err := parseTemplate(source)
			if err != nil {
				t.Fatal(err)
			}
			arguments = append(arguments, template)
		}
		filter, err := newFilter(valueFilters, step[0], arguments)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, filter)
	}
	return result
}

// SD-3: each filter of a value changes it as the files expect.
func TestSD3EachTextFilter(t *testing.T) {
	t.Parallel()
	rows := []struct {
		filter      []string
		value, want string
	}{
		{[]string{"append", " {{ .Config.sort }}x"}, "a", "a 7x"},
		{[]string{"prepend", "{{ .Result.title }}: "}, "a", "A Film: a"},
		{[]string{"prepend", "{{ .Result.missing }}"}, "a", "a"},
		{[]string{"replace", "a", "{{ .Config.sort }}"}, "banana", "b7n7n7"},
		{[]string{"replace", "", "x"}, "ab", "ab"},
		{[]string{"replace", "$1", "."}, "a$1", "a."},
		{[]string{"re_replace", `(?<=S)0(\d)`, "$1"}, "S01 S02", "S1 S2"},
		{[]string{"re_replace", `(?<year>\d{4})`, "(${year})"}, "é 2026", "é (2026)"},
		{[]string{"re_replace", `(\w)(\w)`, "$2$1$$$9$"}, "abcd", "ba$$9$dc$$9$"},
		{[]string{"re_replace", `(a)`, "$12"}, "a", "a2"},
		{[]string{"re_replace", `(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)`, "$10$1"}, "abcdefghij", "ja"},
		{[]string{"re_replace", `x*`, "-"}, "ab", "-a-b-"},
		{[]string{"regexp", `id=(\d+)`}, "a?id=12&id=13", "12"},
		{[]string{"regexp", `id=(\d+)`}, "nothing", ""},
		{[]string{"regexp", `\d+`}, "12", ""},
		{[]string{"regexp", `(a)|(b)`}, "b", ""},
		{[]string{"querystring", "cat"}, "browse.php?a=1&cat=12%20x#cat=3", "12 x"},
		{[]string{"querystring", "category[0]"}, "?category%5B0%5D=5", "5"},
		{[]string{"querystring", "cat"}, "browse.php?cats=1", ""},
		{[]string{"querystring", "cat"}, "cat=1", ""},
		{[]string{"split", "|", "1"}, "a|b|c", "b"},
		{[]string{"split", "/", "-1"}, "a/b/c", "c"},
		{[]string{"split", "by", "0"}, "a bx", "a "}, // only the first character separates
		{[]string{"trim"}, " \u00a0a b\n", "a b"},
		{[]string{"trim", "'\""}, `''"a"'`, `a`},
		{[]string{"tolower"}, "ÀB", "àb"},
		{[]string{"toupper"}, "àb", "ÀB"},
		{[]string{"urldecode"}, "a%20b+c%C3%A9", "a b cé"},
		{[]string{"urlencode"}, "a b&é", "a+b%26%C3%A9"},
		{[]string{"htmldecode"}, "a &amp; &#39;b&#39; &eacute;", "a & 'b' é"},
		{[]string{"base64decode"}, "bWFnbmV0Oj94dD0_", "magnet:?xt=?"},
		{[]string{"base64decode"}, "YWI/IGE+==", "ab? a>"},
		{[]string{"diacritics", "replace"}, "Amélie Ñandú Žižek", "Amelie Nandu Zizek"},
		// The example of the format description.
		{[]string{"validfilename"}, "aFile?Name>With<Invalid*Symbols", "aFileNameWithInvalidSymbols"},
		{[]string{"validfilename"}, `AC/DC\Live: "a|b"`, "ACDCLive ab"}, // 0magnet
		// The example of the format description.
		{
			[]string{"validate", "Action, Adventure, Crime, Comedy, Science_Fiction, War"},
			"crime, x264, 1080p, (music), pack, comedy, Science_Fiction, dd5.1, Hip/Hop", "crime, comedy, science fiction",
		},
		{[]string{"validate", "action, drama, comedy, home_&_garden"}, `action.drama "comedy" home_&_garden 1080p`, "action, drama, comedy, home & garden"}, // funfile
		{[]string{"validate", "Drama, War"}, "Drama / War / drama", "drama, war"},
		{[]string{"validate", "Боевик, Драма"}, "Боевик\n\tДрама", "боевик, драма"}, // selezen
	}
	for _, row := range rows {
		got, err := testRun().Apply(t.Context(), row.value, filters(t, row.filter))
		if err != nil || got != row.want {
			t.Errorf("%q on %q: %q, %v, want %q", row.filter, row.value, got, err, row.want)
		}
	}
}

func TestSD3FiltersRunInTheirOrder(t *testing.T) {
	t.Parallel()
	got, err := testRun().Apply(t.Context(), "?cat=Movies_HD", filters(t, []string{"querystring", "cat"}, []string{"split", "_", "1"}, []string{"prepend", "x"}, []string{"tolower"}))
	if err != nil || got != "xhd" {
		t.Errorf("%q, %v", got, err)
	}
}

func TestSD3EncodingOfTheSite(t *testing.T) {
	t.Parallel()
	run := testRun()
	run.Encoding = charmap.Windows1251
	if got, err := run.Apply(t.Context(), "фильм", filters(t, []string{"urlencode"})); err != nil || got != "%F4%E8%EB%FC%EC" {
		t.Errorf("encode: %q, %v", got, err)
	}
	if got, err := run.Apply(t.Context(), "%F4%E8%EB%FC%EC", filters(t, []string{"urldecode"})); err != nil || got != "фильм" {
		t.Errorf("decode: %q, %v", got, err)
	}
	if _, err := run.Apply(t.Context(), "日本", filters(t, []string{"urlencode"})); err == nil {
		t.Error("a character that the encoding does not have is accepted")
	}
}

func TestSD3FilterWithoutAResultIsAnError(t *testing.T) {
	t.Parallel()
	for value, filter := range map[string][]string{
		"a|b": {"split", "|", "2"}, "a-b": {"split", "-", "-3"}, "%zz": {"urldecode"}, "***": {"base64decode"}, "/w": {"base64decode"},
		"x": {"append", "{{ .Config.unheard }}"},
	} {
		if got, err := testRun().Apply(t.Context(), value, filters(t, filter)); err == nil || !strings.Contains(err.Error(), "filter "+filter[0]) {
			t.Errorf("%q on %q: %q, %v", filter, value, got, err)
		}
	}
}

// SD-3: andmatch keeps a row that has all words of the search.
func TestSD3AndMatch(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		title, keywords string
		length          int
		want            bool
	}{
		{"Blade.Runner.2049.2017.1080p", "Blade Runner 2049", 0, true},
		{"Blade Runner 1982", "Blade Runner 2049", 0, false},
		{"Show.S01E02.720p", "show s01", 0, true},
		{"Show S01E02", "show s01e03", 0, false},
		{"Amélie (2001)", "amelie 2001", 0, true},
		{"Фильм Первый", "фильм первый", 0, true},
		{"Anything", "", 0, true},
		// backups cuts each name after 66 characters, and the year of this film is behind that.
		{"Dr Strangelove or How I Learned to Stop Worrying and Love the Bomb", "Dr Strangelove or How I Learned to Stop Worrying and Love the Bomb 1964", 66, true},
		{"Dr Strangelove or How I Learned to Stop Worrying and Love the Bomb", "Dr Strangelove or How I Learned to Stop Worrying and Love the Bomb 1964", 0, false},
	} {
		if got := MatchesWords(row.title, row.keywords, row.length); got != row.want {
			t.Errorf("%q with %q and %d: %v", row.title, row.keywords, row.length, got)
		}
	}
}

func TestSD3Templates(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"plain": "plain",
		"{{ range .Categories }}c{{.}}=1&{{ end }}x":                               "c1=1&c22=1&x",
		"{{ join .Categories \";\" }}|{{ .Categories }}":                           "1;22|1,22",
		"{{ if .Config.free }}yes{{ else }}no{{ end }}":                            "no",
		"{{ if .Config.sort }}yes{{ end }}":                                        "yes",
		"{{ if and (.Config.sort) (eq .Config.sort \"7\") }}a{{ end }}":            "a",
		"{{ if or .Config.free .Result.missing }}a{{ else }}b{{ end }}":            "b",
		"{{ or .Result.missing .Result.title }}":                                   "A Film",
		"{{ and .Result.title .Config.sort }}":                                     "7",
		"{{ and .Config.free .Config.sort }}|":                                     "|",
		"{{ if ne .Query.Season \"\" }}a{{ else }}b{{ end }}":                      "b",
		"{{ .True }}{{ .False }}{{ .Today.Year }}{{ .Config.2facode }}":            "True20279",
		"{{ re_replace .Keywords \"[\\s]+\" \"%\" }}":                              "a%b",
		"{{ if .Config.sort }}{{ if .Config.free }}a{{ else }}b{{ end }}{{ end }}": "b",
	} {
		template, err := parseTemplate(source)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := testRun().Fill(t.Context(), template); err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", source, got, err, want)
		}
	}
	missing, err := parseTemplate("{{ if .Config.unheard }}{{ end }}")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := testRun().Fill(t.Context(), missing); err == nil || !strings.Contains(err.Error(), `unknown setting "unheard"`) {
		t.Errorf("missing setting: %q, %v", got, err)
	}
}

// SD-6: a replacement that would make 400 MB stops at the budget of 1 MiB, and not when
// it is done. Not parallel, because it counts memory.
func TestSD6ReplacementStopsInBetween(t *testing.T) {
	value := strings.Repeat("a", 100_000)
	for _, name := range []string{"replace", "re_replace"} {
		steps := filters(t, []string{name, "a", strings.Repeat("b", 4000)})
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := testRun().Apply(t.Context(), value, steps)
		runtime.ReadMemStats(&after)
		if made := (after.TotalAlloc - before.TotalAlloc) >> 20; !errors.Is(err, ErrTooMuchOutput) || made > 20 {
			t.Errorf("%s: %v after %d MiB", name, err, made)
		}
	}
}

// SD-6 for the work on a value: output and time have one limit for everything that
// an answer needs. The controls stay just inside.
func TestSD6WorkStopsAtItsBudget(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 1000)
	for name, step := range map[string][]string{
		"replace": {"replace", "a", long}, "re_replace": {"re_replace", "a", long}, "append": {"append", "{{ range .Categories }}" + long + "{{ end }}"},
	} {
		run := testRun()
		run.Categories = make([]string, 1000)
		if _, err := run.Apply(t.Context(), strings.Repeat("a", 1100), filters(t, step)); !errors.Is(err, ErrTooMuchOutput) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := testRun().Apply(t.Context(), "aaa", filters(t, step)); err != nil {
			t.Errorf("control: %s: %v", name, err)
		}
	}
	// Many small steps share the budget.
	run := testRun()
	run.Budget = NewBudget(10 * len("value"))
	for range 10 {
		if _, err := run.Apply(t.Context(), "value", filters(t, []string{"tolower"})); err != nil {
			t.Fatalf("control: %v", err)
		}
	}
	if _, err := run.Apply(t.Context(), "value", filters(t, []string{"tolower"})); !errors.Is(err, ErrTooMuchOutput) {
		t.Errorf("the 11th step: %v", err)
	}
	over, cancel := context.WithCancel(t.Context())
	cancel()
	for name, step := range map[string][]string{"text": {"tolower"}, "matches": {"re_replace", "a", "b"}} {
		if _, err := testRun().Apply(over, "aaa", filters(t, step)); !errors.Is(err, context.Canceled) {
			t.Errorf("%s after the time is over: %v", name, err)
		}
	}
}

// SD-6: one replacement can name a large group many times. The work stops before the
// text is in memory: 256 KB, 2048 times, would be 512 MB.
func TestSD6RepeatedGroupStopsInBetween(t *testing.T) {
	run := testRun()
	steps := filters(t, []string{"re_replace", "(?s)(.+)", strings.Repeat("$1", 2048)})
	var err error
	used := memoryOf(func() { _, err = run.Apply(t.Context(), strings.Repeat("a", 256<<10), steps) })
	if !errors.Is(err, ErrTooMuchOutput) || used > 16 {
		t.Errorf("%d MB, %v", used, err)
	}
}

// SD-6: a page of 9 MB that is one long list. Only the part that the file wants is made.
func TestSD6SplitOfALargePage(t *testing.T) {
	run := testRun()
	run.Budget = NewBudget(10 << 20)
	page := strings.Repeat("|", 9<<20) + "last"
	for position, want := range map[string]string{"1": "", "-1": "last"} {
		used := memoryOf(func() {
			if got, err := run.Apply(t.Context(), page, filters(t, []string{"split", "|", position})); err != nil || got != want {
				t.Errorf("part %s: %q, %v", position, got, err)
			}
		})
		if used > 1 {
			t.Errorf("part %s took %d MB", position, used)
		}
	}
}

// SD-6: an expression that cannot decide ends with the time of the answer, and its error
// has neither the page nor the expression. Not parallel, because another test looks for
// matches that go on.
func TestSD6MatchEndsWithTheAnswer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	began := time.Now()
	_, err := testRun().Apply(ctx, strings.Repeat("a", 40)+"!", filters(t, []string{"re_replace", "^(a|aa)+$", ""}))
	if took := time.Since(began); err == nil || took > 500*time.Millisecond || strings.Contains(err.Error(), "aaa") || strings.Contains(err.Error(), "(a|aa)") {
		t.Errorf("after %s: %v", took, err)
	}
}

// SD-6: a large page that a file changes once fits into the limit for one page, and a
// larger one does not. Not parallel, for the same reason.
func TestSD6LargePageCountsOnce(t *testing.T) {
	page := strings.Repeat("row ", 6<<15)
	for _, filter := range [][]string{{"re_replace", "row", "row"}, {"replace", "row", "line"}, {"re_replace", "never", ""}} {
		run := testRun()
		run.Budget = NewBudget(1 << 20)
		if got, err := run.Apply(t.Context(), page, filters(t, filter)); err != nil || len(got) < len(page) {
			t.Errorf("%v: %d bytes, %v", filter, len(got), err)
		}
		run.Budget = NewBudget(len(page) - 1)
		if _, err := run.Apply(t.Context(), page, filters(t, filter)); !errors.Is(err, ErrTooMuchOutput) {
			t.Errorf("%v of a larger page: %v", filter, err)
		}
	}
}

// SD-6: a list of all categories inside another one counts before it is made.
func TestSD6JoinedCategoriesCount(t *testing.T) {
	t.Parallel()
	run := testRun()
	run.Budget = NewBudget(100)
	run.Categories = strings.Split(strings.Repeat("1000 ", 99)+"1000", " ")
	for _, source := range []string{"{{ if .Categories }}{{ end }}", `{{ if (join .Categories ",") }}{{ end }}`} {
		template, err := parseTemplate(source)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = run.Fill(t.Context(), template); !errors.Is(err, ErrTooMuchOutput) {
			t.Errorf("%s: %v", source, err)
		}
	}
}

// A template can have a password before the part that fails.
func TestSD3FailedTemplateReturnsNothing(t *testing.T) {
	t.Parallel()
	run := testRun()
	run.Values["Config.password"] = "correct horse"
	template, err := parseTemplate("{{ .Config.password }}&{{ .Config.unheard }}")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := run.Fill(t.Context(), template); err == nil || got != "" {
		t.Errorf("%q, %v", got, err)
	}
}

func memoryOf(work func()) (megabytes uint64) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	work()
	runtime.ReadMemStats(&after)
	return (after.TotalAlloc - before.TotalAlloc) >> 20
}
