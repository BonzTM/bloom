package core

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrDownloadClientInUse reports a client that still has to send, or whose jobs need it.
	ErrDownloadClientInUse = errors.New("the download client has open downloads")
	// ErrDownloadPhase reports an action that the phase of a download does not allow now.
	ErrDownloadPhase = errors.New("the download is in another phase")
	// ErrDownloadRetry reports a failed download that cannot be sent again. Retry says why.
	ErrDownloadRetry = errors.New("the download cannot be sent again")
	// ErrDownloadOpen reports an open download of the same release at the same client.
	ErrDownloadOpen = errors.New("another download of the release is open at this client")
)

// DownloadPhase is what Bloom knows about the one job of a download (ADR 0018).
type DownloadPhase string

// The phases. A job that is seen with the mark always makes a download follow it.
const (
	// DownloadWaiting means that no job exists, and that Bloom sends it by itself.
	DownloadWaiting DownloadPhase = "waiting"
	// DownloadSending has an intent, and the call runs.
	DownloadSending DownloadPhase = "sending"
	// DownloadUnclear has an intent without a clear result, or waited in a restored backup.
	// Bloom looks for its mark and never sends it again. A person decides.
	DownloadUnclear DownloadPhase = "uncertain"
	// DownloadFollowing means that the client has the job.
	DownloadFollowing DownloadPhase = "following"
	// DownloadNotAccepted means that the client or the site refused for good.
	DownloadNotAccepted DownloadPhase = "failed"
	// DownloadGivenUp was ended by a person.
	DownloadGivenUp DownloadPhase = "given_up"
)

// Valid reports whether p belongs to the closed set.
func (p DownloadPhase) Valid() bool {
	switch p {
	case DownloadWaiting, DownloadSending, DownloadUnclear, DownloadFollowing, DownloadNotAccepted, DownloadGivenUp:
		return true
	default:
		return false
	}
}

// The reasons that the store itself gives. The others are those of the client or the site.
const (
	DownloadReasonInterrupted = "interrupted"
	DownloadReasonRestored    = "restored"
)

// KeepsReleaseRef is the one rule for how long the sealed reference to the file stays:
// as long as the download can be sent or retried.
func KeepsReleaseRef(phase DownloadPhase, job DownloadState) bool {
	return phase != DownloadGivenUp && (phase != DownloadFollowing || job != DownloadFinished)
}

// DownloadSubject is the movie, series, or episode whose page the search came from. It is
// empty after a free search.
type DownloadSubject struct {
	Kind    MediaKind `json:"kind,omitempty"`
	TMDBID  int64     `json:"tmdb_id,omitempty"`
	Name    string    `json:"name,omitempty"`
	Year    int       `json:"year,omitempty"`
	Season  *int      `json:"season,omitempty"`
	Episode *int      `json:"episode,omitempty"`
}

// DownloadRelease is what somebody chose in a search.
type DownloadRelease struct {
	SiteID, SiteName string
	Protocol         IndexerProtocol
	// Fingerprint is the same for the same release at the same site in each search.
	Fingerprint string
	Name        string
	Size        int64
	Title       DownloadSubject
	// SealedRef leads to the file. It never belongs into an answer or a log.
	SealedRef SecretText
	// Seeding is what the site asked for when somebody found it.
	Seeding Seeding
}

// TorrentHashes are the names of a torrent. A hybrid one has both.
type TorrentHashes struct{ One, Two string }

