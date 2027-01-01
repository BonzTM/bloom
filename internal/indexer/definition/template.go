package definition

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	maxTemplateBytes  = 4 << 10
	maxTemplateLevels = 20
	// maxConditions limits the samples of a template to 64. Those of the public files have up to 2.
	maxConditions = 6
)

// Template is text with values to fill in, such as "q={{ .Keywords }}".
type Template struct {
	Source string
	// Parts is nil for text without values.
	Parts []Part
}

// Part is one of a text, a value, a condition with its two branches, and a
// repetition for each category of the search.
type Part struct {
	Text   string
	Value  *Term
	If     *Term
	Then   []Part
	Else   []Part
	Repeat []Part
}

// Term is one of a text, the name of a value, and a function with its arguments.
type Term struct {
	Text string
	// Name is a path such as Config.username, or "." for the category of a repetition.
	Name      string
	Function  string
	Arguments []Term
}

// functions has the smallest and largest number of arguments of each function.
var functions = map[string][2]int{
	"and": {1, 20}, "or": {1, 20}, "eq": {2, 2}, "ne": {2, 2}, "join": {2, 2}, "re_replace": {3, 3},
}

// The values that a template can use. The groups have any name after the dot.
var (
	valueGroups = []string{"Config.", "Result.", "DownloadUri.Query."}
	values      = []string{
		"Keywords", "Categories", "True", "False", "Today.Year", "DownloadUri.AbsoluteUri", "DownloadUri.AbsolutePath",
		"DownloadUri.PathAndQuery", "Query.Type", "Query.Q", "Query.Keywords", "Query.Series", "Query.Movie", "Query.Ep", "Query.Season",
		"Query.Episode", "Query.Year", "Query.Genre", "Query.IMDBID", "Query.IMDBIDShort", "Query.TMDBID", "Query.TVDBID",
		"Query.TVMazeID", "Query.TraktID", "Query.DoubanID", "Query.TVRageID", "Query.Album", "Query.Artist", "Query.Label",
		"Query.Track", "Query.Author", "Query.Title", "Query.Publisher", "Query.Limit", "Query.Offset", "Query.Extended",
		"Query.Categories", "Query.APIKey",
	}
)

// parseTemplate understands conditions, values, a few functions, and one kind of
// repetition. Nothing in this language can run without end: a repetition is over
// the categories of a search, and cannot hold another one.
func parseTemplate(source string) (Template, error) {
	if !strings.Contains(source, "{{") {
		return Template{Source: source}, nil
	}
	if len(source) > maxTemplateBytes {
		return Template{}, fmt.Errorf("the template is longer than %d bytes", maxTemplateBytes)
	}
	parser := templateParser{rest: source}
	parts, end, err := parser.parts(0, false)
	if err == nil && end != "" {
		err = fmt.Errorf("{{ %s }} has no beginning", end)
	}
	if err != nil {
		return Template{}, fmt.Errorf("the template %s is not valid: %w", shorten(source), err)
	}
	return Template{Source: source, Parts: parts}, nil
}

type templateParser struct{ rest string }

// parts reads up to an else or end that belongs to the caller, and returns it.
func (p *templateParser) parts(level int, repeats bool) (parts []Part, end string, err error) {
	if level > maxTemplateLevels {
		return nil, "", fmt.Errorf("it has more than %d levels", maxTemplateLevels)
	}
	for {
		text, action, found, err := p.next()
		if err != nil {
			return nil, "", err
		}
		if text != "" {
			parts = append(parts, Part{Text: text})
		}
		if !found || action == "else" || action == "end" {
			return parts, action, nil
		}
		part, err := p.part(action, level, repeats)
		if err != nil {
			return nil, "", err
		}
		parts = append(parts, part)
	}
}

// next cuts the text before the next {{ action }}, and the action.
func (p *templateParser) next() (text, action string, found bool, err error) {
	text, rest, found := strings.Cut(p.rest, "{{")
	if !found {
		p.rest = ""
		return text, "", false, nil
	}
	for at := 0; at < len(rest); at++ {
		switch {
		case rest[at] == '"':
			at += quotedLength(rest[at:]) - 1
		case strings.HasPrefix(rest[at:], "}}"):
			p.rest = rest[at+2:]
			return text, strings.TrimSpace(rest[:at]), true, nil
		}
	}
	return "", "", false, errors.New("{{ has no end")
}

