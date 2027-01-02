package definition

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/text/encoding"
)

// ErrTooMuchOutput reports that the work for an answer reached its limit of output.
var ErrTooMuchOutput = errors.New("the output is too large")

// Budget is how much text the work for one answer may still make. Every template and
// filter takes from it, so many small steps have the same limit as a large one.
type Budget struct{ left int }

// NewBudget allows this many bytes.
func NewBudget(bytes int) *Budget { return &Budget{left: bytes} }

// spend is also where the work notices that its time is over.
func (b *Budget) spend(ctx context.Context, bytes int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.left -= bytes; b.left < 0 {
		return ErrTooMuchOutput
	}
	return nil
}

// Run is what templates and filters need to know about one search. It does not read
// the clock: each date of one answer counts from the same moment.
type Run struct {
	Now time.Time
	// Values has each value by its name in a template, such as "Config.username" or
	// "Result.title". A setting that is off has an empty text.
	Values map[string]string
	// Categories are the ones of the site that the search is for.
	Categories []string
	// Encoding is the one of the site. Nil is UTF-8.
	Encoding encoding.Encoding
	Budget   *Budget
	// escape changes each value, but not the text around it, when a template writes it.
	escape func(string) (string, error)
}

// Fill puts the values into a template. A value of a result or a query can be missing
// and is then empty, because not every site and search has it. A missing setting is an
// error: the request would be a wrong one.
func (r Run) Fill(ctx context.Context, template Template) (string, error) {
	if template.Parts == nil {
		return template.Source, r.Budget.spend(ctx, len(template.Source))
	}
	var result strings.Builder
	if err := r.fill(ctx, &result, template.Parts, ""); err != nil {
		return "", err // What is there already can have a credential in it.
	}
	return result.String(), nil
}

func (r Run) fill(ctx context.Context, result *strings.Builder, parts []Part, category string) error {
	write := func(text string) error {
		if err := r.Budget.spend(ctx, len(text)); err != nil {
			return err
		}
		result.WriteString(text)
		return nil
	}
	for _, part := range parts {
		if err := write(part.Text); err != nil {
			return err
		}
		for _, each := range r.repeat(part) {
			if err := r.fill(ctx, result, part.Repeat, each); err != nil {
				return err
			}
		}
		switch {
		case part.Value != nil:
			value, err := r.value(ctx, *part.Value, category)
			if err == nil && r.escape != nil {
				value, err = r.escape(value)
			}
			if err = errors.Join(err, write(value)); err != nil {
				return err
			}
		case part.If != nil:
			value, err := r.value(ctx, *part.If, category)
			branch := part.Then
			if value == "" {
				branch = part.Else
			}
			if err = errors.Join(err, r.fill(ctx, result, branch, category)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r Run) repeat(part Part) []string {
	if part.Repeat == nil {
		return nil
	}
	return r.Categories
}

// value works out a term. An empty text counts as false.
func (r Run) value(ctx context.Context, term Term, category string) (string, error) {
	if term.Function != "" {
		return r.call(ctx, term, category)
	}
	switch term.Name {
	case "":
		return term.Text, nil
	case ".":
		return category, nil
	case "True":
		return "True", nil
	case "False":
		return "", nil
	case "Today.Year":
		return fmt.Sprintf("%04d", r.Now.Year()), nil
	case "Categories":
		return r.joinCategories(ctx, ",")
	}
	value, known := r.Values[term.Name]
	if !known && strings.HasPrefix(term.Name, "Config.") {
		return "", errors.New("unknown setting" + named(strings.TrimPrefix(term.Name, "Config.")))
	}
	return value, nil
}

// joinCategories counts before it makes the text, because no one may ever write it.
func (r Run) joinCategories(ctx context.Context, separator string) (string, error) {
	length := len(separator) * max(len(r.Categories)-1, 0)
	for _, category := range r.Categories {
		length += len(category)
	}
	if err := r.Budget.spend(ctx, length); err != nil {
		return "", err
	}
	return strings.Join(r.Categories, separator), nil
}

func (r Run) call(ctx context.Context, term Term, category string) (string, error) {
	arguments := make([]string, 0, len(term.Arguments))
	for _, argument := range term.Arguments {
		value, err := r.value(ctx, argument, category)
		if err != nil {
			return "", err
		}
		arguments = append(arguments, value)
	}
	last := arguments[len(arguments)-1]
	switch term.Function {
	case "or", "and":
		for _, value := range arguments {
			if (value != "") == (term.Function == "or") {
				return value, nil
			}
		}
		return last, nil
	case "eq", "ne":
		if (arguments[0] == last) == (term.Function == "eq") {
			return "True", nil
		}
		return "", nil
	case "join":
		if term.Arguments[0].Name == "Categories" {
			return r.joinCategories(ctx, last)
		}
		return arguments[0], nil
	default: // re_replace. The parser knows no other function.
		return r.replaceMatches(ctx, term.Expression, arguments[0], last)
	}
}
