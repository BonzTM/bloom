package definition

import (
	"bytes"
	"slices"
	"strings"
)

// The parser opens an element such as <b> again in each later part of a page until it is
// closed. So a page of 28 KB can become a million elements, and nothing can stop the parser
// within a part. countParts finds this out before, from the bytes alone.

var (
	// reopening are the elements for which the parser does that.
	reopening = []string{"a", "b", "big", "code", "em", "font", "i", "nobr", "s", "small", "strike", "strong", "tt", "u"}
	// once are those of them of which only one is open at a time.
	once = []string{"a", "nobr"}
	// inline can stand in one of these without a change for it.
	inline = []string{"span", "img", "br"}
)

// maxSameOpen is how many equal elements the parser opens again.
const maxSameOpen = 3

// partCounter follows the elements that can open again. It only believes that one is closed
// when nothing but text and inline elements stand before its end.
type partCounter struct {
	// nested are the elements whose end can still come, the innermost last.
	nested []openTag
	// left counts the elements that stay open, by their text in the page.
	left map[string]int
	open int
}

type openTag struct{ name, text string }

// countParts returns about how many elements and texts the parser makes of a page, or more.
// It stops above the limit.
func countParts(page []byte, limit int) int {
	counter := partCounter{left: map[string]int{}}
	parts, end := 0, 0
	for parts <= limit {
		next := bytes.IndexByte(page[end:], '<')
		if next != 0 && end < len(page) {
			parts += 1 + counter.open // the text before the tag
		}
		if next < 0 {
			break
		}
		start := end + next
		length := max(plainTagLength(page[start:]), 1)
		if counter.tag(page[start:], length) {
			parts += 1 + counter.open
		}
		end = start + length
	}
	return parts
}

// tag takes the next tag and reports whether it can make an element. Its length is 1 when
// its end is not clear.
func (c *partCounter) tag(rest []byte, length int) bool {
	name := tagName(rest)
	if name == "" {
		c.leaveAll()
		return true // a comment, or a sign in a text
	}
	opensAgain := slices.Contains(reopening, name)
	switch isEnd := rest[1] == '/'; {
	case length == 1:
		c.leaveAll()
		if opensAgain && !isEnd {
			c.leave(openTag{name: name})
		}
		return true
	case isEnd:
		if last := len(c.nested) - 1; last >= 0 && c.nested[last].name == name {
			c.nested = c.nested[:last]
			if opensAgain {
				c.open--
			}
			return false
		}
		c.leaveAll()
		return opensAgain || name == "p" || name == "br"
	case name == "img" || name == "br":
		return true
	case opensAgain || slices.Contains(inline, name):
		c.nested = append(c.nested, openTag{name, string(rest[:length])})
		if opensAgain {
			c.open++
		}
		return true
	default:
		c.leaveAll()
		return true
	}
}

// leaveAll gives up on the ends of the nested elements.
func (c *partCounter) leaveAll() {
	for _, tag := range c.nested {
		if slices.Contains(reopening, tag.name) {
			c.open--
			c.leave(tag)
		}
	}
	c.nested = c.nested[:0]
}

// leave counts an element that stays open. One without a text is never equal to another.
func (c *partCounter) leave(tag openTag) {
	most := maxSameOpen
	if slices.Contains(once, tag.name) {
		tag.text, most = tag.name, 1
	}
	if tag.text == "" {
		c.open++
		return
	}
	if c.left[tag.text] < most {
		c.left[tag.text]++
		c.open++
	}
}

// The functions below read a tag by hand. An expression does the same, but needs forty times as
// long for a page of 10 MB, and much memory in a build with the race detector.

const maxTagName = 32

// tagName is the name of the tag that begins here, in small letters, or empty for none. A name
// that is too long is none that matters.
func tagName(rest []byte) string {
	start := 1
	if len(rest) > 1 && rest[1] == '/' {
		start = 2
	}
	end := start
	for end < len(rest) && end < maxTagName && !isSpace(rest[end]) && rest[end] != '/' && rest[end] != '>' && rest[end] != '<' {
		end++
	}
	if end == start || !isLetter(rest[start]) {
		return ""
	}
	return strings.ToLower(string(rest[start:end]))
}

// plainTagLength is the length of a tag that has the same end for every reader, wherever it
// stands, or 0. Such a tag has only attributes of the form name, name=value, and name="value",
// and no < or > in them.
func plainTagLength(tag []byte) int {
	at, isEnd := 1, len(tag) > 1 && tag[1] == '/'
	if isEnd {
		at = 2
	}
	if at >= len(tag) || !isLetter(tag[at]) {
		return 0
	}
	for at < len(tag) && (isLetter(tag[at]) || tag[at] >= '0' && tag[at] <= '9') {
		at++
	}
	for {
		next := skipSpace(tag, at)
		hadSpace := next > at
		if at = next; at >= len(tag) {
			return 0
		}
		if tag[at] == '/' && !isEnd {
			at++
		}
		switch {
		case at < len(tag) && tag[at] == '>':
			return at + 1
		case isEnd || !hadSpace || tag[at-1] == '/':
			return 0
		}
		if at = skipAttribute(tag, at); at == 0 {
			return 0
		}
	}
}

// skipAttribute returns where the attribute ends, or 0 when it is not plain.
func skipAttribute(tag []byte, at int) int {
	start := at
	for at < len(tag) && !isSpace(tag[at]) && strings.IndexByte(`"'<>/=`, tag[at]) < 0 {
		at++
	}
	if at == start || at >= len(tag) {
		return 0
	}
	if tag[at] != '=' {
		return at
	}
	if at++; at >= len(tag) {
		return 0
	}
	if quote := tag[at]; quote == '"' || quote == '\'' {
		for at++; at < len(tag) && tag[at] != quote; at++ {
			if tag[at] == '<' || tag[at] == '>' {
				return 0
			}
		}
		if at >= len(tag) {
			return 0
		}
		return at + 1
	}
	start = at
	for at < len(tag) && !isSpace(tag[at]) && strings.IndexByte("\"'<>=`", tag[at]) < 0 {
		at++
	}
	if at == start {
		return 0
	}
	return at
}

func skipSpace(text []byte, at int) int {
	for at < len(text) && isSpace(text[at]) {
		at++
	}
	return at
}

func isSpace(sign byte) bool {
	return sign == ' ' || sign == '\t' || sign == '\n' || sign == '\f' || sign == '\r'
}

func isLetter(sign byte) bool { return sign|0x20 >= 'a' && sign|0x20 <= 'z' }