func (p *templateParser) part(action string, level int, repeats bool) (Part, error) {
	word, rest, _ := strings.Cut(action, " ")
	switch word {
	case "if":
		return p.condition(rest, level, repeats)
	case "range":
		if repeats || strings.TrimSpace(rest) != ".Categories" {
			return Part{}, errors.New("only .Categories can be repeated, and not inside another repetition")
		}
		parts, end, err := p.parts(level+1, true)
		if err == nil && end != "end" {
			err = errors.New("a repetition has no end")
		}
		return Part{Repeat: parts}, err
	default:
		term, err := parseTerm(action, repeats)
		return Part{Value: term}, err
	}
}

func (p *templateParser) condition(source string, level int, repeats bool) (Part, error) {
	term, err := parseTerm(source, repeats)
	if err != nil {
		return Part{}, err
	}
	part := Part{If: term}
	var end string
	if part.Then, end, err = p.parts(level+1, repeats); err != nil {
		return Part{}, err
	}
	if end == "else" {
		if part.Else, end, err = p.parts(level+1, repeats); err != nil {
			return Part{}, err
		}
	}
	if end != "end" {
		return Part{}, errors.New("a condition has no end")
	}
	return part, nil
}

// parseTerm reads the inside of {{ }}.
func parseTerm(source string, repeats bool) (*Term, error) {
	parser := termParser{rest: source, repeats: repeats}
	term, err := parser.call(0)
	if err == nil {
		err = checkText(term)
	}
	if err == nil && parser.rest != "" {
		err = fmt.Errorf("unexpected %s", shorten(parser.rest))
	}
	return &term, err
}

type termParser struct {
	rest    string
	repeats bool
}

func (p *termParser) skipSpace() { p.rest = strings.TrimLeft(p.rest, " \t\r\n") }

// call reads a function with its arguments, or a single value.
func (p *termParser) call(level int) (Term, error) {
	if level > maxTemplateLevels {
		return Term{}, fmt.Errorf("it has more than %d levels", maxTemplateLevels)
	}
	p.skipSpace()
	if p.rest == "" || strings.ContainsRune(`."(`, rune(p.rest[0])) {
		term, err := p.argument(level)
		p.skipSpace()
		return term, err
	}
	term := Term{Function: p.word()}
	limits, known := functions[term.Function]
	if !known {
		return Term{}, fmt.Errorf("unknown instruction %s", shorten(term.Function))
	}
	for p.skipSpace(); p.rest != "" && p.rest[0] != ')'; p.skipSpace() {
		argument, err := p.argument(level)
		if err != nil {
			return Term{}, err
		}
		term.Arguments = append(term.Arguments, argument)
	}
	if count := len(term.Arguments); count < limits[0] || count > limits[1] {
		return Term{}, fmt.Errorf("%s has %d arguments", term.Function, count)
	}
	return term, checkArguments(term)
}

// checkArguments wants a fixed text as the expression of re_replace. What a value or a
// function would make of it is only known later, when it is too late to refuse it.
func checkArguments(term Term) error {
	for index, argument := range term.Arguments {
		if term.Function != "re_replace" || index != 1 {
			if err := checkText(argument); err != nil {
				return err
			}
			continue
		}
		if argument.Name != "" || argument.Function != "" {
			return errors.New("the expression of re_replace is not a fixed text")
		}
		if _, err := compileExpression(argument.Text); err != nil {
			return err
		}
	}
	return nil
}

