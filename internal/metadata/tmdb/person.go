package tmdb

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	tmdbapi "github.com/BonzTM/bloom/internal/metadata/tmdb/api"
)

var _ core.MetadataPersonProvider = (*Client)(nil)

// One call appends the filmography, so a person page costs one TMDB request.
var personAppend = "combined_credits,external_ids"

// TMDB's genres for news and talk shows. A guest appearance is not a role,
// and an active person has hundreds of them.
const (
	newsGenre = 10763
	talkGenre = 10767
)

type rawPersonDetail struct {
	ID          int            `json:"id"`
	Name        string         `json:"name"`
	Biography   string         `json:"biography"`
	Department  string         `json:"known_for_department"`
	Birthday    string         `json:"birthday"`
	Deathday    string         `json:"deathday"`
	Birthplace  string         `json:"place_of_birth"`
	ProfilePath string         `json:"profile_path"`
	IMDbID      string         `json:"imdb_id"`
	ExternalIDs rawExternalIDs `json:"external_ids"`
	Credits     struct {
		Cast []json.RawMessage `json:"cast"`
		Crew []json.RawMessage `json:"crew"`
	} `json:"combined_credits"`
}

type rawPersonCredit struct {
	rawTitle

	Character  string  `json:"character"`
	Job        string  `json:"job"`
	Popularity float64 `json:"popularity"`
	VoteCount  int     `json:"vote_count"`
	GenreIDs   []int   `json:"genre_ids"`
}

// filmographyEntry is one title while its roles are being gathered.
type filmographyEntry struct {
	core.MetadataPersonCredit

	votes int
}

// Person returns a TMDB person with their biography and filmography.
func (c *Client) Person(ctx context.Context, id int) (core.MetadataPerson, error) {
	const operation = "person"
	if id < 1 || id > core.MaxMetadataFilterID {
		return core.MetadataPerson{}, core.ErrInvalidArgument
	}
	fetched, err := c.fetchTitle(ctx, operation, func(ctx context.Context) (*http.Response, error) {
		return c.api.PersonDetails(ctx, int32(id), &tmdbapi.PersonDetailsParams{ //nolint:gosec // bounded below MaxInt32 above.
			AppendToResponse: &personAppend,
		})
	})
	if err != nil {
		return core.MetadataPerson{}, err
	}
	person, skipped, err := decodePerson(fetched.body, id)
	c.observe(operation, fetched.started, fetched.status, err)
	c.observeSkipped(operation, skipped)
	if err != nil {
		return core.MetadataPerson{}, malformedTitle(operation, fetched.status, err)
	}
	return person, nil
}

func decodePerson(body []byte, id int) (core.MetadataPerson, int, error) {
	var raw rawPersonDetail
	if err := json.Unmarshal(body, &raw); err != nil {
		return core.MetadataPerson{}, 0, err
	}
	name := strings.TrimSpace(raw.Name)
	if raw.ID != id || !core.MetadataTextValid(name, core.MaxMetadataShortTextBytes) {
		return core.MetadataPerson{}, 0, core.ErrInvalidArgument
	}
	entries, skipped := filmography(raw)
	person := core.MetadataPerson{
		ID: id, Name: name, Biography: biography(raw.Biography),
		Department:  optionalText(raw.Department, maxStatusBytes),
		Birthplace:  optionalText(raw.Birthplace, core.MaxMetadataShortTextBytes),
		ProfilePath: imagePath(raw.ProfilePath), IMDbID: personIMDbID(raw.IMDbID, raw.ExternalIDs.IMDbID),
		Birthday: parseDate(raw.Birthday), Deathday: parseDate(raw.Deathday),
		KnownFor: knownFor(entries, raw.Department), Credits: newestCredits(entries),
	}
	return person, skipped, nil
}

// filmography gathers each title once, with every role on it, and counts the
// credits it dropped as malformed.
func filmography(raw rawPersonDetail) ([]*filmographyEntry, int) {
	entries := make([]*filmographyEntry, 0, len(raw.Credits.Cast)+len(raw.Credits.Crew))
	byTitle := make(map[core.MetadataTitleKey]*filmographyEntry, cap(entries))
	skipped := 0
	for index, encoded := range slices.Concat(raw.Credits.Cast, raw.Credits.Crew) {
		var credit rawPersonCredit
		if json.Unmarshal(encoded, &credit) != nil || credit.MediaType == nil {
			skipped++
			continue
		}
		if slices.Contains(credit.GenreIDs, newsGenre) || slices.Contains(credit.GenreIDs, talkGenre) {
			continue
		}
		mapped, ok := mapFilmographyEntry(credit)
		if !ok {
			skipped++
			continue
		}
		key := core.MetadataKey(mapped.MetadataTitle)
		entry, seen := byTitle[key]
		if !seen {
			entry = mapped
			byTitle[key] = entry
			entries = append(entries, entry)
		}
		if index < len(raw.Credits.Cast) {
			entry.Characters = addRole(entry.Characters, credit.Character)
		} else {
			entry.Jobs = addRole(entry.Jobs, credit.Job)
		}
	}
	return entries, skipped
}

