package core

import (
	"context"
	"errors"
	"time"
)

// ErrReleaseBlocked reports a release that somebody said must not be sent again.
var ErrReleaseBlocked = errors.New("the release is blocked")

// DownloadReasonBlocked is why a download failed whose release is blocked. Bloom can know a
// torrent of another site only when it has the file.
const DownloadReasonBlocked = "release_blocked"

// DownloadHandledByBlock is a person who blocked the release.
const DownloadHandledByBlock DownloadHandling = "blocked"

// BlockedRelease is a release that nobody may send until somebody unblocks it.
type BlockedRelease struct {
	ID string
	// Fingerprint is the one of DownloadRelease. It never belongs into an answer.
	Fingerprint string
	// Hashes find the same torrent at another site. They are empty while Bloom never had the
	// file, and for Usenet.
	Hashes         TorrentHashes
	Name, SiteName string
	Protocol       IndexerProtocol
	// AccountID is who blocked it. It is empty after the deletion of the account.
	AccountID, AccountName string
	BlockedAt              time.Time
}

// BlockedReleaseCursor is the last one of the page before. Somebody can unblock it meanwhile.
type BlockedReleaseCursor struct {
	BlockedAt time.Time
	ID        string
}

// BlockedReleases keeps the releases that nobody may send.
type BlockedReleases interface {
	// BlockRelease returns the stored one, and false when the release was blocked before.
	BlockRelease(ctx context.Context, release BlockedRelease) (BlockedRelease, bool, error)
	// BlockDownload blocks the release of a download. One that waits, failed, is
	// missing or was removed is handled with it. In another phase it stays as it is.
	BlockDownload(ctx context.Context, downloadID string, release BlockedRelease) (BlockedRelease, bool, error)
	// ListBlockedReleases returns the newest first. Without after, it begins with the first page.
	ListBlockedReleases(ctx context.Context, after *BlockedReleaseCursor, pageSize int) ([]BlockedRelease, error)
	// UnblockRelease returns ErrNotFound for an unknown ID.
	UnblockRelease(ctx context.Context, id string) error
	// BlockedFingerprints returns those of the given ones that are blocked.
	BlockedFingerprints(ctx context.Context, fingerprints []string) ([]string, error)
}

// EndsWithBlock reports whether a person who blocks the release of this download has dealt with
// the download too. The files of a job that finished and is still at its client are there to use.
func (d Download) EndsWithBlock() bool {
	removed := d.Phase == DownloadFollowing && !d.RemovedAt.IsZero() && d.HandledAt.IsZero()
	return d.Phase == DownloadWaiting || d.Retry() != "" || removed
}
