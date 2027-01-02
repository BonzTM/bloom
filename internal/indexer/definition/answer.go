package definition

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"github.com/dlclark/regexp2/v2"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	maxAnswerBytes = 10 << 20
	maxOutputBytes = 10 << 20
	maxResults     = 100
	// maxWork is the limit for one answer, and shortWork the part of it for a first try. Nearly every
	// answer needs less than that, and then no slow one can hold it up.
	maxWork   = time.Second
	shortWork = 50 * time.Millisecond
	// workers is how many answers are read at a time. Each uses one processor, and the
	// limits of parseJSON and parseXML keep the memory of both together within 128 MiB.
	workers = 2
	// matchClock is how exactly the time of a match is measured.
	matchClock = 10 * time.Millisecond
)

// ErrTooSlow reports that an answer needed more time than one may have.
var ErrTooSlow = errors.New("reading the answer takes too long")

// Answer is what one answer of a site has.
type Answer struct {
	Results []Result
	// Skipped counts the results that could not be used. They never fail the others.
	Skipped map[core.IndexerSkip]int
}

// Result is one result. Its links are as the site wrote them, so they can be relative.
type Result struct {
	Title, Details string
	// Download, Magnet, and InfoHash are three ways to the file. At least one is there.
	Download, Magnet, InfoHash string
	// Size is in bytes, and 0 when the site does not say it.
	Size int64
	// PublishedAt is zero when the site does not say it.
	PublishedAt time.Time
	// Categories are common numbers, such as 2000 for movies.
	Categories []int
	// Seeders and Peers are nil when the site does not say them. Peers counts both sides.
	Seeders, Peers *int
	// Seeding is what the site asks of who downloads it.
	Seeding core.Seeding
}

// Reader reads the answers of all sites with a definition. One process needs one, because
// it limits the work of all of them together.
type Reader struct {
	turns *turns
	room  *room
	// short and whole are the limits for the first try at an answer, and for both together.
	short, whole time.Duration
	logger       *slog.Logger
}

// NewReader returns a reader without work. The logger gets the mistakes of Bloom itself.
func NewReader(logger *slog.Logger) *Reader {
	return NewReaderWithin(maxWork, logger)
}

// NewReaderWithin returns a reader with another limit for the time of one answer, for the
// tests of a caller that are not about that limit: a computer can be slow.
func NewReaderWithin(limit time.Duration, logger *slog.Logger) *Reader {
	return &Reader{turns: newTurns(workers), room: newRoom(), short: min(shortWork, limit), whole: limit, logger: logger}
}

func (r *Reader) waitingFor() int { return r.turns.waiting() }

// ReadAnswer finds the results in an answer to a request of path. It needs the values of
// the settings and of the search in run, whose budget it sets itself. Its errors never
// have a part of the answer.
func (r *Reader) ReadAnswer(ctx context.Context, d *Definition, path Path, run Run, data []byte) (Answer, error) {
	if len(data) > maxAnswerBytes {
		return Answer{}, fmt.Errorf("the answer is larger than %d MB", maxAnswerBytes>>20)
	}
	run.Encoding = d.Charset
	for _, try := range []struct {
		limit time.Duration
		long  bool
	}{{r.short, false}, {r.whole - r.short, true}} {
		answer, err := r.readWithin(ctx, try.limit, try.long, d, path, run, data)
		if ctx.Err() != nil {
			return Answer{}, ctx.Err()
		}
		if !isOverTime(err) {
			return answer, err
		}
	}
	return Answer{}, ErrTooSlow
}

func (r *Reader) readWithin(ctx context.Context, limit time.Duration, long bool, d *Definition, path Path, run Run, data []byte) (answer Answer, err error) {
	if err = r.turns.take(ctx, long); err != nil {
		return Answer{}, err
	}
	defer r.turns.give()
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	run.Budget = NewBudget(maxOutputBytes)
	err = r.readSafely(d, func() error {
		var readErr error
		answer, readErr = (&answerReader{definition: d, run: run}).read(ctx, path, data)
		return readErr
	})
	return answer, err
}

