package own

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// listing is what one answer has.
type listing struct {
	releases []core.IndexerRelease
	skipped  map[core.IndexerSkip]int
	// rows is how many results the site sent, also those that are skipped.
	rows int
	// elsewhere is how many of them lead to another place and have no file. That is known.
	elsewhere int
}

func newListing() listing { return listing{skipped: map[core.IndexerSkip]int{}} }

// unreadable is a part of an answer that cannot be read. It counts as one result.
func unreadable() listing {
	return listing{rows: 1, skipped: map[core.IndexerSkip]int{core.IndexerSkipUnreadable: 1}}
}

// with adds the results of another part of the same answer.
func (l listing) with(found listing) listing {
	for skip, count := range found.skipped {
		l.skipped[skip] += count
	}
	l.releases = append(l.releases, found.releases...)
	l.rows += found.rows
	l.elsewhere += found.elsewhere
	return l
}

// byTime is for an answer with groups, or with its results as an object: neither has the
// releases in order. The newest come first, and those without a time come last. Where that
// decides nothing, they stay as they are. A flat list keeps the order of the site.
func (l listing) byTime() listing {
	slices.SortStableFunc(l.releases, func(one, other core.IndexerRelease) int { return other.PublishedAt.Compare(one.PublishedAt) })
	return l
}

// known is for the whole answer. When it has results and none is of use, its form is another
// one than Bloom knows, and an empty list would say that there was nothing to find.
func (l listing) known() (listing, error) {
	if l.rows > 0 && len(l.releases)+l.elsewhere == 0 {
		return listing{}, errUnknownAnswer
	}
	return l, nil
}

// errUnknownAnswer is for an answer of another form than the one that the site is known for.
var errUnknownAnswer = errors.New("the site answers in an unknown way")

// refusal is an answer that says no in a way that is known.
type refusal struct{ kind core.IndexerErrorKind }

func (r *refusal) Error() string { return "the site refuses: " + string(r.kind) }

// row is one result with its texts as the site sent them.
type row struct {
	title, link, details, size string
	seeders, leechers          string
	published                  time.Time
	categories                 []int
	// elsewhere is for a result that has no file by its nature.
	elsewhere bool
}

// withRow adds one result. One that cannot be used is skipped with the reason.
func (l listing) withRow(made row) listing {
	l.rows++
	release, skip := made.release()
	switch {
	case skip == "":
		l.releases = append(l.releases, release)
		return l
	case made.elsewhere:
		l.elsewhere++
	}
	l.skipped[skip]++
	return l
}

// read makes the results of rows.
func read[T any](raw []json.RawMessage, convert func(T) row) listing {
	found := newListing()
	for _, one := range raw {
		var fields T
		if json.Unmarshal(one, &fields) != nil {
			found = found.with(unreadable())
			continue
		}
		found = found.withRow(convert(fields))
	}
	return found
}

func (r row) release() (core.IndexerRelease, core.IndexerSkip) {
	switch {
	case strings.TrimSpace(r.title) == "":
		return core.IndexerRelease{}, core.IndexerSkipTitle
	case r.link == "":
		return core.IndexerRelease{}, core.IndexerSkipLink
	}
	release := core.IndexerRelease{
		Title: strings.TrimSpace(r.title), ID: core.NewSecretText(r.details), Link: core.NewSecretText(r.link),
		PublishedAt: r.published, Categories: r.categories, Seeders: count(r.seeders),
	}
	if r.size != "" {
		size, err := strconv.ParseInt(r.size, 10, 64)
		if err != nil || size < 0 {
			return core.IndexerRelease{}, core.IndexerSkipSize
		}
		release.Size = size
	}
	if leechers := count(r.leechers); leechers != nil && release.Seeders != nil {
		release.Peers = new(*leechers + *release.Seeders)
	}
	return release, ""
}

func count(text string) *int {
	number, err := strconv.Atoi(text)
	if err != nil || number < 0 {
		return nil
	}
	return &number
}

// text is a value that a site sends as a text or as a number.
type text string

// UnmarshalJSON implements json.Unmarshaler.
func (t *text) UnmarshalJSON(data []byte) error {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	switch value := value.(type) {
	case nil:
		*t = ""
	case string:
		*t = text(value)
	case json.Number:
		*t = text(value)
	default:
		return errUnknownAnswer
	}
	return nil
}

// when reads a time without a zone. A time that is not readable is left out, because a
// release is of use without it.
func when(text string, zone *time.Location) time.Time {
	at, err := time.ParseInLocation(time.DateTime, text, zone)
	if err != nil {
		return time.Time{}
	}
	return at.UTC()
}

// unix reads seconds since 1970. One that is not readable is left out, as in when.
func unix(text string) time.Time {
	seconds, err := strconv.ParseInt(text, 10, 64)
	if err != nil || seconds <= 0 || seconds > maxUnix {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

// maxUnix is in the year 9999, the last one that a record can have.
const maxUnix = 253402300799