func mapFilmographyEntry(credit rawPersonCredit) (*filmographyEntry, bool) {
	kind, known := resultKind(*credit.MediaType)
	if !known {
		return nil, false
	}
	title, ok := mapSearchTitle(credit.rawTitle, kind)
	// A poster never shows its overview; dropping it keeps a cached person small.
	title.Overview = ""
	date := value(credit.ReleaseDate)
	if kind == core.MediaKindSeries {
		date = value(credit.FirstAirDate)
	}
	popularity := credit.Popularity
	if popularity < 0 || math.IsNaN(popularity) || math.IsInf(popularity, 0) {
		popularity = 0
	}
	return &filmographyEntry{
		MetadataTitle: title, RequestState: core.MetadataRequestNone,
		ReleaseDate: parseDate(date), Popularity: popularity,
		votes: credit.VoteCount,
	}, ok
}

func addRole(roles []string, raw string) []string {
	role := optionalText(raw, core.MaxMetadataShortTextBytes)
	if role == "" || slices.Contains(roles, role) || len(roles) == core.MaxMetadataCreditRoles {
		return roles
	}
	return append(roles, role)
}

// knownFor picks the titles most people have rated in the work the person is
// known for: roles for an actor, jobs for anyone else.
func knownFor(entries []*filmographyEntry, department string) []core.MetadataDiscoverItem {
	matching := slices.DeleteFunc(slices.Clone(entries), func(entry *filmographyEntry) bool {
		if department == "Acting" {
			return len(entry.Characters) == 0 || slices.ContainsFunc(entry.Characters, playsSelf)
		}
		return len(entry.Jobs) == 0
	})
	slices.SortStableFunc(matching, func(a, b *filmographyEntry) int { return cmp.Compare(b.votes, a.votes) })
	items := make([]core.MetadataDiscoverItem, 0, core.MaxMetadataKnownFor)
	for _, entry := range matching[:min(len(matching), core.MaxMetadataKnownFor)] {
		items = append(items, entry.MetadataDiscoverItem)
	}
	return items
}

func playsSelf(character string) bool {
	return strings.HasPrefix(character, "Self") || strings.HasPrefix(character, "Himself") ||
		strings.HasPrefix(character, "Herself")
}

// newestCredits keeps the most popular titles within the bound and orders
// them newest first, undated titles last.
func newestCredits(entries []*filmographyEntry) []core.MetadataPersonCredit {
	kept := slices.Clone(entries)
	slices.SortStableFunc(kept, func(a, b *filmographyEntry) int { return cmp.Compare(b.Popularity, a.Popularity) })
	kept = kept[:min(len(kept), core.MaxMetadataPersonCredits)]
	slices.SortStableFunc(kept, func(a, b *filmographyEntry) int {
		switch {
		case a.ReleaseDate == nil && b.ReleaseDate == nil:
			return 0
		case a.ReleaseDate == nil:
			return 1
		case b.ReleaseDate == nil:
			return -1
		default:
			return b.ReleaseDate.Compare(*a.ReleaseDate)
		}
	})
	credits := make([]core.MetadataPersonCredit, 0, len(kept))
	for _, entry := range kept {
		credits = append(credits, entry.MetadataPersonCredit)
	}
	return credits
}

// biography keeps paragraph breaks, the one control character a biography
// needs, and cuts an overlong text at a character boundary.
func biography(value string) string {
	text := strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
	if !utf8.ValidString(text) {
		return ""
	}
	text = strings.Map(func(char rune) rune {
		if char != '\n' && unicode.IsControl(char) {
			return -1
		}
		return char
	}, text)
	if len(text) <= core.MaxMetadataBiographyBytes {
		return text
	}
	end := core.MaxMetadataBiographyBytes
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return strings.TrimSpace(text[:end])
}

func personIMDbID(values ...string) string {
	for _, value := range values {
		digits, found := strings.CutPrefix(value, "nm")
		if found && digits != "" && len(digits) <= maxIMDbDigits && allBytes(digits, isDigit) {
			return value
		}
	}
	return ""
}
