package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// ReleaseSearchTime is how long each site has for its answer, with the wait for its turn.
	// A search must end within 30 seconds for who waits at the page, which asks once a
	// second. So the sites have a little less.
	ReleaseSearchTime = 28 * time.Second
	// ReleaseSearchGrace is the time to store an answer, 40 seconds after the start. A site that is not finished after
	// both counts as stopped, because the process that asked it is gone.
	ReleaseSearchGrace = 12 * time.Second
	// ReleaseLifetime is how long the results and the text of a search stay.
	ReleaseLifetime = 24 * time.Hour
	// ReleaseSearchMemory is how long Bloom still knows that there was a search.
	ReleaseSearchMemory = 7 * 24 * time.Hour
	// MaxRunningReleaseSearches is how many searches one account can run at once.
	MaxRunningReleaseSearches = 3
	// releasesPerSite is the room for the numbers of one site. A site gives at most 100.
	releasesPerSite = 1000
)

// ErrTooManyReleaseSearches reports that the account already runs as many as it may.
var ErrTooManyReleaseSearches = errors.New("the account runs too many searches at once")

// ReleaseSearchState is how far the search at one site is.
type ReleaseSearchState string

// The states. Only ReleaseSearchDone and ReleaseSearchFailed come from a call to the site. The
// others say why Bloom made none, or stopped.
const (
	ReleaseSearchRunning ReleaseSearchState = "searching"
	ReleaseSearchDone    ReleaseSearchState = "done"
	ReleaseSearchFailed  ReleaseSearchState = "failed"
	// ReleaseSearchWaits and ReleaseSearchLimit have an end.
	ReleaseSearchWaits ReleaseSearchState = "waits"
	ReleaseSearchLimit ReleaseSearchState = "daily_limit"
	// ReleaseSearchNone means that the site offers no search for this.
	ReleaseSearchNone ReleaseSearchState = "no_search"
	// ReleaseSearchBusy means that other calls to the site took the whole time.
	ReleaseSearchBusy ReleaseSearchState = "busy"
	// ReleaseSearchStopped means that the module or the site went off or changed, or that
	// Bloom stopped.
	ReleaseSearchStopped ReleaseSearchState = "stopped"
)

// ByBloom tells that the state does not come from the site.
func (s ReleaseSearchState) ByBloom() bool { return s != ReleaseSearchDone && s != ReleaseSearchFailed }

// ReleaseSearch is one search of an account at all sites that were on.
type ReleaseSearch struct {
	ID        string
	AccountID string
	Query     ReleaseQuery
	CreatedAt time.Time
	EndsAt    time.Time
	Sites     []ReleaseSearchSite
}

// ReleaseSearchSite is what came of the search at one site.
type ReleaseSearchSite struct {
	// Position is the place of the site in the search.
	Position int
	SiteID   string
	SiteName string
	State    ReleaseSearchState
	// Reason and Host say why it failed or waits.
	Reason, Host string
	// Until is the end of a wait or a limit.
	Until *time.Time
	// Found is the number of results, and Skipped counts those that could not be used.
	Found   int
	Skipped map[IndexerSkip]int
}

// StoredRelease is a result with what only the page needs.
type StoredRelease struct {
	FoundRelease

	Categories     []int
	Seeders, Peers *int
}

// ReleaseNumber is the number of a result in its search.
func ReleaseNumber(position, index int) int { return position*releasesPerSite + index }

// ReleaseID names a result by its search, so that Bloom knows an old one after it is gone.
func ReleaseID(searchID string, number int) string { return searchID + "." + strconv.Itoa(number) }

// ParseReleaseID returns the search and the number of a result.
func ParseReleaseID(id string) (searchID string, number int, err error) {
	searchID, text, _ := strings.Cut(id, ".")
	number, err = strconv.Atoi(text)
	if err != nil || number < 0 || !ValidID(searchID) || ReleaseID(searchID, number) != id {
		return "", 0, fmt.Errorf("release ID: %w", ErrInvalidArgument)
	}
	return searchID, number, nil
}

// ReleaseSearchWriter keeps the searches.
type ReleaseSearchWriter interface {
	// CreateReleaseSearch returns ErrTooManyReleaseSearches when the account already runs
	// MaxRunningReleaseSearches.
	CreateReleaseSearch(ctx context.Context, search ReleaseSearch) error
	// FinishReleaseSearchSite stores the results and the state in one step. It does nothing
	// for a site that is finished already.
	FinishReleaseSearchSite(ctx context.Context, searchID string, site ReleaseSearchSite, results []StoredRelease) error
	// ForgetReleaseSearches removes what is too old at now.
	ForgetReleaseSearches(ctx context.Context, now time.Time) error
}

// ReleaseCursor is the last result of a page.
type ReleaseCursor struct {
	PublishedAt time.Time
	Number      int
}

// ReleaseSearchReader reads the searches, also those of other accounts.
type ReleaseSearchReader interface {
	GetReleaseSearch(ctx context.Context, id string) (ReleaseSearch, error)
	// ListReleases returns results, the newest first and those without a date last. After is
	// nil for the first page.
	ListReleases(ctx context.Context, searchID string, after *ReleaseCursor, pageSize int) ([]StoredRelease, error)
	GetRelease(ctx context.Context, searchID string, number int) (StoredRelease, error)
}
