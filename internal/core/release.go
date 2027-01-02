package core

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrReleaseExpired reports a result whose time is over. Its search can run again.
	ErrReleaseExpired = errors.New("the result of the search has expired")
	// ErrReleaseMoved reports a reference that does not open any more: its site has another
	// scheme, host, or port now, or Bloom has another secret key. After a new key of the
	// site, most references go on with the new one. A few hold the old one in a form that
	// Bloom cannot replace, and give this error too.
	ErrReleaseMoved = errors.New("the reference of the release belongs to another address of its site")
)

// WantedTitle is the movie or series that a search was for. It comes from the stored search.
type WantedTitle struct {
	Kind   MediaKind
	TMDBID int64
	// Name and Year are empty when the search had only the ID.
	Name string
	Year int
	// Season and Episode are nil for a movie, and for a search that was not narrowed to one.
	Season, Episode *int
}

// FoundRelease is one result of a search. It has no link and no secret.
type FoundRelease struct {
	ID string
	// AccountID is who searched. Only this account may see or use the result.
	AccountID string
	SiteID    string
	SiteName  string
	// Protocol tells Usenet from torrents.
	Protocol IndexerProtocol
	Title    string
	// Size is in bytes, and 0 when the site does not say it.
	Size int64
	// PublishedAt is zero when the site does not say it.
	PublishedAt time.Time
	FoundAt     time.Time
	// Wanted is the title of the title page. It is empty for a search without one.
	Wanted WantedTitle
	// Fingerprint is the same for the same release at the same site in each search. It is a
	// keyed hash, because the name of a release at its site can hold a key.
	Fingerprint string
	Ref         ReleaseRef
	// Seeding is what the site asks of who downloads it.
	Seeding Seeding
}

// ReleaseRef leads to the file of a release. It is sealed, and only the indexers module can
// open it. It is bound to its site and to the scheme, host, and port that the site had.
//
// Only the job of a download may keep one for longer than the result, for a retry or for a
// client that is away. It must go away together with the job. It never belongs into an
// answer, a log, or an export.
type ReleaseRef struct {
	SiteID string
	// Sealed has the bytes as they are. SecretText keeps them out of every text form.
	Sealed SecretText `json:"-"`
}

// ReleaseSource gives the results of searches and their files to other modules.
type ReleaseSource interface {
	// FindRelease returns a result of a search of this account. It returns ErrReleaseExpired 24
	// hours after the search, and ErrNotFound for an unknown ID and for what somebody else
	// found, also when that is expired.
	FindRelease(ctx context.Context, accountID, id string) (FoundRelease, error)
	// FetchRelease gets the file, or the magnet link that the site has instead. It waits for
	// the turn of the site, and counts for its daily limit of files. It ends with the time
	// limit of ctx, also while it waits, and after one minute without a limit. The error is
	// then the one of ctx, or ErrIndexerBusy when the minute ended before the turn came.
	//
	// The file can have 100 MiB, and nothing bounds how many a caller holds. So keep Data only
	// for the one call that hands it on, drop it before the next FetchRelease, and never
	// store or copy it.
	//
	// Without a call, it returns an *IndexerPauseError with the end of a wait or a limit,
	// ErrIndexerSiteOff, ErrReleaseMoved, ErrNotFound for a removed site, or ErrModuleOff. ErrIndexerSiteChanged
	// means that somebody changed the site at the same moment, so a later try can work. A
	// failed call is an *IndexerError. Its kind tells what a later try can do:
	//   - IndexerGone is final.
	//   - IndexerMalformed, IndexerTooLarge, and IndexerBlocked concern this file or its link.
	//     Only a person should try again, such as after a change of the allowed hosts.
	//   - IndexerUnauthorized, IndexerLimited, IndexerUnavailable, IndexerTimeout, and
	//     IndexerRejected concern the site or its settings. A later try can work. An
	//     IndexerTimeout with the reason IndexerSlowPage concerns this file, as above.
	FetchRelease(ctx context.Context, ref ReleaseRef) (IndexerFile, error)
}
