package access

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/test/runtime/records"
)

// Names has the name of each record that existed before the call, by identifier. What
// follows a slash in a name only tells two records apart.
type Names map[string]string

// generated finds what Bloom can have made during a call: times, identifiers,
// password hashes, encrypted bytes, marks of downloads, codes, and times as a number.
var generated = regexp.MustCompile(`(?P<time>\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d(?::?\d\d)?)?)` +
	`|(?P<id>\b[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}\b)` +
	`|(?P<password>\$argon2id\$[^'"\s)]+)` +
	`|(?P<bytes>(?:X'|\\+x)[0-9A-Fa-f]{20,}'?)` +
	`|(?P<mark>\bbloom-[a-z2-7]{26}\b)` +
	`|(?P<code>[A-Za-z0-9_-]{22,})` +
	`|(?P<number>\b\d{10,19}\b)`)

// Known has each generated value from before the call. It is not masked, so that a
// change of it, or another record in its place, is a difference.
type Known map[string]bool

// NewKnown collects the values of a database.
func NewKnown(start records.Snapshot) Known {
	known := Known{}
	for _, table := range start {
		for _, row := range table.Rows {
			for _, value := range row {
				for _, match := range generated.FindAllString(value, -1) {
					known[canonical(match)] = true
				}
			}
		}
	}
	return known
}

// canonical writes a time the same way for both databases and the API.
func canonical(value string) string {
	if at, ok := moment(value); ok {
		return at.UTC().Format(time.RFC3339Nano)
	}
	return strings.TrimSuffix(value, "'") // The end of bytes in one of the databases.
}

// moment reads a time, also one that is a number near today.
func moment(value string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05"} {
		if at, err := time.Parse(layout, value); err == nil {
			return at, true
		}
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	for _, unit := range []int64{1e9, 1e6, 1e3, 1} {
		if at := time.Unix(number/(1e9/unit), number%(1e9/unit)*unit); at.Year() > 2020 && at.Year() < 2100 {
			return at, true
		}
	}
	return time.Time{}, false
}

// masker writes one call. The same new value gets the same name everywhere.
type masker struct {
	known  Known
	began  time.Time
	long   *strings.Replacer
	short  map[string]string
	times  map[string]string // The name of a time, in its one form.
	fresh  map[string]string
	counts map[string]int
	// rough leaves the numbers of new values out, to sort by what is not random.
	rough bool
}

// shortName is the length below which a value is only a name when it stands alone,
// because a code can have the same few characters.
const shortName = 10

func newMasker(names Names, known Known, began time.Time) *masker {
	m := &masker{known: known, began: began, short: map[string]string{}, times: map[string]string{}, fresh: map[string]string{}, counts: map[string]int{}}
	var long []string
	for _, value := range slices.SortedFunc(maps.Keys(names), func(a, b string) int { return cmp.Or(len(b)-len(a), cmp.Compare(a, b)) }) {
		if at, ok := moment(value); ok && generated.MatchString(value) {
			m.times[at.UTC().Format(time.RFC3339Nano)] = names[value]
		}
		if len(value) < shortName {
			m.short[value] = names[value]
		} else {
			long = append(long, value, "«"+names[value]+"»")
		}
	}
	m.long = strings.NewReplacer(long...)
	return m
}

// named finds the names that mask wrote.
var (
	named = regexp.MustCompile(`«[^»]+»`)
	alone = regexp.MustCompile(`[A-Za-z0-9_-]+`)
)

func (m *masker) mask(text string) string {
	text = outsideNames(m.long.Replace(text), func(part string) string {
		var result strings.Builder
		end := 0
		for _, match := range generated.FindAllStringSubmatchIndex(part, -1) {
			for group := 1; group < len(generated.SubexpNames()); group++ {
				if match[2*group] >= 0 {
					result.WriteString(part[end:match[0]] + m.value(generated.SubexpNames()[group], part[match[0]:match[1]]))
				}
			}
			end = match[1]
		}
		return result.String() + part[end:]
	})
	return outsideNames(text, func(part string) string {
		return alone.ReplaceAllStringFunc(part, func(value string) string {
			if name := m.short[value]; name != "" {
				return "«" + name + "»"
			}
			return value
		})
	})
}

// value keeps what is known, writes a new time by its distance to the call, and
// numbers the other new values.
func (m *masker) value(kind, text string) string {
	value := canonical(text)
	if m.known[value] {
		if m.rough && kind == "bytes" {
			return "<bytes>"
		}
		return value
	}
	if name := m.times[value]; name != "" {
		return "«" + name + "»"
	}
	if kind == "time" || kind == "number" {
		at, ok := moment(text)
		if !ok {
			return text
		}
		if at.Minute() == 0 && at.Second() == 0 && at.Nanosecond() == 0 {
			return value // A border, such as midnight.
		}
		return m.distance(at)
	}
	if kind == "code" && isWord(text) {
		return text
	}
	if m.rough {
		return "<new " + kind + ">"
	}
	if m.fresh[value] == "" {
		m.fresh[value] = m.next("new " + kind)
	}
	return m.fresh[value]
}

// isWord tells a long word from a code. A code is random, so it has capital letters.
func isWord(text string) bool { return strings.ToLower(text) == text }

func (m *masker) next(kind string) string {
	m.counts[kind]++
	return fmt.Sprintf("<%s %d>", kind, m.counts[kind])
}

// distance rounds, because Bloom reads its clock a little after the call began.
func (m *masker) distance(at time.Time) string {
	distance := at.Sub(m.began)
	if distance.Abs() < 2*time.Minute {
		return "<now>"
	}
	sign := "+"
	if distance < 0 {
		sign, distance = "-", -distance
	}
	distance = distance.Round(10 * time.Minute)
	days := distance.Truncate(24 * time.Hour)
	text := fmt.Sprintf("<now%s%dd", sign, int(days.Hours()/24))
	if rest := distance - days; rest > 0 {
		text += rest.String()
	}
	return text + ">"
}

// outsideNames changes what is between the names, because a name can look like a code.
func outsideNames(text string, change func(string) string) string {
	names, parts := named.FindAllString(text, -1), named.Split(text, -1)
	for index := range parts {
		parts[index] = change(parts[index])
		if index < len(names) {
			parts[index] += names[index]
		}
	}
	return strings.Join(parts, "")
}

var apart = regexp.MustCompile(`(«[^/»]+)/[^»]*»`)

// measured is the time that somebody watched for real while the check prepared.
var measured = regexp.MustCompile(`\bwatch_seconds=\d+`)

// forMatrix leaves out what differs in each installation: which one of several equal
// records it is, and the values from before the call.
func forMatrix(text string) string {
	text = measured.ReplaceAllString(text, "watch_seconds=<seconds>")
	return outsideNames(apart.ReplaceAllString(text, "$1»"), func(part string) string {
		return generated.ReplaceAllStringFunc(part, func(value string) string {
			for group, match := range generated.FindStringSubmatch(value) {
				if group > 0 && match != "" {
					kind := generated.SubexpNames()[group]
					if _, isTime := moment(value); kind == "number" && !isTime || kind == "code" && isWord(value) {
						return value
					}
					return "<" + kind + ">"
				}
			}
			return value
		})
	})
}
