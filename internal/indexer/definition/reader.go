package definition

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	maxFileBytes = 256 << 10
	maxLevels    = 20
)

// Error says why a file cannot be used, for the operator. Text is a whole sentence
// without its first capital letter. It can quote a short part of the file.
type Error struct {
	// Line is 0 when the whole file is meant.
	Line int
	// Place names the part of the file, such as search.fields.title.
	Place string
	Text  string
	// stack is where a parser panicked, and nil for every other reason.
	stack []byte
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return e.Text
	}
	return fmt.Sprintf("line %d, %s: %s", e.Line, e.Place, e.Text)
}

// readTree turns the file into a tree. It checks the size before anything else,
// and the tree before anything uses it. An alias is refused and never followed, so
// a small file stays small.
func readTree(data []byte) (*yaml.Node, *Error) {
	if len(data) > maxFileBytes {
		return nil, &Error{Text: fmt.Sprintf("the file is larger than %d KB", maxFileBytes>>10)}
	}
	if problem := checkBytes(data); problem != nil {
		return nil, problem
	}
	decoder := yaml.NewDecoder(bytes.NewReader(markEscapedSlashes(data)))
	var document, next yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, notYAML(err)
	}
	if err := decoder.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, &Error{Text: "the file has more than one document"}
	}
	root := document.Content[0]
	if problem := checkTree(root, 1); problem != nil {
		return nil, problem
	}
	restoreSlashes(root)
	return root, nil
}

// directive is a line that starts with "%". YAML knows more line ends than \n.
var directive = regexp.MustCompile("(?:^|[\n\r\u0085\u2028\u2029])\ufeff?%")

// checkBytes refuses what must not reach the YAML library. A directive can define a long
// beginning for tags, and the library writes it out at each tag: a file of 170 KB then
// takes 300 MB. Another encoding than UTF-8 could hide one.
func checkBytes(data []byte) *Error {
	if !utf8.Valid(data) {
		return &Error{Line: 1, Place: "file", Text: "the file is not in UTF-8"}
	}
	if before, _, found := bytes.Cut(data, []byte(slashMark)); found {
		return &Error{Line: 1 + bytes.Count(before, []byte("\n")), Place: "file", Text: "the file has a character that is not for texts"}
	}
	if found := directive.FindIndex(data); found != nil {
		return &Error{Line: 1 + bytes.Count(data[:found[1]], []byte("\n")), Place: "file", Text: "the file has a directive, which is not allowed"}
	}
	return nil
}

var lineOfProblem = regexp.MustCompile(`line (\d+)`)

// notYAML keeps the line of the library and not its words, which can repeat the file.
func notYAML(err error) *Error {
	problem := &Error{Line: 1, Place: "file", Text: "the file is not valid YAML"}
	if found := lineOfProblem.FindStringSubmatch(err.Error()); found != nil {
		if line, err := strconv.Atoi(found[1]); err == nil {
			problem.Line = max(line, 1)
		}
	}
	return problem
}

// slashMark stands for "\/" while the library reads a file. YAML 1.2 allows "\/" in a text
// with double quotation marks, and the library refuses it. Unicode promises that this
// character is never in a text, and checkBytes refuses a file that has it.
const slashMark = "\ufdef"

// escapedPair is a backslash with the character that it belongs to.
var escapedPair = regexp.MustCompile(`\\.`)

func markEscapedSlashes(data []byte) []byte {
	return escapedPair.ReplaceAllFunc(data, func(pair []byte) []byte {
		if pair[1] == '/' {
			return []byte(slashMark)
		}
		return pair
	})
}

// restoreSlashes gives each text its slashes back. Only the library knows which kind of
// text it is, and only double quotation marks give the backslash a meaning. The tree has
// passed checkTree, so its depth is limited.
func restoreSlashes(node *yaml.Node) {
	slash := `\/`
	if node.Style&yaml.DoubleQuotedStyle != 0 {
		slash = "/"
	}
	node.Value = strings.ReplaceAll(node.Value, slashMark, slash)
	for _, child := range node.Content {
		restoreSlashes(child)
	}
}

