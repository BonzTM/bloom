package definition

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReadKeepsEachPartOfAPageDefinition(t *testing.T) {
	t.Parallel()
	d, err := Read([]byte(fixture(t, "pages")))
	if err != nil {
		t.Fatal(err)
	}
	login, search, rows := d.Login, d.Search, d.Search.Rows
	for name, got := range map[string]any{
		"site":     []any{d.ID, d.Name, d.Type, d.Encoding, d.RequestDelay, d.FollowRedirect, d.TestLinkTorrent, d.Links, d.LegacyLinks, d.Replaces},
		"setting":  d.Settings[3],
		"category": d.Capabilities.Categories,
		"modes":    d.Capabilities.Modes["tv-search"],
		"login": []any{
			login.Method, login.SubmitPath.Source, login.Inputs[1].Name, login.Inputs[1].Value.Parts[0].Value.Name, login.Cookies,
			login.InputsAreSelectors, login.SelectorInputs[0].Name, login.SelectorInputs[0].Block.Attribute, login.Captcha.Input, login.Test.Path.Source,
			login.Headers[1].Value.Source, login.Errors[1].Message.Text.Source,
		},
		"download": []any{
			d.Download.Method, d.Download.Before.Inputs[0].Value.Source, d.Download.InfoHash.FromBefore,
			d.Download.InfoHash.Hash.Filters[0].Expression.String(), d.Download.Selectors[0].Selector.CSS == nil,
		},
		"paths": []any{
			len(search.Paths), search.Paths[0].OwnInputsOnly, search.Paths[1].OwnInputsOnly, search.Paths[0].Categories,
			*search.Paths[0].NoResults, search.Paths[1].NoResults == nil, search.Answer,
		},
		"rows":   []any{rows.After, rows.Filters[0].Name, rows.DateHeaders.Selector.CSS != nil, search.AllowEmptyInputs, search.Inputs[0].Name},
		"fields": []any{search.Fields[2].Name, search.Fields[2].Append, search.Fields[2].Block.Optional, search.Fields[3].Block.Text.Source, search.Fields[5].Block.Case[1].Match},
	} {
		want := map[string]any{
			"site": []any{
				"pages", "Pages", "private", "windows-1252", 2500 * time.Millisecond, true, false,
				[]string{"https://pages.test/"},
				[]string{"http://old.pages.test/"},
				[]string{"older-pages"},
			},
			"setting":  Setting{Name: "sort", Type: "select", Label: "Sort", Default: "4", Options: []Option{{"4", "created"}, {"7", "seeders"}}},
			"category": []Category{{ID: "9", Common: "Other"}, {ID: "1", Common: "Movies/HD", Description: "Movies", Default: true}},
			"modes":    []string{"q", "season", "ep", "imdbid"},
			"login": []any{
				"form", "take-{{ .Config.sort }}.php", `input[name="code"]`, "Config.2facode",
				[]string{"seen=1"},
				true, "token", "value", "answer",
				"index.php", "two", "{{ .Config.sitelink }} says no",
			},
			"download": []any{"post", "1", true, "([a-f0-9]{40})", true},
			"paths":    []any{2, true, false, []string{"1", "9"}, "Nothing", true, AnswerHTML},
			"rows":     []any{1, "andmatch", true, true, "$raw"},
			"fields":   []any{"title", true, true, "0", "*"},
		}[name]
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %#v\nwant %#v", name, got, want)
		}
	}
}