// readSafely runs work on an answer. The selectors with a setting or with the words of a
// search in them meet their parser only here.
func (r *Reader) readSafely(d *Definition, work func() error) (err error) {
	defer func() {
		if problem, ok := errors.AsType[*Error](err); ok {
			LogFault(r.logger, d.ID, problem)
		}
	}()
	defer recovered(&err, "the answer cannot be read")
	return work()
}

// maxLoginPage is how much of an answer RefusesLogin looks at. The pages and messages that
// say no are short.
const maxLoginPage = 256 << 10

// RefusesLogin reports whether an answer is what the site shows for a wrong key or
// password. The definition describes it as a web page, and a message in JSON counts as the
// text of one.
func (r *Reader) RefusesLogin(ctx context.Context, d *Definition, run Run, data []byte) (refused bool, err error) {
	if d.Login == nil || len(d.Login.Errors) == 0 {
		return false, nil
	}
	return r.pageHas(ctx, d, run, data[:min(len(data), maxLoginPage)], d.Login.Errors)
}

// KnowsLogin reports whether a page is what the site shows to a signed-in person. Without an
// element for that in the definition, every page is.
func (r *Reader) KnowsLogin(ctx context.Context, d *Definition, run Run, data []byte) (known bool, err error) {
	if d.Login == nil || d.Login.Test == nil || d.Login.Test.Selector == nil {
		return true, nil
	}
	return r.pageHas(ctx, d, run, data, []ErrorRule{{Selector: *d.Login.Test.Selector}})
}

// pageHas looks for the elements of these rules.
func (r *Reader) pageHas(ctx context.Context, d *Definition, run Run, data []byte, rules []ErrorRule) (found bool, err error) {
	err = r.onPage(ctx, d, run, data, func(ctx context.Context, reader *answerReader, root xmlElement) error {
		var readErr error
		found, readErr = reader.matchesRule(ctx, root.node, rules)
		return readErr
	})
	return found, err
}

// onPage does work on a web page within the limits for one answer. Work that takes longer is
// ErrTooSlow, as for a list of results.
func (r *Reader) onPage(ctx context.Context, d *Definition, run Run, data []byte, work func(context.Context, *answerReader, xmlElement) error) error {
	if err := r.turns.take(ctx, false); err != nil {
		return err
	}
	defer r.turns.give()
	limited, cancel := context.WithTimeout(ctx, r.whole)
	defer cancel()
	run.Budget, run.Encoding = NewBudget(maxOutputBytes), d.Charset
	reader := answerReader{definition: d, run: run}
	err := r.readSafely(d, func() error {
		page, err := parsePage(limited, reader.inUTF8(data))
		if err != nil {
			return err
		}
		return work(limited, &reader, xmlElement{page})
	})
	if ctx.Err() == nil && isOverTime(err) {
		return ErrTooSlow
	}
	return err
}

func isOverTime(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, regexp2.ErrMatchTimeout)
}

// answerReader reads one answer.
type answerReader struct {
	definition *Definition
	run        Run
	// parsed has the selectors with a template in them, by their filled text.
	parsed map[string]Selector
}

func (a *answerReader) read(ctx context.Context, path Path, data []byte) (Answer, error) {
	answer := Answer{Skipped: map[core.IndexerSkip]int{}}
	data = a.inUTF8(data)
	rows, err := a.find(ctx, data)
	if ctx.Err() != nil {
		return answer, ctx.Err()
	}
	// A title can have the words of the message too, so results come first. So does a failure
	// that the definition knows, because the words can also be in a script.
	if errors.Is(err, ErrSiteFailed) {
		return answer, err
	}
	if len(rows) == 0 && path.NoResults != nil && hasNoResults(data, *path.NoResults) {
		return answer, nil
	}
	if err != nil {
		return answer, err
	}
	for _, row := range rows {
		if row == nil {
			answer.Skipped[core.IndexerSkipUnreadable]++
			continue
		}
		if len(answer.Results) == maxResults {
			break
		}
		result, skip, err := a.result(ctx, row)
		switch {
		case err != nil:
			return Answer{}, err
		case skip != "":
			answer.Skipped[skip]++
		case result != nil:
			answer.Results = append(answer.Results, *result)
		}
	}
	return answer, nil
}

