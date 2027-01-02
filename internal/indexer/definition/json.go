package definition

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxJSONLevels = 100
	// maxParts limits the values of an answer. Each takes some 100 bytes of memory,
	// however short it is in the answer. 1,000 results of a real site have 50,000.
	maxParts = 200_000
)

var errNotJSON = errors.New("the answer is not valid JSON")

// parseJSON keeps numbers as the site wrote them.
func parseJSON(data []byte) (any, error) {
	if err := measureJSON(data); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var root any
	if err := decoder.Decode(&root); err != nil || decoder.More() {
		return nil, errNotJSON
	}
	return root, nil
}

// measureJSON counts levels and values before anything is made of them.
func measureJSON(data []byte) error {
	level, parts, inText := 0, 0, false
	for index := 0; index < len(data); index++ {
		switch character := data[index]; {
		case inText && character == '\\':
			index++
		case character == '"':
			inText = !inText
		case inText:
		case character == '[' || character == '{':
			level, parts = level+1, parts+1
		case character == ']' || character == '}':
			level--
		case character == ',':
			parts++
		}
		if level > maxJSONLevels {
			return errors.New("the answer has too many levels")
		}
		if parts > maxParts {
			return errTooManyParts
		}
	}
	return nil
}

var errTooManyParts = errors.New("the answer has too many parts")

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

func (e jsonElement) text(string) (string, bool) { return jsonText(e.value), e.value != nil }

func (e jsonElement) matches(test Case, text string) bool { return test.Match == text }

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

// rows returns the results with the part that has their values.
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
		if rows.Attribute == "" {
			found = append(found, one)
			continue
		}
		object, isObject := row.(map[string]any)
		part := object[rows.Attribute]
		if !isObject || part == nil {
			if rows.MissingAttributeIsNoRows {
				continue
			}
			return nil, errNoRows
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
