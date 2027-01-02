package definition

import (
	"bytes"
	"context"
	"errors"

	"golang.org/x/net/html"
)

// maxDeepText limits how much text a page has in how many levels. To look for a text, a
// selector reads all that is below an element, and :has does so for each element below
// another one. Nothing can stop it within one element, so the page must not be able to make
// that long: at the limit, one look takes less than 0.1 seconds. Each text counts with the
// square of its level. 3 MB of text in 15 levels are allowed.
const maxDeepText = 1 << 30

// partText is what an element without a text costs.
const partText = 32

var errTooDeepText = errors.New("the answer has too much text in too many levels")

// parsePage turns a web page in UTF-8 into a tree, as a browser does. It refuses no text,
// not even an empty one, unless that is too much.
func parsePage(ctx context.Context, data []byte) (*html.Node, error) {
	if countParts(data, maxParts) > maxParts {
		return nil, errTooManyParts
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	document, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, errTooManyLevels // The library has no other reason for bytes in memory.
	}
	return document, checkPage(ctx, document)
}

// checkPage walks through the tree without a call for each level.
func checkPage(ctx context.Context, document *html.Node) error {
	parts, text := 0, 0
	for node, level := document, 1; node != nil; {
		if parts++; parts > maxParts {
			return errTooManyParts
		}
		if parts%partsBetweenLooks == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		size := partText
		if node.Type == html.TextNode {
			size += len(node.Data)
		}
		if text += size * level * level; text > maxDeepText {
			return errTooDeepText
		}
		if node.FirstChild != nil {
			node, level = node.FirstChild, level+1
			continue
		}
		for node != nil && node.NextSibling == nil {
			node, level = node.Parent, level-1
		}
		if node != nil {
			node = node.NextSibling
		}
	}
	return nil
}

// pageElement is a whole web page. What is in it is like an element of XML.
type pageElement struct{ xmlElement }

// rows finds the results. A page without them is an empty list, unless the definition knows
// it as a failure.
func (e pageElement) rows(ctx context.Context, selector Selector, after int) ([]element, error) {
	nodes, err := matchesBelow(ctx, e.node, selector.CSS, maxParts)
	if err != nil {
		return nil, err
	}
	rows := make([]element, 0, len(nodes))
	for index := 0; index < len(nodes); index += after + 1 {
		for _, more := range nodes[index+1 : min(index+1+after, len(nodes))] {
			moveChildren(nodes[index], more)
		}
		rows = append(rows, xmlElement{nodes[index]})
	}
	return rows, nil
}

// moveChildren makes one result of two rows.
func moveChildren(to, from *html.Node) {
	for child := from.FirstChild; child != nil; child = from.FirstChild {
		from.RemoveChild(child)
		to.AppendChild(child)
	}
}

// dateAbove reads the nearest date above a group of results. It goes back through the page
// from the row, also into the part of the table before the one that has the row.
func (a *answerReader) dateAbove(ctx context.Context, row element) (string, error) {
	block := a.definition.Search.Rows.DateHeaders
	found, ok := row.(xmlElement)
	if block == nil || block.Selector == nil || !ok {
		return "", nil
	}
	header, err := a.selector(ctx, *block.Selector)
	if err != nil {
		return "", err
	}
	for node := before(found.node); node != nil; node = before(node) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		// The elements around the row come along too. They have dates that are not above it.
		if node.Type != html.ElementNode || !header.CSS.Match(node) {
			continue
		}
		if text, err := a.field(ctx, xmlElement{node}, *block); err != nil || text != "" {
			return text, err
		}
	}
	return "", nil
}

// before is the node that starts right before this one in the page.
func before(node *html.Node) *html.Node {
	if node.PrevSibling == nil {
		return node.Parent
	}
	node = node.PrevSibling
	for node.LastChild != nil {
		node = node.LastChild
	}
	return node
}

// ErrSiteFailed reports that the site says in its page that it could not search.
var ErrSiteFailed = errors.New("the site reports a failure")

// reportsFailure looks for what the definition knows as the message of a failed search.
func (a *answerReader) reportsFailure(ctx context.Context, page pageElement) error {
	found, err := a.matchesRule(ctx, page.node, a.definition.Search.Errors)
	if err == nil && found {
		err = ErrSiteFailed
	}
	return err
}

func (a *answerReader) matchesRule(ctx context.Context, page *html.Node, rules []ErrorRule) (bool, error) {
	for _, rule := range rules {
		selector, err := a.selector(ctx, rule.Selector)
		if err != nil {
			return false, err
		}
		found, err := matchesBelow(ctx, page, selector.CSS, 1)
		if err != nil || len(found) > 0 {
			return len(found) > 0, err
		}
	}
	return false, nil
}
