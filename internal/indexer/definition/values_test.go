package definition

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dlclark/regexp2/v2"
)

// SD-2 for values: what each kind of value means.
func TestSD2TemplateIsUnderstood(t *testing.T) {
	t.Parallel()
	got, err := parseTemplate(`a{{ if and .Config.2facode (ne .Query.Season "") }}{{ re_replace .Keywords "[\s]+\"" "%" }}{{ else }}no{{ end }}{{ range .Categories }}c{{.}}{{ end }}`)
	name := func(name string) Term { return Term{Name: name} }
	condition := Term{Function: "and", Arguments: []Term{name("Config.2facode"), {Function: "ne", Arguments: []Term{name("Query.Season"), {}}}}}
	replace := Term{Function: "re_replace", Arguments: []Term{name("Keywords"), {Text: `[\s]+"`}, {Text: "%"}}}
	item := name(".")
	// Two compiled expressions are never equal, so its text is compared alone.
	compiled := got.Parts[1].Then[0].Value
	if compiled.Expression == nil || compiled.Expression.String() != replace.Arguments[1].Text {
		t.Errorf("expression %v", compiled.Expression)
	}
	compiled.Expression = nil
	want := []Part{
		{Text: "a"},
		{If: &condition, Then: []Part{{Value: &replace}}, Else: []Part{{Text: "no"}}},
		{Repeat: []Part{{Text: "c"}, {Value: &item}}},
	}
	if err != nil || !reflect.DeepEqual(got.Parts, want) {
		t.Errorf("got %+v, %v", got.Parts, err)
	}
	conditions, err := parseTemplate(`a{{ if .Config.a }}{{ .Config.b }}{{ "c" }}{{ else }}no{{ end }}`)
	if err != nil {
		t.Fatal(err)
	}
	if samples, err := conditions.samples(); err != nil || !reflect.DeepEqual(samples, []string{"ano", "ax1c"}) {
		t.Errorf("samples %q, %v", samples, err)
	}
	if plain, err := parseTemplate("no } value"); err != nil || plain.Parts != nil {
		t.Errorf("plain text: %+v, %v", plain, err)
	}
	for _, unknown := range []string{"{{ .Secret }}", "{{ .Config. }}", "{{ .Config.a.b }}", "{{ .Query.Mood }}", "{{ 1 }}", "{{ lt .True .True }}", "{{ .True .True }}", "{{ range .Keywords }}{{ end }}"} {
		if _, err := parseTemplate(unknown); err == nil {
			t.Errorf("%s is accepted", unknown)
		}
	}
}

func TestSD2PathOfAJSONAnswerIsUnderstood(t *testing.T) {
	t.Parallel()
	zero := 0
	name := func(name string) JSONStep { return JSONStep{Name: name} }
	for source, want := range map[string]*JSONPath{
		"$":                  {FromRoot: true},
		"$.total":            {FromRoot: true, Steps: []JSONStep{name("total")}},
		"$[0].id":            {FromRoot: true, Steps: []JSONStep{{Index: &zero}, name("id")}},
		"..category":         {FromRow: true, Steps: []JSONStep{name("category")}},
		"files[0].file-name": {Steps: []JSONStep{name("files"), {Index: &zero}, name("file-name")}},
		`data:has(a.b):not(:contains("Old One"))`: {Steps: []JSONStep{
			name("data"),
			{Condition: &JSONCondition{Kind: "has", Path: &JSONPath{Steps: []JSONStep{name("a"), name("b")}}}},
			{Condition: &JSONCondition{Kind: "not", Path: &JSONPath{Steps: []JSONStep{{Condition: &JSONCondition{Kind: "contains", Text: "Old One"}}}}}},
		}},
	} {
		got, err := newSelector(Template{Source: source}, AnswerJSON)
		if err != nil || !reflect.DeepEqual(got.JSON, want) || got.CSS != nil {
			t.Errorf("%s: %+v, %v", source, got.JSON, err)
		}
	}
	for _, unknown := range []string{"", "a..b", "a[x]", "a[-1]", "a[1", "a)", "a:is(b)", "a:has(b", "a:contains()", "a b", "a > b"} {
		if _, err := newSelector(Template{Source: unknown}, AnswerJSON); err == nil {
			t.Errorf("%q is accepted", unknown)
		}
	}
}

