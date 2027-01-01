package definition

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/andybalholm/cascadia"
)

const (
	maxSelectorBytes = 4 << 10
	maxSelectorDepth = 20
)

// JSONPath finds values in a JSON answer, for example
// "data.torrents:has(free)", "files[0].name", or "..category" from a row.
type JSONPath struct {
	// FromRoot starts at the whole answer, and FromParent above the row.
	FromRoot, FromParent bool
	Steps                []JSONStep
}

// JSONStep is one of a name, a position in a list, and a condition.
type JSONStep struct {
	Name      string
	Index     *int
	Condition *JSONCondition
}

// JSONCondition keeps a value that has Path, does not have it, or contains Text.
type JSONCondition struct {
	// Kind is has, not, or contains.
	Kind string
	Path *JSONPath
	Text string
}

// newSelector checks the selector, with its template filled for the check.
func newSelector(source Template, answer AnswerType) (Selector, error) {
	selector := Selector{Source: source}
	samples, err := source.samples()
	if err != nil {
		return selector, err
	}
	for _, sample := range samples {
		if len(sample) > maxSelectorBytes || answer != AnswerJSON && nesting(sample) > maxSelectorDepth {
			return selector, fmt.Errorf("the selector %s is too long or too deep", shorten(sample))
		}
		css, path, err := parseSelector(sample, answer)
		if err != nil {
			return selector, err
		}
		if source.Parts == nil {
			selector.CSS, selector.JSON = css, path
		}
	}
	return selector, nil
}

func parseSelector(source string, answer AnswerType) (cascadia.SelectorGroup, *JSONPath, error) {
	if answer != AnswerJSON {
		css, err := cascadia.ParseGroup(source)
		if err != nil {
			return nil, nil, fmt.Errorf("the selector %s is not valid: %w", shorten(source), err)
		}
		return css, nil, nil
	}
	parser := jsonParser{rest: strings.TrimSpace(source)}
	path, err := parser.path(0)
	if err == nil && parser.rest != "" {
		err = fmt.Errorf("unexpected %s", shorten(parser.rest))
	}
	if err != nil {
		return nil, nil, fmt.Errorf("the selector %s is not valid: %w", shorten(source), err)
	}
	return nil, path, nil
}

// nesting is the largest number of brackets that are open at the same time in a CSS
// selector. Those in a quoted text or a comment do not count.
func nesting(source string) int {
	open, most, quote := 0, 0, byte(0)
	for at := 0; at < len(source); at++ {
		switch character := source[at]; {
		case character == '\\':
			at++ // The next character has no meaning of its own.
		case quote != 0:
			if character == quote {
				quote = 0
			}
		case character == '"' || character == '\'':
			quote = character
		case strings.HasPrefix(source[at:], "/*"):
			comment, _, _ := strings.Cut(source[at:], "*/")
			at += len(comment)
		case character == '(':
			open++
			most = max(most, open)
		case character == ')':
			open-- // One too many is not valid CSS, and the parser stops there.
		}
	}
	return most
}

// jsonParser takes a path apart from the left.
type jsonParser struct{ rest string }

func (p *jsonParser) take(prefix string) bool {
	rest, found := strings.CutPrefix(p.rest, prefix)
	p.rest = rest
	return found
}

func (p *jsonParser) path(level int) (*JSONPath, error) {
	if level > maxSelectorDepth {
		return nil, fmt.Errorf("it has more than %d levels", maxSelectorDepth)
	}
	path := &JSONPath{}
	path.FromRoot = p.take("$")
	path.FromParent = !path.FromRoot && p.take("..")
	needsName := !path.FromRoot && !strings.HasPrefix(p.rest, ":") && !strings.HasPrefix(p.rest, "[")
	for p.rest != "" && p.rest[0] != ')' {
		var step JSONStep
		var err error
		switch {
		case needsName || p.take("."):
			step.Name, err = p.name()
		case p.take("["):
			step.Index, err = p.index()
		case p.take(":"):
			step.Condition, err = p.condition(level)
		default:
			err = fmt.Errorf("unexpected %s", shorten(p.rest))
		}
		if err != nil {
			return nil, err
		}
		needsName = false
		path.Steps = append(path.Steps, step)
	}
	if len(path.Steps) == 0 && !path.FromRoot {
		return nil, errors.New("it is empty")
	}
	return path, nil
}

func (p *jsonParser) name() (string, error) {
	end := strings.IndexAny(p.rest, ".[]:()")
	if end < 0 {
		end = len(p.rest)
	}
	name := p.rest[:end]
	p.rest = p.rest[end:]
	if name == "" || strings.ContainsAny(name, " \t\r\n\"',>#*{}") {
		return "", fmt.Errorf("%s is not a name", shorten(name))
	}
	return name, nil
}

func (p *jsonParser) index() (*int, error) {
	text, rest, found := strings.Cut(p.rest, "]")
	index, err := strconv.Atoi(text)
	if !found || err != nil || index < 0 {
		return nil, fmt.Errorf("%s is not a position", shorten(text))
	}
	p.rest = rest
	return &index, nil
}

func (p *jsonParser) condition(level int) (*JSONCondition, error) {
	kind, rest, found := strings.Cut(p.rest, "(")
	if !found || kind != "has" && kind != "not" && kind != "contains" {
		return nil, fmt.Errorf("unknown condition %s", shorten(kind))
	}
	p.rest = rest
	condition := &JSONCondition{Kind: kind}
	var err error
	if kind == "contains" {
		condition.Text, err = p.text()
		return condition, err
	}
	if condition.Path, err = p.path(level + 1); err != nil {
		return nil, err
	}
	if !p.take(")") {
		return nil, errors.New("a bracket is not closed")
	}
	return condition, nil
}

// text reads the text of contains, with its closing bracket. In quotation marks it can
// have a bracket in it, and a backslash before a mark of the same kind.
func (p *jsonParser) text() (string, error) {
	p.rest = strings.TrimLeft(p.rest, " ")
	text, rest, closed := strings.Cut(p.rest, ")")
	text = strings.TrimSpace(text)
	if text != "" && (text[0] == '"' || text[0] == '\'') {
		quote := p.rest[0]
		end := 1
		for end < len(p.rest) && (p.rest[end] != quote || p.rest[end-1] == '\\') {
			end++
		}
		if end == len(p.rest) {
			return "", errors.New("a text has no end")
		}
		text = strings.ReplaceAll(p.rest[1:end], `\`+string(quote), string(quote))
		rest, closed = strings.CutPrefix(strings.TrimLeft(p.rest[end+1:], " "), ")")
	}
	if !closed || text == "" {
		return "", errors.New("contains has no text or no end")
	}
	p.rest = rest
	return text, nil
}
