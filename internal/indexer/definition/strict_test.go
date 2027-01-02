package definition

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// SD-6: a directive can give each tag of a file a long beginning, so a small file took
// 287 MiB. It is refused before the library reads the text. Not parallel, because it
// counts memory. The control has the same size without a directive.
func TestSD6DirectivesAreRefusedBeforeReading(t *testing.T) {
	pages := fixture(t, "pages")
	tagged := "%TAG !e! tag:example.test," + strings.Repeat("x", 9000) + "\n---\n" + pages + "replaces2: [" + strings.Repeat("!e!a b, ", 18_000) + "]\n"
	plain := pages + "replaces2: [" + strings.Repeat("aaaa b, ", 18_000) + "]\n"
	measure := func(source string) (uint64, error) {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Read([]byte(source))
		runtime.ReadMemStats(&after)
		return (after.TotalAlloc - before.TotalAlloc) >> 20, err
	}
	made, err := measure(tagged)
	if err == nil || !strings.Contains(err.Error(), "directive") || made > 1 {
		t.Errorf("with a directive: %v after %d MiB", err, made)
	}
	if made, err := measure(plain); err == nil || !strings.Contains(err.Error(), `unknown instruction "replaces2"`) || made > 40 {
		t.Errorf("control: %v after %d MiB", err, made)
	}
	for name, start := range map[string]string{
		"version": "%YAML 1.1\n---\n", "after a mark": "\ufeff%YAML 1.1\n---\n", "after a comment": "# x\r%YAML 1.1\r---\r", "after another line end": "# x\u2028%YAML 1.1\n---\n",
	} {
		if _, err := Read([]byte(start + pages)); err == nil || !strings.Contains(err.Error(), "directive") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Another encoding would hide a directive from this check.
	narrow := []byte("%YAML 1.1\n---\n" + pages)
	wide := append(make([]byte, 0, 2+2*len(narrow)), 0xff, 0xfe)
	for _, letter := range narrow {
		wide = append(wide, letter, 0)
	}
	if _, err := Read(wide); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Errorf("UTF-16: %v", err)
	}
	if _, err := Read([]byte("\ufeff" + strings.Replace(pages, "Pages", "100%", 1))); err != nil {
		t.Errorf("control: a mark at the start, and a sign inside a line: %v", err)
	}
}

// SD-2: a tag, a merge key, or an empty value would change or lose something in silence.
func TestSD2TagsAndMergeKeysAreRefused(t *testing.T) {
	t.Parallel()
	pages := fixture(t, "pages")
	for before, afters := range map[string][]string{
		"name: Pages": {
			"name: !unknown Pages", "name: !!binary QXBp", "name: !!str Pages", "name: !!null 'Pages'", "name: !<tag:x.test:a> Pages",
			"name: Pages\nsettings2: !!set {a}", "name:", "name: ~", "name: null",
		},
		"        page: 0":   {"        <<: {page: 0}", "        !!str page: 0", "        page: <<"},
		"    search: [q]":   {"    search: !!seq [q]", "    search: [!x q]"},
		"\nlinks:\n":        {"\nlinks: !mine\n"},
		"      thanks: 1\n": {"      <<: [{thanks: 1}]\n", "      thanks: !!int 1\n"},
	} {
		for _, after := range afters {
			if d, err := Read([]byte(change(t, pages, before, after))); err == nil || d != nil {
				t.Errorf("%q is accepted", after)
			}
		}
	}
	// A single "!" only says that the value is a text, which it is for Bloom anyway.
	for after, want := range map[string]string{"name: '<<'": "<<", "name: ! Pages": "Pages", "name: 'null'": "null"} {
		if d, err := Read([]byte(change(t, pages, "name: Pages", after))); err != nil || d.Name != want {
			t.Errorf("control: %s: %+v, %v", after, d, err)
		}
	}
}

