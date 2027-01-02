package definition

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func noteOf(text string) string {
	var all strings.Builder
	for _, part := range (Setting{Type: "info", Default: text}).Note() {
		if part.URL == "" {
			all.WriteString(part.Text)
			continue
		}
		fmt.Fprintf(&all, "[%s|%s|%s]", part.Text, part.Host, part.URL)
	}
	return all.String()
}

// The texts for the operator come from outside, and most have HTML in them.
func TestNoteIsTextWithLinks(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ text, want string }{
		"a plain text":             {"Find your key in  the\nprofile & settings.", "Find your key in the profile & settings."},
		"a list with steps":        {"To get it:<ol><li>Open <b>Settings</b></li><li>Copy the key</li></ol>Then save.", "To get it:\n1. Open Settings\n2. Copy the key\nThen save."},
		"points and breaks":        {"One<br>two<ul><li>a</li><li>b</li></ul>", "One\ntwo\n- a\n- b"},
		"a link":                   {`See <a href="https://site.test/help?a=1">the help</a>.`, "See [the help|site.test|https://site.test/help?a=1]."},
		"a link without a text":    {`<a href="https://site.test/"><img src="x"></a>`, "[site.test|site.test|https://site.test/]"},
		"a host in other letters":  {`<a href="https://sіte.test/">site.test</a>`, "[site.test|xn--ste-jhd.test|https://xn--ste-jhd.test/]"},
		"a script":                 {`Hi<script>alert(1)</script><style>p{}</style> there<iframe src="https://x.test"></iframe>`, "Hi there"},
		"other schemes":            {`<a href="javascript:alert(1)">a</a> <a href="data:text/html,x">b</a> <a href="/login">c</a> <a href="//x.test">d</a>`, "a b c d"},
		"a name that hides a host": {`<a href="https://site.test@evil.test/">site.test</a>`, "site.test"},
		"tags that are text":       {"a &lt;b&gt; c", "a <b> c"},
		"nothing":                  {" <br> ", ""},
	} {
		if got := noteOf(test.text); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
	if parts := (Setting{Type: "text", Default: "<b>x</b>"}).Note(); parts != nil {
		t.Errorf("a field has a note: %v", parts)
	}
	long := (Setting{Type: "info", Default: strings.Repeat("ä ", 5000)}).Note()
	if text := long[0].Text; len(long) != 1 || len([]rune(text)) != maxNote+1 || !strings.HasSuffix(text, "…") {
		t.Errorf("a long text has %d parts and %d characters", len(long), len([]rune(text)))
	}
	links := (Setting{Type: "info", Default: strings.Repeat(`<a href="https://site.test/">a</a> `, 50)}).Note()
	linked := len(slices.DeleteFunc(links, func(part NotePart) bool { return part.URL == "" }))
	if linked != maxNoteLinks {
		t.Errorf("%d links, want %d", linked, maxNoteLinks)
	}
}