func TestReadKeepsThePathsOfAnAPIDefinition(t *testing.T) {
	t.Parallel()
	d, err := Read([]byte(fixture(t, "api")))
	if err != nil {
		t.Fatal(err)
	}
	zero, fields := 0, d.Search.Fields
	want := []*JSONPath{
		{Steps: []JSONStep{{Name: "files"}, {Index: &zero}, {Name: "name"}}},
		{FromRow: true, Steps: []JSONStep{{Name: "category"}}},
		{Steps: []JSONStep{{Name: "promo"}, {Name: "hash"}}},
	}
	for index, path := range want {
		if !reflect.DeepEqual(fields[index].Block.Selector.JSON, path) {
			t.Errorf("field %d: %+v", index, fields[index].Block.Selector.JSON)
		}
	}
	rows := d.Search.Rows
	if d.Search.Answer != AnswerJSON || rows.Attribute != "torrents" || !rows.Multiple || !rows.MissingAttributeIsNoRows ||
		!rows.Count.JSON.FromRoot || d.Login.Errors[0].Selector.CSS == nil || fields[3].Block.Case[0].Selector != nil {
		t.Errorf("search %+v", d.Search)
	}
	got, _, err := parseSelector(`data:has(a.b):not(name:contains("Old One"))`, AnswerJSON)
	if err != nil || got != nil {
		t.Fatal(got, err)
	}
}

// change replaces one piece of a fixture, so that only this piece can be the reason.
func change(t *testing.T, source, before, after string) string {
	t.Helper()
	if strings.Count(source, before) != 1 {
		t.Fatalf("%q is in the fixture %d times", before, strings.Count(source, before))
	}
	return strings.Replace(source, before, after, 1)
}

// SD-2: what Bloom does not understand is refused, with the line, the place, and a
// reason. The control is the same file without the change.
func TestSD2UnknownPartsAreRefusedWithAReason(t *testing.T) {
	t.Parallel()
	pages, api := fixture(t, "pages"), fixture(t, "api")
	rows := []struct{ source, before, after, want string }{
		{pages, "description:", "descr:", `line 4, descr: unknown instruction "descr"`},
		{pages, "      default: \"{{ .Result.category }}\"", "      fallback: x", `search.fields.title|append.fallback: unknown instruction "fallback"`},
		{pages, "name: querystring", "name: shell", `search.fields.category.filters.1: unknown filter "shell"`},
		{pages, "args: cat", "args: [a, b]", "the filter querystring has 2 arguments"},
		{pages, "args: 66", "args: many", "the filter andmatch needs a number"},
		{pages, "name: andmatch", "name: trim", `unknown filter "trim"`},
		{pages, "([a-f0-9]{40})", "([a-f0-9]{40}", "the expression"},
		{pages, "form#login", "form##login", "login.form: the selector"},
		{pages, `input[name="code"]`, `"input[name=\"code\""`, `login: the selector`},
		{pages, "img.free: 0", "img..free: 0", "search.fields.downloadvolumefactor.case.#1: the selector"},
		{pages, "title|append:", "title|join:", `unknown instruction "title|join"`},
		{pages, "type: private", "type: secret", "line 6, type: the format does not know this word"},
		{pages, "method: form", "method: magic", "login.method: the format does not know this word"},
		{pages, "type: checkbox", "type: slider", "settings.3.type: the format does not know this word"},
		{pages, "type: image", "type: sound", "login.captcha.type: the format does not know this word"},
		{pages, "encoding: windows-1252", "encoding: nonsense", "encoding: unknown encoding"},
		{pages, "requestDelay: 2.5", "requestDelay: NaN", "a number of seconds"},
		{pages, "after: 1", "after: -1", "a number from 0"},
		{pages, "optional: true", "optional: perhaps", "true or false"},
		{pages, "https://pages.test/", "javascript:alert(1)", "this is not the address of a site"},
		{pages, "https://pages.test/", "ftp://pages.test/", "this is not the address of a site"},
		{pages, "tv-search:", "podcast-search:", `unknown kind of search "podcast-search"`},
		{pages, "imdbid]", "mood]", "caps.modes.tv-search.4: unknown parameter of a search"},
		{pages, ".Config.username", ".Secret.username", "it uses an unknown value"},
		{pages, "{{ .Config.sitelink }} says no", "{{ .Config.unheard }} says no", `the file uses the setting "unheard", which it does not have`},
		{pages, "ne .Config.sort", "ne .Config.unheard", `search.inputs.free: the file uses the setting "unheard"`},
		{pages, "if .Keywords }}search.php", "if .Keywords }}{{ .Config.unheard }}", `the setting "unheard"`},
		{pages, "{{ .Result.category }}", "{{ .Result.unheard }}", `the file uses the field "unheard", which it does not have`},
		{api, "selector: promo.free\n", "selector: promo.free\n      remove: b\n", "remove is only for pages"},
		{pages, "range .Categories", "range .Keywords", "only .Categories can be repeated"},
		{pages, "ne .Config.sort", "lt .Config.sort", "it has an unknown instruction"},
		{pages, "id: pages", "id: ''", "id: the value does not have the expected form"},
		{pages, "id: pages\n", "", "id is missing"},
		{pages, "description: \"A site with web pages\"", "name: again", "appears twice"},
		{pages, "    selector: img#captcha", "    selector: [a, b]", "one value is expected here"},
		{pages, "caps:\n", "caps: none\nunused:\n", "names with values are expected here"},
		{pages, "    - path: other.php", "    - path: other.php\n      response: {type: json}", "different types of answers"},
		{api, "files[0].name", "files[x].name", "a position in a list is not a number"},
		{api, "files[0].name", "files..name", "a name is missing or has an unknown sign"},
		{api, "$.total", "$.total)", "something follows after its end"},
		{api, ":has(promo.free)", ":is(promo.free)", `unknown condition "is"`},
		{api, ":has(promo.free)", ":has(promo.free", "is not valid"},
		{api, "search:\n  path: api/torrents", "search:\n  path: [api/torrents]", "one value is expected here"},
	}
	for _, source := range []string{pages, api} {
		if _, err := Read([]byte(source)); err != nil {
			t.Fatalf("control: %v", err)
		}
	}
	for _, row := range rows {
		d, err := Read([]byte(change(t, row.source, row.before, row.after)))
		if _, ok := errors.AsType[*Error](err); !ok || d != nil || !strings.Contains(err.Error(), row.want) {
			t.Errorf("%q: %v, want %q", row.after, err, row.want)
		}
	}
}

