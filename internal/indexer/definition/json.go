package definition

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/andybalholm/cascadia"
)

const (
	maxJSONLevels = 100
	// maxParts limits the values of an answer. Each takes some 200 bytes of memory,
	// however short it is in the answer. 1,000 results of a real site have 50,000.
	maxParts = 100_000
	// partsBetweenLooks is how often the parsers look at the time.
	partsBetweenLooks = 1000
)

var (
	errNotJSON       = errors.New("the answer is not valid JSON")
	errTooManyLevels = errors.New("the answer has too many levels")
	errTooManyParts  = errors.New("the answer has too many parts")
)

// jsonParent is a list or an object that is not closed yet.
type jsonParent struct {
	object map[string]any
	list   []any
	key    string
	hasKey bool
}

func (p *jsonParent) value() any {
	if p.object != nil {
		return p.object
	}
	return p.list
}

// parseJSON builds the values one by one, because the library cannot stop when it builds
// all of them. Numbers stay as the site wrote them.
func parseJSON(ctx context.Context, data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var root any
	var open []*jsonParent
	for parts := 0; ; parts++ {
		if parts > maxParts {
			return nil, errTooManyParts
		}
		if parts%partsBetweenLooks == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) && parts > 0 && len(open) == 0 {
			return root, nil
		}
		if err != nil || parts > 0 && len(open) == 0 {
			return nil, errNotJSON // Also when something follows after the end.
		}
		switch token {
		case json.Delim('['):
			open = append(open, &jsonParent{list: []any{}})
		case json.Delim('{'):
			open = append(open, &jsonParent{object: map[string]any{}})
		case json.Delim(']'), json.Delim('}'):
			closed := open[len(open)-1].value()
			if open = open[:len(open)-1]; len(open) == 0 {
				root = closed
				continue
			}
			open[len(open)-1].add(closed)
		default:
			if len(open) == 0 {
				root = token
				continue
			}
			open[len(open)-1].add(token)
		}
		if len(open) > maxJSONLevels {
			return nil, errTooManyLevels
		}
	}
}

// add takes the next token inside of a list or an object, where every other one is a name.
func (p *jsonParent) add(value any) {
	switch {
	case p.object == nil:
		p.list = append(p.list, value)
	case p.hasKey:
		p.object[p.key], p.hasKey = value, false
	default:
		p.key, p.hasKey = value.(string) // The library refuses every other name.
	}
}

// jsonElement is a value with the places where a selector can start: the whole answer, and
// the row, which has the value in it when Rows.Attribute names a part.
type jsonElement struct{ value, row, root any }

func (e jsonElement) at(value any) jsonElement {
	return jsonElement{value: value, row: e.row, root: e.root}
}

func (e jsonElement) find(ctx context.Context, selector Selector) (element, bool, error) {
	value, found := e.follow(ctx, selector.JSON)
	return e.at(value), found, ctx.Err()
}

// follow walks a path. A condition keeps the fitting entries of a list, and another value
// only when it fits itself. At the end of its time it finds nothing, and the callers look at
// the time then.
func (e jsonElement) follow(ctx context.Context, path *JSONPath) (any, bool) {
	value := e.value
	switch {
	case path.FromRoot:
		value = e.root
	case path.FromRow:
		value = e.row
	}
	for _, step := range path.Steps {
		found := false
		switch {
		case step.Condition != nil:
			value, found = e.filter(ctx, value, step.Condition)
		case step.Index != nil:
			if list, ok := value.([]any); ok && *step.Index < len(list) {
				value, found = list[*step.Index], true
			}
		default:
			if object, ok := value.(map[string]any); ok {
				value, found = object[step.Name]
			}
		}
		if !found {
			return nil, false
		}
	}
	return value, true
}

func (e jsonElement) filter(ctx context.Context, value any, condition *JSONCondition) (any, bool) {
	list, isList := value.([]any)
	if !isList {
		return value, e.at(value).fulfils(ctx, condition)
	}
	kept := []any{}
	for _, entry := range list {
		if ctx.Err() != nil {
			return nil, false
		}
		if e.at(entry).fulfils(ctx, condition) {
			kept = append(kept, entry)
		}
	}
	return kept, true
}

// fulfils tests one value. A path that leads to null, or to a list of which a condition
// keeps nothing, leads nowhere.
func (e jsonElement) fulfils(ctx context.Context, condition *JSONCondition) bool {
	if condition.Kind == "contains" {
		return strings.Contains(jsonText(e.value), condition.Text)
	}
	value, found := e.follow(ctx, condition.Path)
	if list, isList := value.([]any); isList && len(list) == 0 {
		found = false
	}
	return (found && value != nil) == (condition.Kind == "has")
}

func (e jsonElement) text(string, cascadia.Matcher) (string, bool) {
	return jsonText(e.value), e.value != nil
}

// holds is for selectors of XML. A case in JSON is the text of the value.
func (e jsonElement) holds(context.Context, Selector) (bool, error) { return false, nil }

// isoDate is how most sites write a date in JSON.
var isoDate = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(Z|[+-]\d\d:?\d\d)?$`)

// jsonText writes a value as the files expect it: True and False, 1 for 1.0, and a date as
// 12/31/2026 23:59:59 in UTC. docs/research has the source of the last one.
func jsonText(value any) string {
	switch value := value.(type) {
	case string:
		return jsonDate(value)
	case json.Number:
		if number, err := value.Float64(); err == nil && strings.ContainsAny(value.String(), ".eE") {
			return strconv.FormatFloat(number, 'f', -1, 64)
		}
		return value.String()
	case bool:
		if value {
			return "True"
		}
		return "False"
	case []any:
		texts := make([]string, 0, len(value))
		for _, entry := range value {
			texts = append(texts, jsonText(entry))
		}
		return strings.Join(texts, ", ")
	default: // null, or an object, which is no text
		return ""
	}
}

func jsonDate(text string) string {
	zone := isoDate.FindStringSubmatch(text)
	if zone == nil {
		return text
	}
	form := "2006-01-02T15:04:05"
	switch {
	case strings.Contains(zone[1], ":") || zone[1] == "Z":
		form += "Z07:00"
	case zone[1] != "":
		form += "Z0700"
	}
	date, err := time.Parse(form, text)
	if err != nil {
		return text
	}
	return date.UTC().Format("01/02/2006 15:04:05")
}

// rows returns the results with the part that has their values. A result without that part
// is broken, and nil stands for it.
func (e jsonElement) rows(ctx context.Context, selector Selector, rows Rows) ([]element, error) {
	value, _ := e.follow(ctx, selector.JSON)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	list, isList := value.([]any)
	if !isList {
		return nil, errNoRows
	}
	var found []element
	for _, row := range list {
		one := jsonElement{value: row, row: row, root: e.root}
		object, isObject := row.(map[string]any)
		if rows.Attribute == "" {
			found = append(found, one)
			continue
		}
		part := object[rows.Attribute]
		if part == nil {
			if !rows.MissingAttributeIsNoRows || !isObject {
				found = append(found, nil)
			}
			continue
		}
		parts, isList := part.([]any)
		if !rows.Multiple || !isList {
			parts = []any{part}
		}
		for _, each := range parts {
			found = append(found, one.at(each))
		}
	}
	return found, nil
}
