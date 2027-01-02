package own

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// listing is what one answer has.
type listing struct {
	releases []core.IndexerRelease
	skipped  map[core.IndexerSkip]int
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
}

// read makes the results of rows. One that cannot be used is skipped with the reason. When
// none of them has the known form, the whole answer is unknown.
func read[T any](raw []json.RawMessage, convert func(T) row) (listing, error) {
	found := listing{skipped: map[core.IndexerSkip]int{}}
	for _, one := range raw {
		var fields T
		if json.Unmarshal(one, &fields) != nil {
			found.skipped[core.IndexerSkipUnreadable]++
			continue
		}
		release, skip := convert(fields).release()
		if skip != "" {
			found.skipped[skip]++
			continue
		}
		found.releases = append(found.releases, release)
	}
	if len(raw) > 0 && found.skipped[core.IndexerSkipUnreadable]+found.skipped[core.IndexerSkipTitle] == len(raw) {
		return listing{}, errUnknownAnswer
	}
	return found, nil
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