// SD-2: where the format has a list of words, another word is refused, in each branch of
// a template too. Each control changes the same place to another right word.
func TestSD2WordsOfTheFormat(t *testing.T) {
	t.Parallel()
	pages := fixture(t, "pages")
	for _, row := range []struct {
		name, before, good, bad string
	}{
		{"method of a path", "      method: post\n      categories", "      method: GET\n      categories", "      method: nonsense\n      categories"},
		{"method in a branch", "      method: post\n      categories", "      method: \"{{ if .Keywords }}post{{ else }}get{{ end }}\"\n      categories", "      method: \"{{ if .Keywords }}post{{ else }}put{{ end }}\"\n      categories"},
		{"method from a value", "      method: post\n      categories", "      method: get\n      categories", "      method: \"{{ .Config.sort }}\"\n      categories"},
		{"method of a login", "method: form", "method: form", "method: oneurl"},
		{"type of a setting", "type: checkbox", "type: info", "type: multi-select"},
		{"common category", "9: Other", "9: TV/Anime", "9: TV/Cartoons"},
		{"common category in a list", "cat: Movies/HD", "cat: Books/EBook", "cat: movies"},
		{"name of a field", "    size:\n", "    size: {text: 1}\n    _size:\n", "    size: {text: 1}\n    sizes:\n"},
		{"name that a template uses", "    size:\n", "    size: {text: 1}\n    leechers: {text: \"{{ .Result.sizes }}\"}\n    sizes:\n", "    size: {text: 1}\n    leechers: {text: \"{{ .Result.size }}\"}\n    sizes:\n"},
		{"id", "id: pages", "id: pages-2.x", "id: ../pages"},
		{"earlier id", "  - older-pages", "  - older_pages", "  - older pages"},
		{"language", "language: en-US", "language: zh", "language: English"},
		{"certificate", "0123456789012345678901234567890123456789", "abcdef6789012345678901234567890123456789", "0123"},
		{"name of a setting", "name: free\n", "name: free\n", "name: free leech\n"},
		{"name of a header", "    X-Site: [one, two]", "    X_Site: [one]", "    \"X-Site: a\\r\\nB\": [one]"},
		{"options of a list", "    options:\n      4: created\n      7: seeders\n", "    options: {4: created}\n", ""},
		{"options without a list", "    label: Free only\n", "    label: Free\n", "    label: Free\n    options: {1: a}\n"},
		{"fields of a form", "  method: form\n", "  method: form\n", "  method: post\n"},
	} {
		if _, err := Read([]byte(change(t, pages, row.before, row.good))); err != nil {
			t.Errorf("control: %s: %v", row.name, err)
		}
		if _, err := Read([]byte(change(t, pages, row.before, row.bad))); err == nil {
			t.Errorf("%s: another word is accepted", row.name)
		}
	}
	api := fixture(t, "api")
	for method, good := range map[string]bool{"get": true, "post": true, "cookie": true, "form": true, "oneurl": false} {
		if _, err := Read([]byte(change(t, api, "login:\n", "login:\n  method: "+method+"\n"))); (err == nil) != good {
			t.Errorf("login with %s: %v", method, err)
		}
	}
	if _, err := Read([]byte(change(t, pages, "name: Pages", "name: \"a\\q\""))); err == nil || err.Error() != "line 3, file: the file is not valid YAML" {
		t.Errorf("line of broken YAML: %v", err)
	}
	for name, source := range map[string]string{
		"without a title": change(t, pages, "    title:\n      selector: a.title\n    title|append:\n", "    description:\n"),
		"without a file":  change(t, pages, "    download:\n", "    details:\n"),
	} {
		if _, err := Read([]byte(source)); err == nil || !strings.Contains(err.Error(), "is missing") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A reason never repeats a value of the file. It names the line, the place, and the kind
// of the problem. The same secret is at each place that can be wrong.
func TestReasonsShowNoValue(t *testing.T) {
	t.Parallel()
	const secret = "s3cretpass"
	pages, api := fixture(t, "pages"), fixture(t, "api")
	for _, row := range []struct{ source, before, after string }{
		{pages, "https://pages.test/", "https://user:" + secret + "@pages.test/"},
		{pages, "https://pages.test/", "ftp://" + secret},
		{pages, "type: private", "type: " + secret},
		{pages, "encoding: windows-1252", "encoding: " + secret},
		{pages, "requestDelay: 2.5", "requestDelay: " + secret},
		{pages, "optional: true", "optional: " + secret},
		{pages, "after: 1", "after: " + secret},
		{pages, "args: 66", "args: " + secret},
		{pages, "form#login", "form##" + secret},
		{pages, "a.title", "a:" + "matches(" + secret + ")"},
		{pages, "a.title", "a[x=" + secret},
		{pages, "a.title", `"a[x='` + secret + `']]"`},
		{pages, "a.title", strings.Repeat(secret, 500)},
		{pages, "([a-f0-9]{40})", "(" + secret},
		{pages, "args: cat", "args: [" + secret + ", b]"},
		{pages, "{{ .Config.sitelink }} says no", "{{ ." + secret + " }}"},
		{pages, "{{ .Config.sitelink }} says no", "{{ " + secret + " }}"},
		{pages, "{{ .Config.sitelink }} says no", `{{ \"` + secret + `\\\\n\" }}`},
		{pages, "{{ .Config.sitelink }} says no", "{{ if .True }}" + secret},
		{pages, "{{ .Config.sitelink }} says no", "{{ .Config.sitelink " + secret + " }}"},
		{pages, "{{ .DownloadUri.Query.id }}", "{{ .Query." + secret + " }}"},
		{pages, "imdbid]", secret + "]"},
		{pages, "cat: Movies/HD", "cat: " + secret},
		{pages, "method: form", "method: " + secret},
		{pages, "language: en-US", "language: " + secret + " x"},
		{pages, "id: pages", "id: /" + secret},
		{pages, "description: \"A site with web pages\"", "description: \"" + secret + "\\q\""},
		{pages, "description: \"A site with web pages\"", "description: *" + secret},
		{pages, "description: \"A site with web pages\"", "description: " + secret + ": x"},
		{pages, "description: \"A site with web pages\"", "description: !" + secret + " x"},
		{pages, "    img.free: 0", "        \"img..free " + secret + "\": 0"},
		{pages, `    input[name="code"]: `, `    "input[name='` + secret + `' x": `},
		{pages, "description: \"A site with web pages\"", "\"pass word " + secret + "\": x"},
		{pages, "    $raw: \"{{ range .Categories }}", "    \"a " + secret + "\": \"{{ range .Keywords }}"},
		// The names of these are values: what to compare with, and what a site calls its things.
		{api, `        "True": 0`, "        " + secret + `: "{{ .Unknown }}"`},
		{api, `        "False": 1`, "        " + secret + ": 1\n        " + secret + ": 2"},
		{pages, "      4: created\n", "      " + secret + ": [a]\n"},
		{pages, "      4: created\n", "      " + secret + ": a\n      " + secret + ": b\n"},
		{pages, "    9: Other", "    " + secret + ": x"},
		{pages, "    9: Other", "    " + secret + ": TV\n    " + secret + ": TV"},
		{api, "files[0].name", "files[" + secret + "]"},
		{api, "files[0].name", "a:is(" + secret + ")"},
		{api, "files[0].name", secret + " x"},
		{api, "files[0].name", "a)" + secret},
		{api, "files[0].name", "a:contains(" + secret},
	} {
		_, err := Read([]byte(change(t, row.source, row.before, row.after)))
		problem, ok := errors.AsType[*Error](err)
		if !ok {
			t.Errorf("%q is accepted", row.after)
			continue
		}
		if text := fmt.Sprintf("%v %+v %#v", err, *problem, problem); strings.Contains(text, secret) {
			t.Errorf("%q: the reason shows it: %s", row.after, err)
		}
		if problem.Line == 0 || problem.Text == "" {
			t.Errorf("%q: the reason has no line: %s", row.after, err)
		}
	}
}

// SD-2: what the reader understood stays in the typed form.
func TestSD2ParsedSelectorsAndExpressionsAreKept(t *testing.T) {
	t.Parallel()
	d, err := Read([]byte(fixture(t, "pages")))
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range d.Login.Inputs {
		if input.Field == nil || len(input.Field.CSS) != 1 || input.Field.Source.Source != input.Name {
			t.Errorf("input %s: %+v", input.Name, input.Field)
		}
	}
	if field := d.Login.Captcha.Field; field == nil || len(field.CSS) != 1 {
		t.Errorf("captcha: %+v", field)
	}
	if d.Charset == nil || d.Search.Inputs[1].Value.Parts[0].Value.Expression.String() != `[\s]+` {
		t.Errorf("charset %v, term %+v", d.Charset, d.Search.Inputs[1].Value.Parts[0].Value)
	}
	plain, err := Read([]byte(change(t, strings.Replace(fixture(t, "pages"), "  selectors: true\n", "", 1), "encoding: windows-1252", "encoding: UTF-8")))
	if err != nil || plain.Login.Inputs[0].Field != nil || plain.Login.Captcha.Field != nil || plain.Charset != nil {
		t.Errorf("without selectors: %+v, %v", plain, err)
	}
}

// SD-2: a field of a JSON answer names its value in the selector, such as meta.name. An
// attribute there would be lost without a word.
func TestSD2AttributeOfAFieldInJSONIsRefused(t *testing.T) {
	t.Parallel()
	source := change(t, fixture(t, "tracker"), "      selector: meta.genres\n", "      selector: meta\n      attribute: genres\n")
	if _, err := Read([]byte(source)); err == nil || !strings.Contains(err.Error(), "attribute") || !strings.Contains(err.Error(), "search.fields.genre") {
		t.Errorf("error = %v", err)
	}
}
