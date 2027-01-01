package newznab

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/htmlindex"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

var declaredEncoding = regexp.MustCompile(`^\s*<\?xml[^>]*\sencoding\s*=\s*["']([A-Za-z0-9._-]+)["']`)

const (
	commentStart = "<!--"
	sectionStart = "<![CDATA["
)

// toUTF8 changes the encoding that the document declares. It leaves UTF-8 alone,
// so that a broken character fails its own result only.
func toUTF8(document []byte) ([]byte, error) {
	document = bytes.TrimPrefix(document, []byte("\xef\xbb\xbf"))
	declared := declaredEncoding.FindSubmatch(document)
	if declared == nil || strings.EqualFold(string(declared[1]), "utf-8") {
		return document, nil
	}
	encoding, err := htmlindex.Get(string(declared[1]))
	if err != nil {
		return nil, err
	}
	return encoding.NewDecoder().Bytes(document)
}

// newDecoder reads a document that is already in UTF-8. It knows the names of HTML
// characters. It never expands an entity that the document declares.
func newDecoder(document []byte) *xml.Decoder {
	decoder := xml.NewDecoder(bytes.NewReader(document))
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	decoder.Entity = xml.HTMLEntity
	return decoder
}

// firstElement is what the document says it is.
func firstElement(document []byte) (xml.StartElement, bool) {
	decoder := newDecoder(document)
	for {
		token, err := decoder.Token()
		if err != nil {
			return xml.StartElement{}, false
		}
		if start, ok := token.(xml.StartElement); ok {
			return start, true
		}
	}
}

func rootOf(document []byte) string {
	root, _ := firstElement(document)
	return root.Name.Local
}

// errorCode reads <error code="100" description="..."/>. The description is not
// used, because it can repeat the key. The answer can be a large file, so only its
// beginning is read.
func errorCode(answer []byte) (int, bool) {
	document, err := toUTF8(answer[:min(len(answer), maxErrorBytes)])
	if err != nil {
		return 0, false
	}
	root, ok := firstElement(document)
	if !ok || root.Name.Local != "error" {
		return 0, false
	}
	for _, attribute := range root.Attr {
		if attribute.Name.Local == "code" {
			if code, err := strconv.Atoi(attribute.Value); err == nil {
				return code, true
			}
		}
	}
	return 0, true
}

type mode struct {
	Available  string `xml:"available,attr"`
	Parameters string `xml:"supportedParams,attr"`
}

type capabilities struct {
	XMLName    xml.Name `xml:"caps"`
	Text       *mode    `xml:"searching>search"`
	Series     *mode    `xml:"searching>tv-search"`
	Movie      *mode    `xml:"searching>movie-search"`
	Categories []struct {
		ID int `xml:"id,attr"`
	} `xml:"categories>category"`
}

func parseCapabilities(document []byte) (core.IndexerCapabilities, error) {
	var answer capabilities
	if err := newDecoder(document).Decode(&answer); err != nil {
		return core.IndexerCapabilities{}, err
	}
	result := core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{}}
	for name, offered := range map[core.IndexerSearchMode]*mode{
		core.IndexerSearchText: answer.Text, core.IndexerSearchSeries: answer.Series, core.IndexerSearchMovie: answer.Movie,
	} {
		if offered == nil || !strings.EqualFold(offered.Available, "yes") {
			continue
		}
		// An older site does not list its parameters. All of them know the text.
		result.Modes[name] = []string{"q"}
		if offered.Parameters != "" {
			names := strings.ToLower(strings.ReplaceAll(offered.Parameters, " ", ""))
			result.Modes[name] = strings.Split(names, ",")
		}
	}
	if len(result.Modes) == 0 {
		return core.IndexerCapabilities{}, errors.New("the site offers no search")
	}
	for _, category := range answer.Categories {
		result.Categories = append(result.Categories, category.ID)
	}
	return result, nil
}

type item struct {
	Titles     []string `xml:"title"`
	ID         string   `xml:"guid"`
	Links      []string `xml:"link"`
	Published  string   `xml:"pubDate"`
	Size       string   `xml:"size"`
	Enclosures []struct {
		URL    string `xml:"url,attr"`
		Length string `xml:"length,attr"`
	} `xml:"enclosure"`
	Attributes []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	} `xml:"attr"`
}

// parseFeed reads each item as its own document, so that a broken one cannot hide
// those behind it.
func parseFeed(document []byte, protocol core.IndexerProtocol) core.IndexerResults {
	results := core.IndexerResults{Skipped: map[core.IndexerSkip]int{}}
	for _, source := range splitItems(document) {
		release, skip := parseItem(source, protocol)
		if skip != "" {
			results.Skipped[skip]++
			continue
		}
		results.Releases = append(results.Releases, release)
	}
	return results
}