// checkTree goes at most one level deeper than allowed, whatever is in the file. It
// refuses all that would change or lose a value without a word.
func checkTree(node *yaml.Node, level int) *Error {
	refused := func(text string) *Error { return &Error{Line: node.Line, Place: "file", Text: text} }
	switch {
	case level > maxLevels:
		return refused(fmt.Sprintf("the file has more than %d levels", maxLevels))
	case node.Kind == yaml.AliasNode || node.Anchor != "":
		return refused("the file uses an alias, which is not allowed")
	case node.Style&yaml.TaggedStyle != 0:
		return refused("the file uses a tag, which is not allowed")
	case node.Tag == "!!merge":
		return refused("the file uses a merge key, which is not allowed")
	case node.Tag == "!!null":
		return refused("a value is missing")
	}
	for _, child := range node.Content {
		if err := checkTree(child, level+1); err != nil {
			return err
		}
	}
	return nil
}

// reader copies a tree into typed values. It keeps the first problem and then
// reads on without effect, so that the code for each part stays plain.
type reader struct {
	problem *Error
	place   []string
	answer  AnswerType
	used    []usedValue
}

// usedValue is a name in a template, such as Config.username, and the first place that
// has it. The setting or field can stand later in the file.
type usedValue struct {
	name  string
	node  *yaml.Node
	place []string
}

func (r *reader) use(node *yaml.Node, parts []Part) {
	for _, part := range parts {
		for _, term := range []*Term{part.Value, part.If} {
			if term != nil {
				r.useTerm(node, *term)
			}
		}
		for _, inside := range [][]Part{part.Then, part.Else, part.Repeat} {
			r.use(node, inside)
		}
	}
}

func (r *reader) useTerm(node *yaml.Node, term Term) {
	isUsed := func(value usedValue) bool { return value.name == term.Name }
	if term.Name != "" && !slices.ContainsFunc(r.used, isUsed) {
		r.used = append(r.used, usedValue{name: term.Name, node: node, place: slices.Clone(r.place)})
	}
	for _, argument := range term.Arguments {
		r.useTerm(node, argument)
	}
}

// read copies one node to the place that the function knows.
type read func(node *yaml.Node)

func (r *reader) fail(node *yaml.Node, format string, arguments ...any) {
	if r.problem == nil {
		place := strings.Join(r.place, ".")
		if place == "" {
			place = "file"
		}
		r.problem = &Error{Line: node.Line, Place: place, Text: fmt.Sprintf(format, arguments...)}
	}
}

func (r *reader) check(node *yaml.Node, err error) {
	if err != nil {
		r.fail(node, "%s", err)
	}
}

// within reads a part and names it in each problem.
func (r *reader) within(name string, part func()) {
	r.place = append(r.place, name)
	part()
	r.place = r.place[:len(r.place)-1]
}

// pairs calls each for every entry of a mapping, in the order of the file.
func (r *reader) pairs(node *yaml.Node, each func(name string, key, value *yaml.Node)) {
	r.entries(node, name, each)
}

// choices is pairs for a mapping whose keys are values, such as a text to compare with.
// A reason names only their position.
func (r *reader) choices(node *yaml.Node, each func(value string, key, result *yaml.Node)) {
	r.entries(node, func(_ string, position int) string { return "#" + strconv.Itoa(position) }, each)
}

func (r *reader) entries(node *yaml.Node, placeOf func(key string, position int) string, each func(name string, key, value *yaml.Node)) {
	if node.Kind != yaml.MappingNode {
		r.fail(node, "names with values are expected here")
		return
	}
	seen := map[string]bool{}
	for index := 0; index+1 < len(node.Content); index += 2 {
		key, value := node.Content[index], node.Content[index+1]
		if key.Kind != yaml.ScalarNode || seen[key.Value] {
			r.fail(key, "the name of entry %s is not valid or appears twice", placeOf(key.Value, index/2+1))
			return
		}
		seen[key.Value] = true
		r.within(placeOf(key.Value, index/2+1), func() { each(key.Value, key, value) })
	}
}

// name is the key in the place of a problem. One that is a selector or a text of the
// file is replaced by its position.
func name(key string, position int) string {
	if plainName.MatchString(key) {
		return key
	}
	return "#" + strconv.Itoa(position)
}

// object reads a mapping with a closed set of names.
func (r *reader) object(node *yaml.Node, known map[string]read) {
	r.pairs(node, func(name string, key, value *yaml.Node) {
		if instruction, ok := known[name]; ok {
			instruction(value)
			return
		}
		r.fail(key, "unknown instruction%s", named(name))
	})
}

