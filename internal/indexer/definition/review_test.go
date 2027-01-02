package definition

import (
	"runtime"
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

func selectorError(source string, answer AnswerType) error {
	template, err := parseTemplate(source)
	if err != nil {
		return err
	}
	_, err = newSelector(template, answer)
	return err
}

// SD-6: a selector can only use what the public files use. Everything else is refused
// before the library sees it, above all the regular expressions that it can compile.
func TestSD6OnlyKnownPartsOfCSS(t *testing.T) {
	t.Parallel()
	for _, good := range []string{
		`td:nth-child(2n+1):nth-last-child( 2 )`, `td:nth-of-type(odd):nth-last-of-type(-n + 3)`, `a:contains("x(')"):contains('y"('):contains(Only)`,
		`a:contains(\00a0GB)`, `a:has(b):not(:empty, .c)`, `:root:FIRST-child:last-child:first-of-type:last-of-type`,
		`a[href][b="]"][c='['][d^="1"][e$="2"][f*="3"][g!="4"][name=size]`, `a[href="\"x\""]`, `a /* :matches(x) */ > b ~ c + d, #id.class`, `tr[id^="tor_"]:not(:contains("\"a\""))`,
	} {
		if err := selectorError(good, AnswerHTML); err != nil {
			t.Errorf("control: %s: %v", good, err)
		}
	}
	for _, evil := range []string{
		`:matches(x{1000}y{1000})`, `a:matchesown(x)`, `a:MATCHES(x)`, `a:m\61tches(x)`, `a:\6d atches(x)`, `a[b#="x{1000}"]`, `a[b #= x]`, `a[b\23="x"]`, `a\:matches(x)`,
		`a:matches(')` + strings.Repeat(":not(b", 500) + strings.Repeat(")", 500), `a:/**/matches(x)`, `a:containsown("x")`, `a:haschild(b)`, `a:lang(en)`, `a:hover`, `a::before`, `a:before`,
		`a[b~="x"]`, `a[b|="x"]`, `a[b="x" i]`, `a|b`, `\61 b`, `a:contains(x(y))`, `a:contains("x)`, `a:nth-child(x)`, `a[b="x]`, `a[b`, `a:`, `a /* x`,
	} {
		if err := selectorError(evil, AnswerHTML); err == nil || !strings.Contains(err.Error(), "the selector") {
			t.Errorf("%s: %v", evil, err)
		}
	}
}

// SD-6: selectors keep little memory. The eight of the review kept 142 MiB.
func TestSD6SelectorsKeepLittleMemory(t *testing.T) {
	pattern := strings.Repeat("x{1000}y{1000}", 180)
	kept := []Selector{}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for _, source := range []string{":matches(" + pattern + ")", `:contains("` + pattern + `")`, `:has(a:contains("` + pattern + `"))`, ":not(:matches(" + pattern + "))"} {
		for _, kind := range []string{"a", "b"} {
			if selector, err := newSelector(Template{Source: kind + source}, AnswerHTML); err == nil {
				kept = append(kept, selector)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if size := int64(after.HeapAlloc) - int64(before.HeapAlloc); size > 1<<20 || len(kept) != 4 {
		t.Errorf("%d selectors keep %d bytes", len(kept), size)
	}
	runtime.KeepAlive(kept)
}

const smallFeed = `<?xml version="1.0" encoding="UTF-8"?><!-- x --><rss xmlns:torznab="t"><channel><item><Title>A &amp; B</Title>` +
	`<pubDate>Tue, 13 Oct 2026</pubDate><pubdateX>no</pubdateX><enclosure URL="u" length="5"/><torznab:attr name="seeders" value="7"/>` +
	`<description><![CDATA[<b>x</b>]]></description></item></channel></rss>`

// SD-2: a selector for XML finds names with capital letters, such as pubDate.
func TestSD2SelectorForXMLFindsNamesWithCapitalLetters(t *testing.T) {
	t.Parallel()
	document, err := parseXML(t.Context(), []byte(smallFeed))
	if err != nil {
		t.Fatal(err)
	}
	for source, want := range map[string]string{
		"rss > channel > item": "", "item > pubDate": "Tue, 13 Oct 2026", "title": "A & B", `[name=seeders]`: "", "attr": "", "description": "<b>x</b>",
		`item:has(pubDate:contains("Oct")) > Title`: "A & B", ":root": "",
	} {
		selector, err := newSelector(Template{Source: source}, AnswerXML)
		if err != nil || selector.Answer != AnswerXML {
			t.Fatalf("%s: %s, %v", source, selector.Answer, err)
		}
		found := cascadia.QueryAll(document, selector.CSS)
		if len(found) != 1 || want != "" && (found[0].FirstChild == nil || found[0].FirstChild.Data != want) {
			t.Errorf("%s finds %d elements", source, len(found))
		}
	}
	enclosure := cascadia.Query(document, cascadia.MustCompile("enclosure"))
	if len(enclosure.Attr) != 2 || enclosure.Attr[0].Key != "url" || enclosure.Attr[0].Val != "u" {
		t.Errorf("attributes %+v", enclosure.Attr)
	}
	for name, source := range map[string]string{
		"cut": smallFeed[:200], "nothing": "", "only text": "x", "entity": `<!DOCTYPE a [<!ENTITY x "y">]><a>&x;</a>`,
		"deep": strings.Repeat("<a>", maxXMLLevels+1) + strings.Repeat("</a>", maxXMLLevels+1),
	} {
		if _, err := parseXML(t.Context(), []byte(source)); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}

func TestSD2PathOfJSONKeepsCapitalLetters(t *testing.T) {
	t.Parallel()
	selector, err := newSelector(Template{Source: "Data.fileName:has(Free)"}, AnswerJSON)
	if err != nil || selector.Answer != AnswerJSON || selector.JSON.Steps[0].Name != "Data" || selector.JSON.Steps[1].Name != "fileName" ||
		selector.JSON.Steps[2].Condition.Path.Steps[0].Name != "Free" {
		t.Errorf("%+v, %v", selector.JSON, err)
	}
}

// SD-2: an expression is a fixed text. What a function or a value would make of it can
// only be known later, and then it can be wrong or mean something else.
func TestSD2ComputedExpressionIsRefused(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		`{{ re_replace .Keywords (re_replace "x" "x" "(") "y" }}`, `{{ re_replace .Keywords .Config.a "y" }}`, `{{ re_replace .Keywords "(" "y" }}`,
	} {
		if _, err := parseTemplate(source); err == nil {
			t.Errorf("%s is accepted", source)
		}
	}
	for _, source := range []string{`{{ re_replace "x" "x" "(" }}`, `{{ .Config.sort }}`, `{{ if .True }}(a){{ end }}`, `{{ "(a)" }}`} {
		template, err := parseTemplate(source)
		if err != nil {
			t.Fatal(err)
		}
		for name, more := range map[string][]Template{"regexp": nil, "re_replace": {{Source: "x"}}} {
			if _, err := newFilter(valueFilters, name, append([]Template{template}, more...)); err == nil {
				t.Errorf("%s with %s is accepted", name, source)
			}
		}
	}
	for _, source := range []string{`a{{ re_replace "x" "x" "(" }}`, `a:contains("{{ or .Config.a .Config.b }}")`} {
		if err := selectorError(source, AnswerHTML); err == nil {
			t.Errorf("the selector %s is accepted", source)
		}
	}
}

// SD-2: a text that means something else in the language of the files is refused.
func TestSD2TextWithAnotherMeaningIsRefused(t *testing.T) {
	t.Parallel()
	for source, valid := range map[string]bool{
		`{{ join .Categories "\n" }}`: false, `{{ eq .Config.a "\t" }}`: false, `{{ re_replace .Keywords "a" "\\1" }}`: false,
		`{{ "a\\b" }}`: false, `{{ join .Categories "\"" }}`: true, `{{ re_replace .Keywords "\s\"" "-" }}`: true,
	} {
		if _, err := parseTemplate(source); (err == nil) != valid {
			t.Errorf("%s: %v", source, err)
		}
	}
	for argument, valid := range map[string]bool{"replace": true, "strip": false} {
		if _, err := newFilter(valueFilters, "diacritics", []Template{{Source: argument}}); (err == nil) != valid {
			t.Errorf("diacritics %s: %v", argument, err)
		}
	}
}

// SD-6: two conditions are the same only when all of their texts are. The text here is
// what a printed term has between its parts.
func TestSD2ConditionsWithSimilarTextsAreTwo(t *testing.T) {
	t.Parallel()
	const between = ` Name: Function: Arguments:[]} {Text:`
	first, second := `eq "a`+between+`a" "a`+between+`a"`, `eq "a" "a`+between+`a`+between+`a"`
	if err := selectorError(`a{{ if `+first+` }}:has({{ end }}b{{ if `+second+` }}){{ end }}`, AnswerHTML); err == nil {
		t.Error("the bracket without an end is accepted")
	}
	if err := selectorError(`a{{ if eq "x  )(y" "z" }}:has({{ end }}b{{ if eq "x" "y  )(z" }}){{ end }}`, AnswerHTML); err == nil {
		t.Error("the bracket without an end is accepted with the signs of the key")
	}
	if err := selectorError(`a{{ if `+first+` }}:has({{ end }}b{{ if `+first+` }}){{ end }}`, AnswerHTML); err != nil {
		t.Errorf("control: %v", err)
	}
}

// SD-2: two backslashes are one backslash, and do not keep a text from ending.
func TestSD2TextEndsAfterTwoBackslashes(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		`{{ re_replace .Keywords "\\" "-" }}`: `\\`, `{{ re_replace .Keywords "a\\\"b" "-" }}`: `a\\"b`, `{{ re_replace .Keywords "}}\"" "-" }}`: `}}"`,
	} {
		template, err := parseTemplate(source)
		if err != nil || template.Parts[0].Value.Arguments[1].Text != want {
			t.Errorf("%s: %+v, %v", source, template.Parts, err)
		}
	}
	if _, err := parseTemplate(`{{ re_replace .Keywords "\\\" "-" }}`); err == nil {
		t.Error("a text without an end is accepted")
	}
	for source, valid := range map[string]bool{`a:contains("x\\")`: true, `a:contains("x\\\")`: false} {
		if err := selectorError(source, AnswerJSON); (err == nil) != valid {
			t.Errorf("%s: %v", source, err)
		}
	}
}

// SD-2: some pages have a number as the value of an attribute, and a file can name it without
// quotation marks. CSS wants them there, so Bloom adds them. It does so for a number alone.
func TestSD2NumberWithoutQuotationMarks(t *testing.T) {
	t.Parallel()
	page, err := html.Parse(strings.NewReader(`<table border=1 cellspacing=0><tr><td id=found></table><table border=10 cellspacing=0><tr><td></table><table border="1 " cellspacing=0><tr><td></table>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{
		`table[border=1][cellspacing=0] > tbody > tr > td`, `table[border = 1 ] td`, `td:not(table[border!=1] td)`, `table[border=1]:has(td) td`, `table[border="1"] td`,
	} {
		css, _, err := parseSelector(selector, AnswerHTML)
		if err != nil {
			t.Errorf("%s: %v", selector, err)
			continue
		}
		if found := cascadia.QueryAll(page, css); len(found) != 1 || len(found[0].Attr) != 1 {
			t.Errorf("%s finds %d cells, want the one of the first table", selector, len(found))
		}
	}
	for _, refused := range []string{`a[b=1x]`, `a[b=1-2]`, `a[b=-1]`, `a[b=1.5]`, `a[b=100%]`, `a[b=1 2]`, `a[b=]`, `a[1=1]`, `.1`, `a[b=1"]`, `a[b='1]`} {
		if err := selectorError(refused, AnswerHTML); err == nil {
			t.Errorf("%s is read", refused)
		}
	}
	// A text that only looks like such a test stays as it is.
	if checked, err := checkCSS(`a[b="[c=1]"]:contains("[d=2]")`); err != nil || !strings.HasPrefix(checked, `a[b="[c=1]"]:matches(`) {
		t.Errorf("%s, %v", checked, err)
	}
}
