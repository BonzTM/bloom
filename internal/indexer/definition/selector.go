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
		if len(sample) > maxSelectorBytes || nesting(sample) > maxSelectorDepth {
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
	path, err := parser.path()
	if err == nil && parser.rest != "" {
		err = fmt.Errorf("unexpected %s", shorten(parser.rest))
	}
	if err != nil {
		return nil, nil, fmt.Errorf("the selector %s is not valid: %w", shorten(source), err)
	}
	return nil, path, nil
}

// nesting is the largest number of brackets that are open at the same time.
func nesting(source string) int {
	open, most := 0, 0
	for _, character := range source {
		switch character {
		case '(':
			open++
		case ')':
			open--
		}
		most = max(most, open)
	}
	return most
}

// jsonParser takes a path apart from the left. newSelector limits how deep it goes.
type jsonParser struct{ rest string }

func (p *jsonParser) take(prefix string) bool {
	rest, found := strings.CutPrefix(p.rest, prefix)
	p.rest = rest
	return found
}

func (p *jsonParser) path() (*JSONPath, error) {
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
			step.Condition, err = p.condition()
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

func (p *jsonParser) condition() (*JSONCondition, error) {
	kind, rest, found := strings.Cut(p.rest, "(")
	if !found || kind != "has" && kind != "not" && kind != "contains" {
		return nil, fmt.Errorf("unknown condition %s", shorten(kind))
	}
	p.rest = rest
	condition := &JSONCondition{Kind: kind}
	if kind == "contains" {
		text, rest, closed := strings.Cut(p.rest, ")")
		condition.Text, p.rest = strings.Trim(strings.TrimSpace(text), `"'`), rest
		if !closed || condition.Text == "" {
			return nil, errors.New("contains has no text")
		}
		return condition, nil
	}
	var err error
	if condition.Path, err = p.path(); err != nil {
		return nil, err
	}
	if !p.take(")") {
		return nil, errors.New("a bracket is not closed")
	}
	return condition, nil
}