// checkText refuses a backslash outside of an expression. In the language of the files
// it starts a special character, such as "\n", and no public file has one.
func checkText(term Term) error {
	if strings.Contains(term.Text, `\`) {
		return fmt.Errorf("unknown special character in the text %s", shorten(term.Text))
	}
	return nil
}

func (p *termParser) argument(level int) (Term, error) {
	switch {
	case p.rest == "":
		return Term{}, errors.New("a value is missing")
	case p.rest[0] == '"':
		return p.quoted()
	case p.rest[0] == '(':
		p.rest = p.rest[1:]
		term, err := p.call(level + 1)
		if err == nil && !strings.HasPrefix(p.rest, ")") {
			err = errors.New("a bracket is not closed")
		}
		p.rest = strings.TrimPrefix(p.rest, ")")
		return term, err
	}
	word := p.word()
	name, isName := strings.CutPrefix(word, ".")
	switch {
	case word == "." && p.repeats:
		return Term{Name: "."}, nil
	case isName && knownValue(name):
		return Term{Name: name}, nil
	default:
		return Term{}, fmt.Errorf("unknown value %s", shorten(word))
	}
}

// quoted reads a text. A backslash stays as it is, because these texts are mostly
// expressions. It only keeps a quotation mark from ending the text.
func (p *termParser) quoted() (Term, error) {
	length := quotedLength(p.rest)
	if length > len(p.rest) {
		return Term{}, errors.New("a text has no end")
	}
	text := strings.ReplaceAll(p.rest[1:length-1], `\"`, `"`)
	p.rest = p.rest[length:]
	return Term{Text: text}, nil
}

// quotedLength is how long a text is, with its quotation marks. Without an end, it is
// longer than the source. A backslash takes the next character with it.
func quotedLength(source string) int {
	for at := 1; at < len(source); at++ {
		switch source[at] {
		case '\\':
			at++
		case source[0]:
			return at + 1
		}
	}
	return len(source) + 1
}

func (p *termParser) word() string {
	end := strings.IndexAny(p.rest, " \t\r\n()\"")
	if end < 0 {
		end = len(p.rest)
	}
	word := p.rest[:end]
	p.rest = p.rest[end:]
	return word
}

func knownValue(name string) bool {
	return slices.Contains(values, name) || slices.ContainsFunc(valueGroups, func(group string) bool {
		rest, found := strings.CutPrefix(name, group)
		return found && rest != "" && !strings.Contains(rest, ".")
	})
}

// samples fills the template once for each combination of its conditions. The text
// around the values can then be checked before a search. A condition that appears
// twice has the same result both times. Values that only a search knows are "x1". A
// repetition or a function is refused, because its text can be right once and wrong the
// next time.
func (t Template) samples() ([]string, error) {
	if t.Parts == nil {
		return []string{t.Source}, nil
	}
	if !isPlain(t.Parts) {
		return nil, fmt.Errorf("the template %s has a repetition or a function, which a selector cannot have", shorten(t.Source))
	}
	var conditions []string
	collectConditions(t.Parts, &conditions)
	if len(conditions) > maxConditions {
		return nil, fmt.Errorf("the template %s has more than %d conditions", shorten(t.Source), maxConditions)
	}
	var samples []string
	for combination := range 1 << len(conditions) {
		sample := fill(t.Parts, func(condition *Term) bool {
			return combination&(1<<slices.Index(conditions, condition.key())) != 0
		})
		if !slices.Contains(samples, sample) {
			samples = append(samples, sample)
		}
	}
	return samples, nil
}

// key is the same for conditions that ask the same. It has each text in quotation marks,
// so that a text cannot look like the next part.
func (t Term) key() string { return fmt.Sprintf("%#v", t) }

// isPlain reports whether the parts have only texts, values, and conditions.
func isPlain(parts []Part) bool {
	return !slices.ContainsFunc(parts, func(part Part) bool {
		return part.Repeat != nil || part.Value != nil && part.Value.Function != "" || !isPlain(part.Then) || !isPlain(part.Else)
	})
}

func collectConditions(parts []Part, conditions *[]string) {
	for _, part := range parts {
		if part.If != nil && !slices.Contains(*conditions, part.If.key()) {
			*conditions = append(*conditions, part.If.key())
		}
		for _, inside := range [][]Part{part.Then, part.Else} {
			collectConditions(inside, conditions)
		}
	}
}

func fill(parts []Part, holds func(condition *Term) bool) string {
	var result strings.Builder
	for _, part := range parts {
		result.WriteString(part.Text)
		switch {
		case part.Value != nil && part.Value.Name == "":
			result.WriteString(part.Value.Text)
		case part.Value != nil:
			result.WriteString("x1")
		case part.If != nil && holds(part.If):
			result.WriteString(fill(part.Then, holds))
		case part.If != nil:
			result.WriteString(fill(part.Else, holds))
		}
	}
	return result.String()
}

// shorten keeps text from a file readable in a message.
func shorten(text string) string {
	const longest = 80
	if characters := []rune(text); len(characters) > longest {
		text = string(characters[:longest]) + "…"
	}
	return fmt.Sprintf("%q", text)
}
