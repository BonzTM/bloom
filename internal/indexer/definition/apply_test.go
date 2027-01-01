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
		{[]string{"trim", "'\""}, `''"a"'`, `"a"`},
		{[]string{"tolower"}, "ÀB", "àb"},
		{[]string{"toupper"}, "àb", "ÀB"},
		{[]string{"urldecode"}, "a%20b+c%C3%A9", "a b cé"},
		{[]string{"urlencode"}, "a b&é", "a+b%26%C3%A9"},
		{[]string{"htmldecode"}, "a &amp; &#39;b&#39; &eacute;", "a & 'b' é"},
		{[]string{"base64decode"}, "bWFnbmV0Oj94dD0_", "magnet:?xt=?"},
		{[]string{"base64decode"}, "YWI/IGE+==", "ab? a>"},
		{[]string{"diacritics", "replace"}, "Amélie Ñandú Žižek", "Amelie Nandu Zizek"},
		{[]string{"validfilename"}, "AC/DC: a\x00b", "AC_DC: a_b"},
		{[]string{"validate", "Sci-Fi, Czarna komedia, Dokumentum, Film_Noir"}, "sci-fi / Dokumentum|unheard|czarna komedia, film noir", "Sci-Fi, Dokumentum, Czarna komedia, Film Noir"},
		{[]string{"validate", "Drama, Horror"}, "Drama Horror Else", "Drama, Horror"},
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

// SD-3: andmatch keeps a row with two words of the search, or with the only one.
func TestSD3AndMatch(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		title, keywords string
		want            bool
	}{
		{"The.Big.Film.2026", "the big film", true},
		{"The.Small.Film", "the big film", false},
		{"The Small Thing", "the big film", false},
		{"Amélie (2001)", "amelie", true},
		{"Other", "amelie", false},
		{"Anything", "", true},
		{"Anything", "the a of", true},
		{"Big thing", "big big", true},
		{"Big thing", "big big film", false},
		{"Film C", "b film", true},
		{"Фильм Первый", "фильм первый", true},
		{"Show S01E02", "show s01e03 x", false},
	} {
		if got := MatchesWords(row.title, row.keywords); got != row.want {
			t.Errorf("%q with %q: %v", row.title, row.keywords, got)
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
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := run.Apply(t.Context(), strings.Repeat("a", 256<<10), steps)
	runtime.ReadMemStats(&after)
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; !errors.Is(err, ErrTooMuchOutput) || used > 16 {
		t.Errorf("%d MB, %v", used, err)
	}
}