func TestSD2QuotedTextOfAConditionStaysAsItIs(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		`a:contains("'HD'")`: `'HD'`, `a:contains('"HD"')`: `"HD"`, `a:contains("a)b")`: "a)b", `a:contains( "x" )`: "x",
		`a:contains("say \"x\"")`: `say "x"`, `a:contains(Only Upload)`: "Only Upload", `a:contains(it's)`: "it's",
		`a:contains("` + strings.Repeat("(", 30) + `")`: strings.Repeat("(", 30),
	} {
		selector, err := newSelector(Template{Source: source}, AnswerJSON)
		if err != nil || selector.JSON.Steps[1].Condition.Text != want {
			t.Errorf("%s: %+v, %v", source, selector.JSON, err)
		}
	}
	for _, unknown := range []string{`a:contains("x)`, `a:contains("x" y)`, `a:contains("")`, `a:contains("x"`} {
		if _, err := newSelector(Template{Source: unknown}, AnswerJSON); err == nil {
			t.Errorf("%s is accepted", unknown)
		}
	}
}

func TestSD2TextInATemplateIsCheckedAsItIs(t *testing.T) {
	t.Parallel()
	for source, valid := range map[string]bool{`rows[{{ "0" }}]`: true, `rows[{{ "x" }}]`: false} {
		template, err := parseTemplate(source)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := newSelector(template, AnswerJSON); (err == nil) != valid {
			t.Errorf("%s: %v", source, err)
		}
	}
}

