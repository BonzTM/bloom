package definition

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/idna"
)

const (
	// maxNote is in characters. The longest text of the public set has 894.
	maxNote      = 2000
	maxNoteLinks = 20
	maxNoteURL   = 2048
)

// NotePart is a piece of a text for the operator: a plain text, or a link. Host says where
// the link leads, in the letters that no other host looks like.
type NotePart struct{ Text, URL, Host string }

// Note returns the text of a setting that only shows one. The files have HTML in it, from
// which only the words, the lines, and the links to web pages stay. It is nil for a field.
func (s Setting) Note() []NotePart {
	if !strings.HasPrefix(s.Type, "info") || s.Default == "" {
		return nil
	}
	page, err := html.Parse(strings.NewReader(s.Default))
	if err != nil {
		return nil
	}
	writer := noteWriter{left: maxNote}
	writer.node(page)
	return writer.parts
}

type noteWriter struct {
	parts []NotePart
	// space and line are wanted before the next word.
	space, line bool
	left, links int
}

func (w *noteWriter) node(node *html.Node) {
	switch {
	case node.Type == html.TextNode:
		w.text(node.Data)
		return
	case slices.Contains([]atom.Atom{atom.Script, atom.Style, atom.Iframe, atom.Template}, node.DataAtom):
		return
	case node.DataAtom == atom.A && w.link(node):
		return
	}
	block := slices.Contains([]atom.Atom{atom.Br, atom.P, atom.Div, atom.Ol, atom.Ul, atom.Li}, node.DataAtom)
	w.line = w.line || block
	if node.DataAtom == atom.Li {
		w.text(pointOf(node))
		w.space = true
	}
	for child := range node.ChildNodes() {
		w.node(child)
	}
	w.line = w.line || block
}

// pointOf is the number of a step, or a dash.
func pointOf(item *html.Node) string {
	if item.Parent == nil || item.Parent.DataAtom != atom.Ol {
		return "-"
	}
	number := 1
	for before := item.PrevSibling; before != nil; before = before.PrevSibling {
		if before.DataAtom == atom.Li {
			number++
		}
	}
	return strconv.Itoa(number) + "."
}

func (w *noteWriter) text(text string) {
	words := strings.Fields(text)
	if len(words) == 0 {
		w.space = w.space || text != ""
		return
	}
	w.space = w.space || strings.TrimLeft(text, " \t\r\n") != text
	w.write(NotePart{Text: strings.Join(words, " ")})
	w.space = strings.TrimRight(text, " \t\r\n") != text
}

// link writes an address of a web page. It returns false for every other one, whose words
// stay as a text. An address with a user in it only hides its host.
func (w *noteWriter) link(node *html.Node) bool {
	index := slices.IndexFunc(node.Attr, func(attribute html.Attribute) bool { return attribute.Key == "href" })
	if index < 0 || w.links == maxNoteLinks || len(node.Attr[index].Val) > maxNoteURL {
		return false
	}
	address, err := url.Parse(strings.TrimSpace(node.Attr[index].Val))
	if err != nil || address.Scheme != "https" && address.Scheme != "http" || address.Hostname() == "" || address.User != nil {
		return false
	}
	host, err := idna.Lookup.ToASCII(address.Hostname())
	if err != nil {
		return false
	}
	address.Host = strings.Replace(address.Host, address.Hostname(), host, 1)
	inner := noteWriter{left: w.left}
	for child := range node.ChildNodes() {
		inner.node(child)
	}
	var words []string
	for _, part := range inner.parts {
		words = append(words, strings.Fields(part.Text)...)
	}
	text := strings.Join(words, " ")
	if text == "" {
		text = host
	}
	w.links++
	w.write(NotePart{Text: text, URL: address.String(), Host: host})
	return true
}

// write joins neighboring texts, and ends the note at its longest length.
func (w *noteWriter) write(part NotePart) {
	if w.left == 0 {
		return
	}
	before := ""
	switch {
	case len(w.parts) == 0:
	case w.line:
		before = "\n"
	case w.space:
		before = " "
	}
	w.line, w.space = false, false
	letters := []rune(before + part.Text)
	switch {
	case len(letters) > w.left:
		w.join(string(letters[:w.left]) + "…")
		w.left = 0
		return
	case part.URL == "":
		w.join(before + part.Text)
	default:
		w.join(before)
		w.parts = append(w.parts, part)
	}
	w.left -= len(letters)
}

func (w *noteWriter) join(text string) {
	if last := len(w.parts) - 1; last >= 0 && w.parts[last].URL == "" {
		w.parts[last].Text += text
	} else if text != "" {
		w.parts = append(w.parts, NotePart{Text: text})
	}
}
