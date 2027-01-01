package definition

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"golang.org/x/net/html"
)

const maxXMLLevels = 100

// parseXML turns an XML answer in UTF-8 into the tree that selectors search. CSS has no
// capital letters in names, and the library changes those of a selector to small ones.
// So this tree has small letters too: pubDate in a file finds <pubDate> in an answer.
// A prefix such as torznab: is left out.
func parseXML(data []byte) (*html.Node, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Entity = xml.HTMLEntity
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	document := &html.Node{Type: html.DocumentNode}
	for parent, level := document, 0; ; {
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
				return nil, errors.New("the answer has too many levels")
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