// list reads a sequence. A single value counts as a list of one.
func (r *reader) list(node *yaml.Node, each read) {
	if node.Kind != yaml.SequenceNode {
		each(node)
		return
	}
	for index, entry := range node.Content {
		r.within(strconv.Itoa(index+1), func() { each(entry) })
	}
}

func (r *reader) scalar(node *yaml.Node) string {
	if node.Kind != yaml.ScalarNode {
		r.fail(node, "one value is expected here")
		return ""
	}
	return node.Value
}

func (r *reader) text(target *string) read {
	return func(node *yaml.Node) { *target = r.scalar(node) }
}

func (r *reader) texts(target *[]string) read {
	return func(node *yaml.Node) {
		r.list(node, func(entry *yaml.Node) { *target = append(*target, r.scalar(entry)) })
	}
}

// oneOf reads a value from a closed set.
func (r *reader) oneOf(target *string, values ...string) read {
	return func(node *yaml.Node) {
		*target = r.scalar(node)
		if !slices.Contains(values, *target) {
			r.fail(node, "the format does not know this word")
		}
	}
}

// matching reads a value that has a form.
func (r *reader) matching(target *string, form *regexp.Regexp) read {
	return func(node *yaml.Node) {
		*target = r.scalar(node)
		if !form.MatchString(*target) {
			r.fail(node, "the value does not have the expected form")
		}
	}
}

func (r *reader) flag(target *bool) read {
	return func(node *yaml.Node) {
		if err := node.Decode(target); err != nil {
			r.fail(node, "true or false is expected here")
		}
	}
}

func (r *reader) number(target *int) read {
	return func(node *yaml.Node) {
		value, err := strconv.Atoi(r.scalar(node))
		if err != nil || value < 0 {
			r.fail(node, "a number from 0 is expected here")
		}
		*target = value
	}
}

func (r *reader) template(target *Template) read {
	return func(node *yaml.Node) {
		template, err := parseTemplate(r.scalar(node))
		r.check(node, err)
		r.use(node, template.Parts)
		*target = template
	}
}

func (r *reader) optionalTemplate(target **Template) read {
	return func(node *yaml.Node) {
		*target = new(Template)
		r.template(*target)(node)
	}
}

// selector reads CSS, or a path when answer is JSON.
func (r *reader) selector(target *Selector, answer AnswerType) read {
	return func(node *yaml.Node) {
		var source Template
		r.template(&source)(node)
		if r.problem != nil {
			return
		}
		selector, err := newSelector(source, answer)
		r.check(node, err)
		*target = selector
	}
}

func (r *reader) optionalSelector(target **Selector, answer AnswerType) read {
	return func(node *yaml.Node) {
		*target = new(Selector)
		r.selector(*target, answer)(node)
	}
}

func (r *reader) filters(target *[]Filter, rules map[string]filterRule) read {
	return func(node *yaml.Node) {
		r.list(node, func(entry *yaml.Node) {
			var name string
			var arguments []Template
			r.object(entry, map[string]read{"name": r.text(&name), "args": func(node *yaml.Node) {
				r.list(node, func(argument *yaml.Node) {
					arguments = append(arguments, Template{})
					r.template(&arguments[len(arguments)-1])(argument)
				})
			}})
			if r.problem != nil {
				return
			}
			filter, err := newFilter(rules, name, arguments)
			r.check(entry, err)
			*target = append(*target, filter)
		})
	}
}

// inputs reads named values.
func (r *reader) inputs(target *[]Input) read {
	return func(node *yaml.Node) {
		r.pairs(node, func(name string, _, value *yaml.Node) {
			input := Input{Name: name}
			r.template(&input.Value)(value)
			*target = append(*target, input)
		})
	}
}

// headers reads names with a list of values each.
func (r *reader) headers(target *[]Input) read {
	return func(node *yaml.Node) {
		r.pairs(node, func(name string, key, values *yaml.Node) {
			if !headerName.MatchString(name) {
				r.fail(key, "the name of a header does not have the expected form")
			}
			r.list(values, func(value *yaml.Node) {
				input := Input{Name: name}
				r.template(&input.Value)(value)
				*target = append(*target, input)
			})
		})
	}
}