// SD-2: one path without a list says the format of the answer too.
func TestSD2OnePathWithoutAList(t *testing.T) {
	t.Parallel()
	source := change(t, fixture(t, "api"), "  paths:\n    - path: api/more\n      response:\n        type: json\n", "  paths: {path: api/more, response: {type: json}}\n")
	d, err := Read([]byte(source))
	if err != nil || d.Search.Answer != AnswerJSON || len(d.Search.Paths) != 2 || d.Search.Fields[0].Block.Selector.JSON == nil {
		t.Fatalf("%+v, %v", d, err)
	}
}

// SD-2: YAML 1.2 allows "\\/" in a text with double quotation marks, and only there. In
// every other kind of text the backslash is a part of the value.
func TestSD2EscapedSlash(t *testing.T) {
	t.Parallel()
	pages := fixture(t, "pages")
	for after, want := range map[string]string{
		`description: "a\/b \" \\\/"`:           `a/b " \/`,
		`description: "a\\/b\/c"`:               `a\/b/c`,
		`description: "a\/b" # "x"`:             `a/b`,
		"description: \"a\\/b\n    c\\/d\"":     `a/b c/d`,
		`description: 'a\/b'`:                   `a\/b`,
		`description: 'a "b\/c"'`:               `a "b\/c"`,
		`description: a\/b`:                     `a\/b`,
		`description: prefix "a\/b"`:            `prefix "a\/b"`,
		`description: prefix "a\\/b\\\/c"`:      `prefix "a\\/b\\\/c"`,
		"description: |-\n    \"a\\/b\"":        `"a\/b"`,
		"description: >-\n    x\n    \"a\\/b\"": `x "a\/b"`,
	} {
		d, err := Read([]byte(change(t, pages, `description: "A site with web pages"`, after)))
		if err != nil || d.Description != want {
			t.Errorf("%s: %+v, %v", after, d, err)
		}
	}
}

// SD-2: the character that stands for an escaped slash while Bloom reads a file is not
// for files.
func TestSD2MarkOfASlashIsRefused(t *testing.T) {
	t.Parallel()
	source := change(t, fixture(t, "pages"), "A site with web pages", "A site\ufdef")
	if d, err := Read([]byte(source)); err == nil {
		t.Errorf("accepted: %q", d.Description)
	}
}
