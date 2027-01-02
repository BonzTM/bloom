package definition

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/dlclark/regexp2/v2"
)

const (
	maxExpressionBytes = 4 << 10
	maxExpressionDepth = 50
	// maxMatchTime ends one search for a match. An expression can try the same text
	// in more ways than any time allows.
	maxMatchTime = time.Second
)

// Filter changes a value.
type Filter struct {
	Name string
	Args []Template
	// Expression is the first argument of regexp and re_replace, and nil otherwise.
	Expression *regexp2.Regexp
}

// filterRule says what arguments a filter takes.
type filterRule struct {
	least, most int
	expression  bool // the first argument is an expression
	number      int  // the position of a number, from 1
}

// valueFilters are the filters of a value. The only filter of rows is andmatch.
var (
	valueFilters = map[string]filterRule{
		"append": {least: 1, most: 1}, "prepend": {least: 1, most: 1}, "replace": {least: 2, most: 2},
		"re_replace": {least: 2, most: 2, expression: true}, "regexp": {least: 1, most: 1, expression: true},
		"split": {least: 2, most: 2, number: 2}, "trim": {most: 1}, "tolower": {}, "toupper": {},
		"querystring": {least: 1, most: 1}, "urldecode": {}, "urlencode": {}, "htmldecode": {}, "base64decode": {},
		"dateparse": {least: 1, most: 1}, "timeparse": {least: 1, most: 1}, "timeago": {}, "fuzzytime": {},
		"diacritics": {least: 1, most: 1}, "validfilename": {}, "validate": {least: 1, most: 1},
	}
	rowFilters = map[string]filterRule{"andmatch": {most: 1, number: 1}}
)

func newFilter(rules map[string]filterRule, name string, args []Template) (Filter, error) {
	filter := Filter{Name: name, Args: args}
	rule, ok := rules[name]
	if !ok {
		return filter, errors.New("unknown filter" + named(name))
	}
	if len(args) < rule.least || len(args) > rule.most {
		return filter, fmt.Errorf("the filter %s has %d arguments", name, len(args))
	}
	if rule.number > 0 && len(args) >= rule.number {
		if _, err := strconv.Atoi(args[rule.number-1].Source); err != nil {
			return filter, fmt.Errorf("the filter %s needs a number", name)
		}
	}
	if name == "diacritics" && args[0].Source != "replace" {
		return filter, errors.New("the filter diacritics has an unknown argument")
	}
	if (name == "dateparse" || name == "timeparse") && (args[0].Parts != nil || !knownForm(args[0].Source)) {
		return filter, errors.New("unknown form of a date")
	}
	if !rule.expression {
		return filter, nil
	}
	// Filled with a value, it could be wrong or match something else.
	if args[0].Parts != nil {
		return filter, fmt.Errorf("the expression of %s cannot have a template in it", name)
	}
	var err error
	if filter.Expression, err = compileExpression(args[0].Source); err != nil {
		return filter, err
	}
	return filter, nil
}

// setMatchClock changes the library for all expressions, so it comes before the first one.
var setMatchClock = sync.OnceFunc(func() { regexp2.SetTimeoutCheckPeriod(matchClock) })

// compileExpression reads an expression in the syntax of .NET, in which the files
// are written. Each match of the result has a limit of time and memory.
func compileExpression(source string) (*regexp2.Regexp, error) {
	if len(source) > maxExpressionBytes {
		return nil, fmt.Errorf("the expression is longer than %d bytes", maxExpressionBytes)
	}
	setMatchClock()
	expression, err := regexp2.Compile(source, regexp2.None, regexp2.OptionMaxNestingDepth(maxExpressionDepth))
	if err != nil {
		return nil, errors.New("the expression is not valid")
	}
	expression.MatchTimeout = maxMatchTime
	return expression, nil
}
