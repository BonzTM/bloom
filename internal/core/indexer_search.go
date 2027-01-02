package core

import (
	"context"
	"errors"
	"time"
)

// IndexerLimitPeriod is the time that a daily limit covers, back from each moment.
const IndexerLimitPeriod = 24 * time.Hour

// ErrIndexerNoSearch reports that the site offers no search that fits what is wanted.
var ErrIndexerNoSearch = errors.New("the indexer site offers no search for this")

// ReleaseKind is what a search is for.
type ReleaseKind string

// The kinds of searches. A search for a text is for anything.
const (
	ReleaseText   ReleaseKind = "text"
	ReleaseMovie  ReleaseKind = "movie"
	ReleaseSeries ReleaseKind = "series"
)

// ReleaseQuery is what a person looks for. Each site is asked in the way that it offers.
type ReleaseQuery struct {
	Kind ReleaseKind
	// Text is the text, or the title of the movie or series.
	Text string
	// Year is of the movie or series, and 0 when it is not known. Only a movie is looked for
	// with its year.
	Year int
	// The IDs are empty when they are not known.
	IMDbID, TMDBID, TVDBID string
	// Season and Episode narrow a search for a series. An episode needs its season.
	Season, Episode *int
}

// IndexerUseKind is a kind of call with its own daily limit.
type IndexerUseKind string

// The calls that count. A test and the light check do not.
const (
	IndexerUseSearch IndexerUseKind = "search"
	IndexerUseFetch  IndexerUseKind = "fetch"
	// IndexerUseLook is a look whether the site still knows its account. It has no daily
	// limit, and is stored so that all processes know when the last one was.
	IndexerUseLook IndexerUseKind = "look"
	// IndexerUseSignIn is a password that Bloom has sent, and IndexerUseUnsure the same one
	// until the site has taken it. Both are stored before the call, so a process that dies
	// leaves them behind.
	IndexerUseSignIn IndexerUseKind = "signin"
	IndexerUseUnsure IndexerUseKind = "signin_unsure"
)

// IndexerUse is one call that counts for a daily limit.
type IndexerUse struct {
	ID     string
	SiteID string
	Kind   IndexerUseKind
	At     time.Time
}

// IndexerSiteUses counts the calls of all processes. Only who has the turn of the site adds
// one, so nobody else adds one between the question and the call.
type IndexerSiteUses interface {
	// IndexerLimitUntil returns when one more call fits under the limit, or the zero time
	// when it does now.
	IndexerLimitUntil(ctx context.Context, siteID string, kind IndexerUseKind, limit int, now time.Time) (time.Time, error)
	AddIndexerUse(ctx context.Context, use IndexerUse) error
	// IndexerUsedSince reports whether the site had such a call after a time, which is not
	// longer ago than IndexerLimitPeriod.
	IndexerUsedSince(ctx context.Context, siteID string, kind IndexerUseKind, since time.Time) (bool, error)
	// RemoveIndexerUse takes back a call that was not made.
	RemoveIndexerUse(ctx context.Context, id string) error
}
