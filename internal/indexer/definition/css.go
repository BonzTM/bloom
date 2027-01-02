package definition

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The parts of CSS that a selector can use, which are those of the public files. The
// library knows more, such as :matches with a regular expression in it, which needs
// memory without end.
var (
	plainClasses  = []string{"root", "empty", "first-child", "last-child", "first-of-type", "last-of-type"}
	countClasses  = []string{"nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type"}
	nestedClasses = []string{"has", "not"}

	className = regexp.MustCompile(`^[a-zA-Z-]+`)
	// [name], and [name="text"] with one of = != ^= $= *=.
	attributeTest = regexp.MustCompile(`^\[\s*[\w-]+\s*(?:[!^$*]?=\s*(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[\w-]+)\s*)?\]`)
	textArgument  = regexp.MustCompile(`^\(\s*(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|(?:[^"'()\\]|\\.)+)\s*\)`)
	countArgument = regexp.MustCompile(`^\(\s*[-+\dnodevODEVN\s]+\)`)
)

// maxSearchDepth limits :has inside of :has. Each level searches all elements below once
// more for each element, and nothing can stop the library within one. No public file has
// more than 2.
const maxSearchDepth = 2

var errBrackets = fmt.Errorf("its brackets do not match, or are deeper than %d levels", maxSelectorDepth)

// checkCSS refuses everything that is not in the list, before the library sees it. An
// escape is only allowed inside a text, so that no name can hide behind one.
func checkCSS(source string) error {
	var open []string // the condition of each bracket that is not closed
	for at := 0; at < len(source); {
		length, change, err := measureCSS(source[at:])
		if err != nil {
			return err
		}
		switch {
		case change > 0:
			open = append(open, strings.ToLower(source[at:at+length]))
		case change < 0 && len(open) > 0:
			open = open[:len(open)-1]
		case change < 0:
			return errBrackets
		}
		if len(open) > maxSelectorDepth {
			return errBrackets
		}
		if searches := len(slices.DeleteFunc(slices.Clone(open), func(condition string) bool { return condition != ":has(" })); searches > maxSearchDepth {
			return fmt.Errorf("it has more than %d levels of :has", maxSearchDepth)
		}
		at += length
	}
	return nil
}

// measureCSS returns the length of the first part of rest, and how it changes the level.
func measureCSS(rest string) (length, change int, err error) {
	switch rest[0] {
	case '[':
		if length = len(attributeTest.FindString(rest)); length == 0 {
			return 0, 0, errors.New("it has an unknown test of an attribute")
		}
		return length, 0, nil
	case ':':
		return measureClass(rest)
	case ')':
		return 1, -1, nil
	case '/':
		comment, _, closed := strings.Cut(rest, "*/")
		if !closed || !strings.HasPrefix(comment, "/*") {
			return 0, 0, errors.New(`unexpected "/"`)
		}
		return len(comment) + 2, 0, nil
	case '(', '\\', '"', '\'':
		return 0, 0, fmt.Errorf("unexpected %q", rest[:1])
	default:
		return 1, 0, nil
	}
}

func measureClass(rest string) (length, change int, err error) {
	written := className.FindString(rest[1:])
	name, after := strings.ToLower(written), rest[1+len(written):]
	argument := 0
	switch {
	case slices.Contains(plainClasses, name):
		return 1 + len(name), 0, nil
	case slices.Contains(nestedClasses, name) && strings.HasPrefix(after, "("):
		return 1 + len(name) + 1, 1, nil
	case slices.Contains(countClasses, name):
		argument = len(countArgument.FindString(after))
	case name == "contains":
		argument = len(textArgument.FindString(after))
	}
	if argument == 0 {
		return 0, 0, errors.New("it has an unknown condition" + named(written))
	}
	return 1 + len(name) + argument, 0, nil
}