// DownloadLook is what the client said about the job the last time. It stays while the
// client is away.
type DownloadLook struct {
	// Number orders the looks at one client. A time cannot, because a restore can move the
	// records to a host whose clock is behind.
	Number int64 `json:"-"`
	// At is when the question was asked. It is zero before the first look.
	At    time.Time     `json:"-"`
	State DownloadState `json:"-"`
	// QueuePaused says that only the whole client is paused, and not this job.
	QueuePaused bool       `json:"queue_paused,omitempty"`
	ClientState string     `json:"client_state,omitempty"`
	Size        int64      `json:"size,omitempty"`
	Left        int64      `json:"left,omitempty"`
	Location    string     `json:"location,omitempty"`
	Failure     string     `json:"failure,omitempty"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	// Skipped is why the job could not be read. The rest is from the look before.
	Skipped DownloadSkip `json:"skipped,omitempty"`
}

// Download is one release for one client. It has one mark, and at most one job.
type Download struct {
	ID string
	// AccountID is who sent it. It is empty after the deletion of the account.
	AccountID, AccountName string
	ClientID               string
	ClientKind             DownloadClientKind
	ClientName             string
	// ClientGone is true after somebody removed the client.
	ClientGone bool
	Category   string
	Release    DownloadRelease
	Mark       DownloadMark
	// Replaces is the download that somebody ended to send this one.
	Replaces string

	Phase DownloadPhase
	// Reason is why it waits, failed, or is uncertain.
	Reason    string
	Tries     int
	NextTryAt time.Time
	// IntentAt is zero while no call was made that could have made a job.
	IntentAt time.Time
	Hashes   TorrentHashes
	JobID    string
	Look     DownloadLook

	// StalledAfter is the setting of the client.
	StalledAfter time.Duration
	// Idle is how long the job downloaded without a byte. ByteAt is the last look with fewer
	// missing bytes than the one before, and zero without one.
	Idle   time.Duration
	ByteAt time.Time
	// AbsentSince is the first look without the job, and zero when the last one had it. Missing
	// says that a later look did not have it either.
	AbsentSince time.Time
	Missing     bool
	// EndedAt is the first look that saw the client done with the job.
	EndedAt time.Time
	// HandledAt is when somebody dealt with what the job left.
	HandledAt  time.Time
	HandledHow DownloadHandling
	// RemovedAt is when a person had Bloom take the job out of its client. Its files are there.
	RemovedAt time.Time
	// FilesUnclear says that Bloom asked for its files to be deleted, and the answer got lost. The
	// job is gone, and nobody knows about the files.
	FilesUnclear bool
	// FilesGone says that the files went with the job, whoever dealt with the download later. It is
	// DownloadHandledByDeletion or DownloadHandledByTrash, or nothing.
	FilesGone DownloadHandling
	// Removal is one whose answer has not come. Its At is zero without one.
	Removal DownloadRemoval
	// Blocked says that nobody may send the release now.
	Blocked bool

	CreatedAt, UpdatedAt time.Time
}

// Open reports whether a second download of the same release at this client would be a
// double one.
func (d Download) Open() bool {
	switch d.Phase {
	case DownloadWaiting, DownloadSending, DownloadUnclear:
		return true
	case DownloadFollowing:
		return d.Look.State != DownloadFinished && d.Look.State != DownloadFailed && !d.Missing && d.RemovedAt.IsZero() && d.HandledAt.IsZero()
	default:
		return false
	}
}

const (
	// countedGap bounds the time that two looks can count. A longer one means that the client did
	// not answer, or that Bloom did not run, and nobody knows what the job did.
	countedGap = 30 * time.Second
	// MinDownloadStalledAfter is the shortest time that an operator can choose.
	MinDownloadStalledAfter = 15 * time.Minute
	// MaxDownloadStalledAfter is the longest one.
	MaxDownloadStalledAfter = 7 * 24 * time.Hour
	// leftoverAfter is how long the files of a finished job may lie at the client.
	leftoverAfter = 14 * 24 * time.Hour
	// DefaultDownloadStalledAfter is for a client without a choice.
	DefaultDownloadStalledAfter = time.Hour
)

// Stalled reports whether the client says that it downloads, and no byte came for a long time.
func (d Download) Stalled() bool {
	return d.Phase == DownloadFollowing && d.Look.State == DownloadDownloading && !d.Missing && d.RemovedAt.IsZero() && !d.ClientGone && d.Idle >= d.StalledAfter
}

// hasEnded reports whether the client is done with a job in this state, or holds it for a person.
func hasEnded(state DownloadState) bool {
	return state == DownloadFinished || state == DownloadFailed || state == DownloadNeedsAttention
}

// LeftoverFrom is the last end of a finished job whose files lie there for too long now.
func LeftoverFrom(now time.Time) time.Time { return now.Add(-leftoverAfter) }

// Leftover reports whether the job finished long ago, and nobody dealt with its files.
func (d Download) Leftover(now time.Time) bool {
	return d.Phase == DownloadFollowing && d.Look.State == DownloadFinished && !d.ClientGone && d.HandledAt.IsZero() &&
		!d.EndedAt.IsZero() && !d.EndedAt.After(LeftoverFrom(now))
}

// BeginsAnew reports whether the end of the job that Bloom knows, and what somebody did about it,
// say nothing about the job of this look. A new run can begin and end between two looks. A
// finished job that is only moved, checked, or unpacked again is no new one until it ends later.
func (d Download) BeginsAnew(jobID string, now DownloadLook) bool {
	before := d.Look
	known := before.EndedAt
	if known == nil && !d.EndedAt.IsZero() {
		known = &d.EndedAt
	}
	switch {
	case d.HandledHow == DownloadHandledByPause && !d.HandledAt.IsZero() && now.State == DownloadPaused && !now.QueuePaused:
		return false // It is as Bloom left it.
	case d.JobID != "" && jobID != d.JobID, known != nil && now.EndedAt != nil && now.EndedAt.After(*known):
		return true
	case hasEnded(now.State):
		return d.Missing && !hasEnded(before.State) && d.EndedAt.IsZero()
	}
	hadFinished := before.State == DownloadFinished || !hasEnded(before.State) && !d.EndedAt.IsZero()
	return !hadFinished || now.Left > 0 || now.State == DownloadDownloading
}

// pausedByBloom reports whether a look sees the pause whose answer was lost. Somebody else did it
// when Bloom saw the job go on after the turn.
func (d Download) pausedByBloom(before, now DownloadLook) bool {
	return d.Removal.Way == DownloadRemovalPauses && now.State == DownloadPaused && !now.QueuePaused && !now.At.Before(d.Removal.At) && !before.At.After(d.Removal.Until)
}

// Seen returns the download with what a later look says about its job.
func (d Download) Seen(jobID string, now DownloadLook) Download {
	before := d.Look
	bytes := now.Left < before.Left || before.Size == 0 && now.Size > 0
	switch {
	case d.JobID != "" && jobID != d.JobID, hasEnded(before.State) && !hasEnded(now.State): // It begins again.
		d.Idle = 0
	case bytes && !before.At.IsZero():
		d.Idle, d.ByteAt = 0, now.At
	case before.State == DownloadDownloading && now.State == DownloadDownloading:
		if gap := now.At.Sub(before.At); gap > 0 {
			d.Idle += min(gap, countedGap)
		}
	}
	if now.Location == "" {
		now.Location = before.Location // A person still has to find the files.
	}
	if d.BeginsAnew(jobID, now) {
		d.EndedAt, d.HandledAt, d.HandledHow = time.Time{}, time.Time{}, ""
	} else if now.EndedAt == nil {
		now.EndedAt = before.EndedAt // qBittorrent does not name it while it moves the files.
	}
	if hasEnded(now.State) && (d.EndedAt.IsZero() || d.EndedAt.After(now.At)) {
		d.EndedAt = now.At
	}
	if d.pausedByBloom(before, now) {
		d.HandledAt, d.HandledHow, d.Removal = now.At, DownloadHandledByPause, DownloadRemoval{}
	}
	d.JobID, d.Look, d.AbsentSince, d.Missing, d.RemovedAt = jobID, now, time.Time{}, false, time.Time{}
	d.FilesUnclear, d.FilesGone = false, ""
	return d
}

// Unread returns the download after a look that found its job and could not read it. What the
// last full look said stays.
func (d Download) Unread(now DownloadLook) Download {
	d.Look.Skipped, d.Look.At, d.Look.Number = now.Skipped, now.At, now.Number
	if d.Look.State == "" {
		d.Look.State = DownloadUnknown
	}
	d.AbsentSince, d.Missing = time.Time{}, false
	return d
}

// DownloadHandling says who or what dealt with a download.
type DownloadHandling string

// DownloadHandledByPerson is a person who chose Handled.
const DownloadHandledByPerson DownloadHandling = "person"

// DownloadHandledByPause is a job that Bloom paused and follows no more.
const DownloadHandledByPause DownloadHandling = "paused"

// DownloadHandledByDeletion is a job whose files are gone with it, because a person chose that.
const DownloadHandledByDeletion DownloadHandling = "files_deleted"

// DownloadHandledByTrash is the same, and the client keeps the files in its trash.
const DownloadHandledByTrash DownloadHandling = "files_trashed"

// DownloadView says who has to do something next. Each download is in exactly one view.
type DownloadView string

const (
	// DownloadViewAttention is uncertain, failed at the site or the client, stalled,
	// missing, removed with its files left, or left behind.
	DownloadViewAttention DownloadView = "attention"
	// DownloadViewRunning goes on by itself.
	DownloadViewRunning DownloadView = "running"
	// DownloadViewEnded is finished, given up, or handled, or the client that has its job was
	// removed.
	DownloadViewEnded DownloadView = "ended"
)

// Valid reports whether v belongs to the closed set.
func (v DownloadView) Valid() bool {
	return v == DownloadViewAttention || v == DownloadViewRunning || v == DownloadViewEnded
}

// DownloadFilter selects a page, the newest first. AfterID is the last one of the page before.
type DownloadFilter struct {
	Phase    DownloadPhase
	View     DownloadView
	AfterID  string
	PageSize int
	// At is now, for what is left behind.
	At time.Time
}

// DownloadReader reads the downloads.
type DownloadReader interface {
	GetDownload(ctx context.Context, id string) (Download, error)
	ListDownloads(ctx context.Context, filter DownloadFilter) ([]Download, error)
}

// TitleDownloadReader finds the downloads that were sent from the page of a title.
type TitleDownloadReader interface {
	// DownloadsOfTitle returns the newest first.
	DownloadsOfTitle(ctx context.Context, filter TitleDownloadFilter) ([]Download, error)
}

// TitleDownloadFilter chooses the downloads of one title.
type TitleDownloadFilter struct {
	Title TrailTitle
	// Seasons leaves out what is not ForSeasons.
	Seasons []int
	// OnlyOpen leaves out what is not Open, and what is at a client that somebody removed: Bloom
	// learns nothing about that any more.
	OnlyOpen bool
	// Limit is how many it returns at most, after the rest was left out.
	Limit int
}

// DownloadWriter does what a person asks for.
type DownloadWriter interface {
	// CreateDownload stores a download that waits. When an open one has the same release and
	// client, it returns that one and false. It returns ErrNotFound without the client, and
	// ErrDownloadClientChanged when the client has another kind.
	CreateDownload(ctx context.Context, download Download) (stored Download, created bool, err error)
	// ReplaceDownload gives up an uncertain one and stores its successor, both or none. It
	// returns ErrDownloadOpen when another download of the release is open.
	ReplaceDownload(ctx context.Context, next Download) error
	// RetryDownload ends a failed or missing one and stores its successor, both or none. It
	// returns ErrDownloadPhase when that one is neither any more, ErrDownloadRetry when a retry
	// cannot work, and ErrDownloadOpen when another download of the release is open.
	RetryDownload(ctx context.Context, next Download) error
	// GiveUpDownload ends one that waits, is uncertain, or failed.
	GiveUpDownload(ctx context.Context, id string, at time.Time) error
	// HandleDownload notes that somebody dealt with a job that ended or is missing, or whose
	// client is gone. It returns ErrDownloadPhase for another one. A second time changes nothing.
	HandleDownload(ctx context.Context, id string, how DownloadHandling, at time.Time) error
}

// DownloadClaim is the turn of one process with a waiting download. Until names it.
type DownloadClaim struct {
	ID        string
	At, Until time.Time
}

// DownloadIntent says that the call to the client starts now. At names it.
type DownloadIntent struct {
	ID        string
	At, Until time.Time
	Hashes    TorrentHashes
}

// DownloadOutcome is how a turn or a call ended.
type DownloadOutcome struct {
	Phase     DownloadPhase
	Reason    string
	Tries     int
	NextTryAt time.Time
	JobID     string
	// RefUseless says that the reference to the file leads nowhere any more: the site was
	// removed or moved, or it does not have the release.
	RefUseless bool
	// Hashes are those of a file that Bloom had and did not send. When the release is blocked,
	// its block learns them.
	Hashes TorrentHashes
	At     time.Time
}

// DueDownload is a download that waits for its next try.
type DueDownload struct{ ID, ClientID string }

// DownloadTurns gives each waiting download to one process at a time.
type DownloadTurns interface {
	// SettleDownloads makes uncertain what nobody may send: a call whose time is over, and
	// what was not sent in a backup that was restored.
	SettleDownloads(ctx context.Context, at time.Time) (int, error)
	// DueDownloads lists up to forEachClient of them for each client, the oldest first.
	DueDownloads(ctx context.Context, at time.Time, forEachClient int) ([]DueDownload, error)
	// ClaimDownload returns the download as it is now. What the caller knew before can be old,
	// because another process can have had a turn since. It returns false when somebody else
	// has the turn, or it waits no more.
	ClaimDownload(ctx context.Context, claim DownloadClaim) (Download, bool, error)
}

// DownloadSends keeps the intent and the result of each call.
type DownloadSends interface {
	// StartDownload stores the intent. It returns false when the turn is over, and
	// ErrReleaseBlocked when somebody blocked the release. Then nobody may call the client.
	StartDownload(ctx context.Context, claim DownloadClaim, intent DownloadIntent) (bool, error)
	// EndDownloadTurn ends a turn without a call: waiting again, or failed.
	EndDownloadTurn(ctx context.Context, claim DownloadClaim, outcome DownloadOutcome) error
	// EndDownloadSend stores the result of the call. A job that was seen meanwhile, and a
	// decision of a person, stay as they are. When the client can have the job, its next look
	// is due at once.
	EndDownloadSend(ctx context.Context, intent DownloadIntent, outcome DownloadOutcome) error
}

// FollowedClient is a client with downloads to look at.
type FollowedClient struct {
	ID string
	// Open is false when only ended downloads are left.
	Open bool
}

// DownloadLooks keeps what the clients say about the jobs.
type DownloadLooks interface {
	// FollowedClients lists the clients that can have a job. A download that was given up or
	// handled before givenUpAfter does not count.
	FollowedClients(ctx context.Context, givenUpAfter time.Time) ([]FollowedClient, error)
	// ClaimClientLook lets one process ask the client, and returns the number of the look.
	// The others get 0.
	ClaimClientLook(ctx context.Context, clientID string, at, next time.Time) (int64, error)
	// RecordDownloadJob stores a look at the job with a mark. An older look than the stored
	// one, and a mark that no download of this client has, change nothing.
	// Without a folder in the look, the last one stays.
	RecordDownloadJob(ctx context.Context, clientID string, mark DownloadMark, jobID string, look DownloadLook) error
	// MarkAbsentDownloads is for a look whose whole list is stored. It notes the jobs that were
	// not in it, and they are missing when an earlier look did not have them for this long. It
	// returns how many it changed.
	MarkAbsentDownloads(ctx context.Context, clientID string, look DownloadLook, missingAfter time.Duration) (int, error)
}