// find returns the results of an answer, without their values.
func (a *answerReader) find(ctx context.Context, data []byte) ([]element, error) {
	root, err := a.parse(ctx, data)
	if err != nil {
		return nil, err
	}
	return a.rows(ctx, root)
}

// hasNoResults looks for the text that a site sends instead of an empty list. An empty
// text in the file means an empty answer.
func hasNoResults(data []byte, text string) bool {
	if text == "" {
		return len(bytes.TrimSpace(data)) == 0
	}
	return bytes.Contains(data, []byte(text))
}

// inUTF8 changes an answer only when it has to, because many sites name an encoding for
// their pages and answer in UTF-8 all the same.
func (a *answerReader) inUTF8(data []byte) []byte {
	if !utf8.Valid(data) && a.definition.Charset != nil {
		if decoded, err := a.definition.Charset.NewDecoder().Bytes(data); err == nil {
			data = decoded
		}
	}
	return bytes.TrimPrefix(bytes.ToValidUTF8(data, []byte("\ufffd")), []byte("\ufeff"))
}

// element is a part of an answer: a value of JSON or an element of XML.
type element interface {
	// find returns the first match of a selector. Without one it returns false.
	find(ctx context.Context, selector Selector) (element, bool, error)
	// text is the value, or the one of an attribute. The elements that remove finds are no
	// part of it. It is nil for nothing.
	text(attribute string, remove cascadia.Matcher) (string, bool)
	// holds reports whether a selector finds the element itself or something in it.
	holds(ctx context.Context, selector Selector) (bool, error)
}

func (a *answerReader) parse(ctx context.Context, data []byte) (element, error) {
	switch a.definition.Search.Answer {
	case AnswerJSON:
		root, err := parseJSON(ctx, data)
		return jsonElement{value: root, row: root, root: root}, err
	case AnswerXML:
		root, err := parseXML(ctx, data)
		return xmlElement{root}, err
	default:
		root, err := parsePage(ctx, data)
		return pageElement{xmlElement{root}}, err
	}
}

// selector returns one that is ready. With a template in it, its text depends on the
// settings or on an earlier field.
func (a *answerReader) selector(ctx context.Context, selector Selector) (Selector, error) {
	if selector.CSS != nil || selector.JSON != nil {
		return selector, nil
	}
	text, err := a.run.Fill(ctx, selector.Source)
	if err != nil {
		return selector, err
	}
	if ready, known := a.parsed[text]; known {
		return ready, nil
	}
	selector.CSS, selector.JSON, err = parseSelector(text, selector.Answer)
	if err != nil {
		return selector, fmt.Errorf("with these settings, %w", err)
	}
	if a.parsed == nil {
		a.parsed = map[string]Selector{}
	}
	a.parsed[text] = selector
	return selector, nil
}

var errNoRows = errors.New("the answer has no results where the definition looks for them")

// rows finds the results. An answer without the place for them is an error, because it
// says something else, such as that the key is wrong.
func (a *answerReader) rows(ctx context.Context, root element) ([]element, error) {
	rows := a.definition.Search.Rows
	if rows.Count != nil {
		count, err := a.selector(ctx, *rows.Count)
		if err != nil {
			return nil, err
		}
		found, ok, err := root.find(ctx, count)
		if err != nil {
			return nil, err
		}
		if ok {
			if text, _ := found.text("", nil); text == "0" {
				return nil, nil
			}
		}
	}
	selector, err := a.selector(ctx, rows.Selector)
	if err != nil {
		return nil, err
	}
	switch root := root.(type) {
	case pageElement:
		found, err := root.rows(ctx, selector, rows.After)
		if err == nil && len(found) == 0 {
			err = a.reportsFailure(ctx, root)
		}
		return found, err
	case xmlElement:
		return root.rows(ctx, selector)
	case jsonElement:
		return root.rows(ctx, selector, rows)
	default:
		return nil, errNoRows
	}
}

