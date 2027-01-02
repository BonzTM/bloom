package definition

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

const maxXMLLevels = 100

// parseXML turns an XML answer in UTF-8 into the tree that selectors search. CSS has no
// capital letters in names, and the library changes those of a selector to small ones.
// So this tree has small letters too: pubDate in a file finds <pubDate> in an answer.
// A prefix such as torznab: is left out.
func parseXML(ctx context.Context, data []byte) (*html.Node, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Entity = xml.HTMLEntity
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	document := &html.Node{Type: html.DocumentNode}
	for parent, level, parts := document, 0, 0; ; parts++ {
		if parts > maxParts {
			return nil, errTooManyParts
		}
		if parts%partsBetweenLooks == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) && document.FirstChild != nil {
			return document, nil
		}
		if err != nil {
			return nil, errors.New("the answer is not valid XML")
		}
		switch token := token.(type) {
		case xml.StartElement:
			element := &html.Node{Type: html.ElementNode, Data: strings.ToLower(token.Name.Local)}
			for _, attribute := range token.Attr {
				element.Attr = append(element.Attr, html.Attribute{Key: strings.ToLower(attribute.Name.Local), Val: attribute.Value})
			}
			parent.AppendChild(element)
			if level++; level > maxXMLLevels {
				return nil, errTooManyLevels
			}
			parent = element
		case xml.EndElement:
			parent, level = parent.Parent, level-1
		case xml.CharData:
			if parent != document {
				parent.AppendChild(&html.Node{Type: html.TextNode, Data: string(token)})
			}
		}
	}
}

// xmlElement is an element of parseXML.
type xmlElement struct{ node *html.Node }

// find returns the element itself when it fits: the row of a site can be the link.
func (e xmlElement) find(ctx context.Context, selector Selector) (element, bool, error) {
	if e.node.Type == html.ElementNode && selector.CSS.Match(e.node) {
		return e, true, nil
	}
	nodes, err := matchesBelow(ctx, e.node, selector.CSS, 1)
	if err != nil || len(nodes) == 0 {
		return nil, false, err
	}
	return xmlElement{nodes[0]}, true, nil
}

// matchesBelow finds elements below a node, and not the node itself. It can stop at each
// of them, which the library cannot.
func matchesBelow(ctx context.Context, node *html.Node, selector cascadia.Matcher, most int) ([]*html.Node, error) {
	var found []*html.Node
	for below := range node.Descendants() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if below.Type == html.ElementNode && selector.Match(below) {
			if found = append(found, below); len(found) == most {
				break
			}
		}
	}
	return found, nil
}

func (e xmlElement) text(attribute string, remove cascadia.Matcher) (string, bool) {
	if attribute != "" {
		for _, known := range e.node.Attr {
			if known.Key == strings.ToLower(attribute) {
				return known.Val, true
			}
		}
		return "", false
	}
	var text strings.Builder
	writeText(&text, e.node, remove)
	return text.String(), true
}

// writeText leaves the document as it is, because other fields read it too. parseXML limits
// how deep it can go.
func writeText(text *strings.Builder, node *html.Node, remove cascadia.Matcher) {
	for child := range node.ChildNodes() {
		switch {
		case child.Type == html.TextNode:
			text.WriteString(child.Data)
		case remove == nil || !remove.Match(child):
			writeText(text, child, remove)
		}
	}
}

func (e xmlElement) holds(ctx context.Context, selector Selector) (bool, error) {
	if selector.CSS.Match(e.node) {
		return true, nil
	}
	found, err := matchesBelow(ctx, e.node, selector.CSS, 1)
	return len(found) > 0, err
}

// rows returns nothing for a feed without items. Another document has no results, and
// says something else.
func (e xmlElement) rows(ctx context.Context, selector Selector) ([]element, error) {
	nodes, err := matchesBelow(ctx, e.node, selector.CSS, maxParts)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 && cascadia.Query(e.node, feedRoot) == nil {
		return nil, errNoRows
	}
	rows := make([]element, 0, len(nodes))
	for _, node := range nodes {
		rows = append(rows, xmlElement{node})
	}
	return rows, nil
}

// feedRoot is what every feed of the public files has.
var feedRoot = cascadia.MustCompile("channel")
