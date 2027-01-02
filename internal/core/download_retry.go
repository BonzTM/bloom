package core

// DownloadRetry says whether a person can send a failed or missing download once more, and
// otherwise why not. It is empty for a download that is neither.
type DownloadRetry string

const (
	// DownloadRetryPossible makes one new job.
	DownloadRetryPossible DownloadRetry = "possible"
	// DownloadRetryClientRemoved means that the client is no longer registered.
	DownloadRetryClientRemoved DownloadRetry = "client_removed"
	// DownloadRetryReleaseGone means that nothing leads to the file any more: the site was
	// removed or moved, or does not have the release.
	DownloadRetryReleaseGone DownloadRetry = "release_gone"
	// DownloadRetryStillAtClient is a failed torrent. qBittorrent takes no torrent that it has,
	// so somebody has to remove that one first.
	DownloadRetryStillAtClient DownloadRetry = "still_at_client"
	// DownloadRetryBlocked means that somebody has to unblock the release first.
	DownloadRetryBlocked DownloadRetry = "blocked"
)

// DownloadHandledByRetry is a person who sent the release once more.
const DownloadHandledByRetry DownloadHandling = "retried"

// deletesFiles is true when a person was rid of a job with its files. They can still want the release
// once more.
func (h DownloadHandling) deletesFiles() bool {
	return h == DownloadHandledByDeletion || h == DownloadHandledByTrash
}

// Retry reports what a retry of this download would meet.
func (d Download) Retry() DownloadRetry {
	failedJob := d.Phase == DownloadFollowing && (d.Look.State == DownloadFailed || d.Missing && d.Look.State != DownloadFinished)
	switch {
	case d.Phase != DownloadNotAccepted && (!failedJob || !d.HandledAt.IsZero() && !d.HandledHow.deletesFiles()):
		return ""
	case d.ClientGone:
		return DownloadRetryClientRemoved
	case d.Release.SealedRef == (SecretText{}):
		return DownloadRetryReleaseGone
	case d.Blocked:
		return DownloadRetryBlocked
	case failedJob && d.ClientKind == DownloadClientQBittorrent && d.AbsentSince.IsZero() && d.RemovedAt.IsZero():
		return DownloadRetryStillAtClient
	default:
		return DownloadRetryPossible
	}
}