// result reads the fields of one row. It returns nothing when a filter leaves the row out.
func (a *answerReader) result(ctx context.Context, row element) (*Result, core.IndexerSkip, error) {
	values := maps.Clone(a.run.Values)
	if values == nil {
		values = map[string]string{}
	}
	run := a.run
	run.Values = values
	reader := answerReader{definition: a.definition, run: run, parsed: a.parsed}
	defer func() { a.parsed = reader.parsed }()
	var categories []string
	for _, field := range a.definition.Search.Fields {
		text, err := reader.field(ctx, row, field.Block)
		if err != nil {
			return nil, "", fmt.Errorf("field %s: %w", field.Name, err)
		}
		name := "Result." + field.Name
		if field.Name == "category" && text != "" {
			if !field.Append {
				categories = nil
			}
			categories = append(categories, text)
		}
		if field.Append && text == "" {
			continue // The earlier value stays.
		}
		if field.Append && values[name] != "" {
			if err = run.Budget.spend(ctx, len(values[name])); err != nil {
				return nil, "", err
			}
			text = values[name] + "," + text
		}
		values[name] = text
	}
	if values["Result.date"] == "" {
		date, err := reader.dateAbove(ctx, row)
		if err != nil {
			return nil, "", fmt.Errorf("date above the results: %w", err)
		}
		values["Result.date"] = date
	}
	if !a.wanted(values) {
		return nil, "", nil
	}
	result, skip := a.build(values, categories)
	return result, skip, nil
}

// wanted is the filter andmatch.
func (a *answerReader) wanted(values map[string]string) bool {
	for _, filter := range a.definition.Search.Rows.Filters {
		length := 0
		if len(filter.Args) > 0 {
			length, _ = strconv.Atoi(filter.Args[0].Source) //nolint:errcheck // newFilter has read it.
		}
		if !MatchesWords(values["Result.title"], values["Query.Keywords"], length) {
			return false
		}
	}
	return true
}

// field reads one value. A missing one is its default, or empty: the description of the
// format says for most fields that a selector without a match is ignored, and a result
// without a title or a link is skipped anyway.
func (a *answerReader) field(ctx context.Context, row element, block Block) (string, error) {
	text, found, err := a.raw(ctx, row, block)
	if err != nil {
		return "", err
	}
	if found {
		if err = a.run.Budget.spend(ctx, len(text)); err != nil {
			return "", err
		}
		text, err = a.run.Apply(ctx, strings.TrimSpace(text), block.Filters)
		if stopped := stopsAll(ctx, err); stopped != nil {
			return "", stopped
		}
	}
	if text == "" && block.Default != nil {
		return a.run.Fill(ctx, *block.Default)
	}
	return text, nil
}

// stopsAll tells the end of time or output from a filter that cannot use its value.
func stopsAll(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, ErrTooMuchOutput) || isOverTime(err) {
		return err
	}
	return nil
}

func (a *answerReader) raw(ctx context.Context, row element, block Block) (text string, found bool, err error) {
	if block.Text != nil {
		text, err = a.run.Fill(ctx, *block.Text)
		return text, err == nil, err
	}
	place := row
	if block.Selector != nil {
		selector, wrong := a.selector(ctx, *block.Selector)
		if wrong != nil {
			return "", false, wrong
		}
		if place, found, err = row.find(ctx, selector); err != nil || !found {
			return "", false, err
		}
	}
	var remove cascadia.Matcher
	if block.Remove != nil {
		selector, wrong := a.selector(ctx, *block.Remove)
		if wrong != nil {
			return "", false, wrong
		}
		if selector.CSS != nil {
			remove = selector.CSS
		}
	}
	text, found = place.text(block.Attribute, remove)
	for _, test := range block.Case {
		fits, wrong := a.fits(ctx, place, test, text)
		if wrong != nil {
			return "", false, wrong
		}
		if fits {
			text, err = a.run.Fill(ctx, test.Value)
			return text, err == nil, err
		}
	}
	if !found || len(block.Case) > 0 {
		return "", false, nil // No case fits.
	}
	return text, true, nil
}

// fits tests a case: by the text of a value, or by a selector.
func (a *answerReader) fits(ctx context.Context, place element, test Case, text string) (bool, error) {
	if test.Selector == nil {
		return test.Match == "*" || test.Match == text, nil
	}
	selector, err := a.selector(ctx, *test.Selector)
	if err != nil {
		return false, err
	}
	return place.holds(ctx, selector)
}