// splitItems returns the first 100 items. An item without an end stops where the
// next one starts. It reads the document once, whatever is in it.
func splitItems(document []byte) [][]byte {
	var items [][]byte
	start := -1 // of the open item
	for at := 0; len(items) < maxResults; {
		found := bytes.IndexByte(document[at:], '<')
		if found < 0 {
			if start >= 0 {
				items = append(items, document[start:])
			}
			break
		}
		at += found
		tag := document[at:]
		switch {
		case bytes.HasPrefix(tag, []byte(commentStart)):
			at += textLength(tag, commentStart, "-->")
		case bytes.HasPrefix(tag, []byte(sectionStart)):
			at += textLength(tag, sectionStart, "]]>")
		case isTag(tag, "</item"):
			if start >= 0 {
				items = append(items, document[start:at+bytes.IndexByte(tag, '>')+1])
			}
			start = -1
		case isTag(tag, "<item"):
			if start >= 0 {
				items = append(items, document[start:at])
			}
			start = at
		}
		at++
	}
	return items
}

// isTag reports whether text starts with this tag and not with a longer name.
func isTag(text []byte, tag string) bool {
	return len(text) > len(tag) && string(text[:len(tag)]) == tag && strings.IndexByte(" \t\r\n/>", text[len(tag)]) >= 0
}

// textLength is how long a comment or CDATA section is. It is 0 when the next one
// opens before this one ends: then the end is missing, and what follows is read as
// usual, so that it is not lost.
func textLength(text []byte, opening, closing string) int {
	inside := text[len(opening):]
	if next := bytes.Index(inside, []byte(opening)); next >= 0 {
		inside = inside[:next]
	}
	length := bytes.Index(inside, []byte(closing))
	if length < 0 {
		return 0
	}
	return len(opening) + length
}

func parseItem(source []byte, protocol core.IndexerProtocol) (core.IndexerRelease, core.IndexerSkip) {
	var found item
	if len(source) > maxItemBytes {
		return core.IndexerRelease{}, core.IndexerSkipUnreadable
	}
	if err := newDecoder(source).Decode(&found); err != nil {
		return core.IndexerRelease{}, core.IndexerSkipUnreadable
	}
	title := firstText(found.Titles...)
	if title == "" {
		return core.IndexerRelease{}, core.IndexerSkipTitle
	}
	link := found.link(protocol)
	if link == "" {
		return core.IndexerRelease{}, core.IndexerSkipLink
	}
	size, ok := found.size()
	if !ok {
		return core.IndexerRelease{}, core.IndexerSkipSize
	}
	release := core.IndexerRelease{
		Title: title, ID: core.SecretText(strings.TrimSpace(found.ID)), Link: core.SecretText(link), Size: size,
		Categories: found.categories(), Seeders: found.count("seeders"), Peers: found.count("peers"),
	}
	if published, err := mail.ParseDate(strings.TrimSpace(found.Published)); err == nil {
		release.PublishedAt = published.UTC()
	}
	return release, ""
}

func firstText(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

// link prefers the enclosure, because <link> can be a page about the release.
func (i item) link(protocol core.IndexerProtocol) string {
	candidates := make([]string, 0, len(i.Enclosures)+len(i.Links)+1)
	for _, enclosure := range i.Enclosures {
		candidates = append(candidates, enclosure.URL)
	}
	candidates = append(append(candidates, i.Links...), i.attribute("magneturl"))
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if outbound.IsMagnet(candidate) {
			if protocol == core.IndexerTorznab {
				return candidate
			}
			continue
		}
		address, err := url.Parse(candidate)
		if err == nil && address.Host != "" && (address.Scheme == "http" || address.Scheme == "https") {
			return candidate
		}
	}
	return ""
}

// size uses the first place that has one. No size at all is 0 and not an error.
func (i item) size() (int64, bool) {
	places := make([]string, 0, len(i.Enclosures)+2)
	places = append(places, i.attribute("size"), i.Size)
	for _, enclosure := range i.Enclosures {
		places = append(places, enclosure.Length)
	}
	text := firstText(places...)
	if text == "" {
		return 0, true
	}
	size, err := strconv.ParseInt(text, 10, 64)
	return size, err == nil && size >= 0
}

func (i item) attribute(name string) string {
	for _, attribute := range i.Attributes {
		if strings.EqualFold(attribute.Name, name) {
			return attribute.Value
		}
	}
	return ""
}

func (i item) count(name string) *int {
	count, err := strconv.Atoi(i.attribute(name))
	if err != nil || count < 0 {
		return nil
	}
	return &count
}

func (i item) categories() []int {
	var result []int
	for _, attribute := range i.Attributes {
		category, err := strconv.Atoi(attribute.Value)
		if strings.EqualFold(attribute.Name, "category") && err == nil && !slices.Contains(result, category) {
			result = append(result, category)
		}
	}
	return result
}