func TestSD2SelectorWithATemplateIsCheckedInEachBranch(t *testing.T) {
	t.Parallel()
	nested := `{{ if .Config.a }}{{ if .Config.b }}a{{ else }}%s{{ end }}{{ else }}b{{ end }}`
	many := func(count int) string {
		var source strings.Builder
		source.WriteString("a")
		for index := range count {
			fmt.Fprintf(&source, "{{ if .Config.c%d }}:has(b){{ end }}", index)
		}
		return source.String()
	}
	for source, valid := range map[string]bool{
		`tr{{ if .Config.free }}:has(b){{ else }}{{ end }}`:     true,
		`tr{{ if .Config.free }}:has(b{{ else }}{{ end }}`:      false,
		`tr{{ if .Config.free }}{{ else }}:unheard-of{{ end }}`: false,
		`a[href*="{{ .Config.link }}"]`:                         true,
		strings.Replace(nested, "%s", "c", 1):                   true,
		strings.Replace(nested, "%s", ":unheard-of", 1):         false,
		// One condition is the same everywhere, so its bracket is always closed.
		`a{{ if .Config.a }}:has({{ end }}b{{ if .Config.a }}){{ end }}`: true,
		`a{{ if .Config.a }}:has({{ end }}b{{ if .Config.b }}){{ end }}`: false,
		`a{{ "(" }}`:       false,
		`a{{ ":has(b)" }}`: true,
		// Without a category, or with two, the brackets would not match.
		`a{{ range .Categories }}:has({{ end }}b)`:                            false,
		`a{{ if .Config.a }}{{ range .Categories }}:has(b){{ end }}{{ end }}`: false,
		many(maxConditions):     true,
		many(maxConditions + 1): false,
		"a" + strings.Repeat("{{ if .Config.same }}:has(b){{ end }}", maxConditions+1): true,
	} {
		template, err := parseTemplate(source)
		if err != nil {
			t.Fatal(err)
		}
		selector, err := newSelector(template, AnswerXML)
		if (err == nil) != valid || selector.CSS != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
	if selector, err := newSelector(Template{Source: "tr:has(b), p"}, AnswerHTML); err != nil || len(selector.CSS) != 2 {
		t.Errorf("without a template: %+v, %v", selector, err)
	}
}

func TestSD2FilterIsUnderstood(t *testing.T) {
	t.Parallel()
	rows := []struct {
		rules     map[string]filterRule
		name      string
		arguments []string
		valid     bool
	}{
		{valueFilters, "querystring", []string{"cat"}, true},
		{valueFilters, "querystring", nil, false},
		{valueFilters, "querystring", []string{"a", "b"}, false},
		{valueFilters, "split", []string{"/", "-1"}, true},
		{valueFilters, "split", []string{"/", "last"}, false},
		{valueFilters, "trim", nil, true},
		{valueFilters, "shell", nil, false},
		{valueFilters, "andmatch", nil, false},
		{rowFilters, "andmatch", nil, true},
		{rowFilters, "andmatch", []string{"66"}, true},
		{rowFilters, "andmatch", []string{"all"}, false},
		{rowFilters, "trim", nil, false},
		{valueFilters, "re_replace", []string{`(?<=S)0(\d)`, "$1"}, true},
		{valueFilters, "re_replace", []string{`(`, "$1"}, false},
		{valueFilters, "regexp", []string{"{{ if .True }}({{ else }}{{ end }}"}, false},
		{valueFilters, "regexp", []string{"{{ .Config.sort }}"}, false},
		{valueFilters, "regexp", []string{`{{ "(" }}`}, false},
		{valueFilters, "regexp", []string{`^{{ range .Categories }}({{ end }}a)$`}, false},
		{valueFilters, "regexp", []string{`{{ "(" }}a{{ ")" }}`}, false},
	}
	for _, row := range rows {
		arguments := make([]Template, 0, len(row.arguments))
		for _, source := range row.arguments {
			template, err := parseTemplate(source)
			if err != nil {
				t.Fatal(err)
			}
			arguments = append(arguments, template)
		}
		filter, err := newFilter(row.rules, row.name, arguments)
		if (err == nil) != row.valid {
			t.Errorf("%s %q: %v", row.name, row.arguments, err)
		}
		isExpression := row.valid && row.rules[row.name].expression && arguments[0].Parts == nil
		if (filter.Expression != nil) != isExpression && row.valid {
			t.Errorf("%s %q: expression %v", row.name, row.arguments, filter.Expression)
		}
	}
	// Spec 0007 counts 22 filters in use. Bloom knows each of them and no other.
	if count := len(valueFilters) + len(rowFilters); count != 22 {
		t.Errorf("%d filters", count)
	}
}

// SD-6 for files: what is inside one value has its own limits.
func TestSD6HostileValuesAreRefused(t *testing.T) {
	t.Parallel()
	nested := func(before, inside, after string, count int) string {
		return strings.Repeat(before, count) + inside + strings.Repeat(after, count)
	}
	template := func(source string) error { _, err := parseTemplate(source); return err }
	css := func(source string) error { _, err := newSelector(Template{Source: source}, AnswerHTML); return err }
	path := func(source string) error { _, err := newSelector(Template{Source: source}, AnswerJSON); return err }
	expression := func(source string) error { _, err := compileExpression(source); return err }
	for name, row := range map[string]struct {
		check      func(string) error
		good, evil string
	}{
		"long template":       {template, "{{ .Keywords }}" + strings.Repeat("x", maxTemplateBytes-15), "{{ .Keywords }}" + strings.Repeat("x", maxTemplateBytes-14)},
		"deep conditions":     {template, nested("{{ if .True }}", "x", "{{ end }}", 20), nested("{{ if .True }}", "x", "{{ end }}", 21)},
		"deep brackets":       {template, "{{ if " + nested("(", ".True", ")", 20) + " }}{{ end }}", "{{ if " + nested("(", ".True", ")", 21) + " }}{{ end }}"},
		"loop in a loop":      {template, "{{ range .Categories }}{{ . }}{{ end }}", "{{ range .Categories }}{{ range .Categories }}{{ end }}{{ end }}"},
		"another template":    {template, "{{ .Keywords }}", `{{ define "a" }}{{ template "a" }}{{ end }}`},
		"open condition":      {template, "{{ if .True }}{{ end }}", "{{ if .True }}"},
		"end without if":      {template, "{{ if .True }}{{ else }}{{ end }}", "{{ end }}"},
		"two else":            {template, "{{ if .True }}{{ else }}{{ end }}", "{{ if .True }}{{ else }}{{ else }}{{ end }}"},
		"open instruction":    {template, `{{ join .Categories "}}" }}`, `{{ join .Categories "}}`},
		"bad expression":      {template, `{{ re_replace .Keywords "\s+" "%" }}`, `{{ re_replace .Keywords "(" "%" }}`},
		"missing argument":    {template, `{{ eq .True .False }}`, `{{ eq .True }}`},
		"item without loop":   {template, "{{ range .Categories }}{{.}}{{ end }}", "{{ . }}"},
		"long selector":       {css, strings.Repeat("a", maxSelectorBytes), strings.Repeat("a", maxSelectorBytes+1)},
		"deep selector":       {css, nested("a:not(", "b", ")", 20), nested("a:not(", "b", ")", 21)},
		"brackets in a text":  {css, `a[b="` + strings.Repeat("(", 30) + `"]`, `a[b="` + strings.Repeat(")", 30) + `"] ` + nested("a:not(", "b", ")", 21)},
		"brackets after \\\"": {css, `a[b="\"` + strings.Repeat("(", 30) + `"]`, `a[b='\'` + strings.Repeat(")", 30) + `'] ` + nested("a:not(", "b", ")", 21)},
		"a mark in a comment": {css, `a /* " */ b`, `a /* " */ ` + nested("a:not(", "b", ")", 21) + ` /* " */`},
		"depth after a quote": {path, `a:contains(it's):has(b)`, `a:contains(it's)` + nested(":not(a", ":has(b)", ")", 21)},
		"deep path":           {path, nested("a:not(", "b", ")", 20), nested("a:not(", "b", ")", 21)},
		"empty path":          {path, "$", ""},
		"long expression":     {expression, strings.Repeat("a", maxExpressionBytes), strings.Repeat("a", maxExpressionBytes+1)},
		"deep expression":     {expression, nested("(", "a", ")", 50), nested("(", "a", ")", 51)},
		"look-around is .NET": {expression, `(?<=S)(?<number>\d+)(?!x)`, `(?<=S`},
	} {
		if err := row.check(row.good); err != nil {
			t.Errorf("control: %s: %v", name, err)
		}
		if err := row.check(row.evil); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}

// SD-6: an expression that tries without end stops by itself, and its work ends: no
// goroutine goes on. The control finds a match at once. The check reads the stacks of the
// whole process, so this test is not parallel: the parallel ones also search, and they
// wait until it is done.
func TestSD6ExpressionWithoutEndStops(t *testing.T) { //nolint:paralleltest // See above.
	expression, err := compileExpression(`^(a+)+$`)
	if err != nil {
		t.Fatal(err)
	}
	if found, matchErr := expression.MatchString("aaaa"); matchErr != nil || !found {
		t.Fatalf("control: %v, %v", found, matchErr)
	}
	started := time.Now()
	_, err = expression.MatchString(strings.Repeat("a", 60) + "b")
	took := time.Since(started)
	if !errors.Is(err, regexp2.ErrMatchTimeout) && !errors.Is(err, regexp2.ErrBacktrackingStackLimit) || took > 5*maxMatchTime {
		t.Fatalf("%v after %s", err, took)
	}
	stacks := make([]byte, 1<<20)
	if text := string(stacks[:runtime.Stack(stacks, true)]); strings.Contains(text, "regexp2.(*Runner)") || strings.Contains(text, ".scan(") {
		t.Error("the search goes on")
	}
}
