package core

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// DownloadClientKind is a program that downloads files. Radarr and Sonarr are download
// managers instead: they choose releases and give them to a program like this.
type DownloadClientKind string

// The download clients of spec 0005.
const (
	DownloadClientSABnzbd     DownloadClientKind = "sabnzbd"
	DownloadClientNZBGet      DownloadClientKind = "nzbget"
	DownloadClientQBittorrent DownloadClientKind = "qbittorrent"
)

// DownloadMark is a unique code for one download. It is in the name of the job, or in a
// tag, so that Bloom finds its jobs without an ID and never touches those of others.
type DownloadMark string

const downloadMarkPrefix = "bloom-"

var (
	downloadMarkCode = base32.StdEncoding.WithPadding(base32.NoPadding)
	// A mark ends at the next character that no mark has.
	downloadMark = regexp.MustCompile(`(?:^|[^A-Za-z0-9-])(` + downloadMarkPrefix + `[a-z2-7]{26})(?:$|[^A-Za-z0-9-])`)
)

// NewDownloadMark makes a mark of 128 random bits.
func NewDownloadMark() (DownloadMark, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("make a download mark: %w", err)
	}
	return DownloadMark(downloadMarkPrefix + strings.ToLower(downloadMarkCode.EncodeToString(random))), nil
}

// Valid reports whether m is a whole mark and nothing else.
func (m DownloadMark) Valid() bool { return FindDownloadMark(string(m)) == m && m != "" }

// FindDownloadMark returns the mark in a text. A text with two different marks has none,
// because nobody can say which one counts.
func FindDownloadMark(text string) DownloadMark {
	var found DownloadMark
	for rest := text; ; {
		at := downloadMark.FindStringSubmatchIndex(rest)
		if at == nil {
			return found
		}
		mark := DownloadMark(rest[at[2]:at[3]])
		if found != "" && found != mark {
			return ""
		}
		found, rest = mark, rest[at[3]:]
	}
}

// DownloadState is what a job does, in the words of Bloom.
type DownloadState string

// The states of the table in docs/research/indexers-and-download-clients.md.
const (
	DownloadQueued         DownloadState = "queued"
	DownloadDownloading    DownloadState = "downloading"
	DownloadPaused         DownloadState = "paused"
	DownloadProcessing     DownloadState = "processing"
	DownloadFinished       DownloadState = "finished"
	DownloadNeedsAttention DownloadState = "needs_attention"
	DownloadFailed         DownloadState = "failed"
	// DownloadUnknown is a state that Bloom does not know. ClientState has its word.
	DownloadUnknown DownloadState = "unknown"
)

// DownloadJobRef names one job of Bloom. Both must match: a client can use an ID again,
// and a mark can be in the name of a second job.
type DownloadJobRef struct {
	ID   string
	Mark DownloadMark
}

// DownloadJob is one job with a mark of Bloom.
type DownloadJob struct {
	DownloadJobRef
	Name     string
	State    DownloadState
	Category string
	// QueuePaused says that it is paused only because the whole client is. It goes on together with
	// the others.
	QueuePaused bool
	// ClientState is the word of the client, for the reader.
	ClientState string
	// Size and Left are in bytes. A client can round them. A queued job whose Left goes down
	// from one answer to the next downloads: SABnzbd does not tell those that wait from
	// those that get a part beside the first one. So "queued" can be less than the truth.
	Size, Left int64
	// Location is the folder of the job at the client, or its only file. It is empty while
	// the client does not say it.
	Location string
	// Failure is why the client gave up, in its words.
	Failure string
	// EndedAt is zero until the job finished or failed.
	EndedAt time.Time
	// Archived jobs are out of the history that the client shows first.
	Archived bool
}

// DownloadSkip is why one job could not be read.
type DownloadSkip string

// The reasons to skip a job.
const (
	DownloadSkipUnreadable DownloadSkip = "unreadable"
	DownloadSkipID         DownloadSkip = "no_id"
	DownloadSkipSize       DownloadSkip = "invalid_size"
)

// SkippedDownloadJob is a job of Bloom that the client described in a broken way.
type SkippedDownloadJob struct {
	Mark   DownloadMark
	Reason DownloadSkip
}

// DownloadJobs is what a client says about the jobs of Bloom.
type DownloadJobs struct {
	Jobs []DownloadJob
	// Skipped jobs exist, so they are not missing. They never fail the others.
	Skipped []SkippedDownloadJob
}

// DownloadClientInfo is what a client says about itself.
type DownloadClientInfo struct {
	Version    string
	Categories []string
	// Refuses is why Add refuses every release for now, or nothing. The connection works.
	Refuses DownloadClientReason
}

// DownloadFile is one file of a job.
type DownloadFile struct {
	// Path is the whole path at the client. An unfinished file can have an ending more on the
	// disk, such as .!qB.
	Path string
	Size int64
}

// DownloadAddition is one release for a client: a file, or a magnet link for a client of
// torrents.
type DownloadAddition struct {
	// Name is the title for the reader. A client can change or shorten it.
	Name     string
	Mark     DownloadMark
	Category string
	File     []byte
	Magnet   SecretText
}

// DownloadClientReader asks a client without changing anything.
type DownloadClientReader interface {
	// Test checks the connection, the credential with all its rights, the version, and
	// that the category exists. The error is a *DownloadClientError with the reason.
	Test(ctx context.Context, category string) (DownloadClientInfo, error)
	// Jobs lists the jobs with a mark of Bloom, and nobody else's. A job can be absent from
	// one answer while the client moves it, so absence counts only after some minutes.
	//
	// The mark tells which job is which. The ID of a job can change once: qBittorrent gives
	// one of its torrents a new ID when the data of a magnet link comes. Store the new one.
	Jobs(ctx context.Context) (DownloadJobs, error)
}

// DownloadFileLister is a client that knows which files belong to a job. Others can lie in
// the same folder.
type DownloadFileLister interface {
	Files(ctx context.Context, job DownloadJobRef) ([]DownloadFile, error)
}

// DownloadClientWriter changes the jobs of Bloom.
type DownloadClientWriter interface {
	// Add gives a release to the client once, and returns the ID of its job. An error says
	// with Delivery whether the job can exist. Nobody may repeat an uncertain one.
	Add(ctx context.Context, addition DownloadAddition) (string, error)
	// Remove takes a job out of the client, and its files stay. It reads the job again and
	// compares the ID and the mark directly before.
	//
	// The client can change between these two calls, because no client does both in one.
	// The job can end or move to the history then: the client refuses, or removes the same
	// job there. Somebody can take the mark off: it is still the job with this ID that
	// Bloom saw a moment ago. In no case does a file go.
	//
	// A client that cannot keep the files of this job refuses with CannotKeepFiles.
	Remove(ctx context.Context, job DownloadJobRef) error
}

// DownloadPauser is a client that stops a job in place of its removal, because it cannot
// remove the job and keep the files.
type DownloadPauser interface {
	// Pause stops a job that waits or downloads. One that ended, also meanwhile, stays as it is,
	// and the error is JobChanged. It reads the job again and compares the ID and the mark directly before, as Remove does. Without
	// an error, the job has really stopped. That can take some seconds.
	Pause(ctx context.Context, job DownloadJobRef) error
}

// DownloadDelivery says whether a job can exist after Add failed.
type DownloadDelivery string

const (
	// DownloadNotSent means that the client never got the call.
	DownloadNotSent DownloadDelivery = "not_sent"
	// DownloadRefused means that the client itself refused the job, in its own words. An error
	// of a gateway before it is uncertain.
	DownloadRefused DownloadDelivery = "refused"
	// DownloadUncertain means that the client can have the job. Only its mark can tell.
	DownloadUncertain DownloadDelivery = "uncertain"
)

// DownloadClientReason is why a call to a download client failed.
type DownloadClientReason string

// The reasons. The first five are the ones of DL-3 in spec 0005.
const (
	DownloadClientWrongKey        DownloadClientReason = "wrong_key"
	DownloadClientWrongLogin      DownloadClientReason = "wrong_login"  // a user and a password
	DownloadClientAddOnlyKey      DownloadClientReason = "add_only_key" // such as the NZB key of SABnzbd
	DownloadClientOldVersion      DownloadClientReason = "old_version"
	DownloadClientUnknownCategory DownloadClientReason = "unknown_category"
	// DownloadClientHostRefused is a client that does not accept the host name of its address.
	DownloadClientHostRefused  DownloadClientReason = "host_refused"
	DownloadClientAccessDenied DownloadClientReason = "access_denied"
	// DownloadClientBanned is a client that refuses Bloom for some time, after too many wrong
	// passwords.
	DownloadClientBanned DownloadClientReason = "banned"
	// DownloadClientMergesTrackers is a client that would add the trackers of a release to a
	// torrent that is there already, also to one of somebody else.
	DownloadClientMergesTrackers DownloadClientReason = "merges_trackers"
	// DownloadClientAlreadyThere is a torrent that the client has, and that is not from Bloom.
	DownloadClientAlreadyThere DownloadClientReason = "already_there"
	DownloadClientUnreachable  DownloadClientReason = "unreachable"
	DownloadClientTimeout      DownloadClientReason = "timeout"
	// DownloadClientBlocked is an address that Bloom refuses. Detail has the rule.
	DownloadClientBlocked DownloadClientReason = "blocked_address"
	// DownloadClientMalformed is an answer that is not from this kind of client.
	DownloadClientMalformed DownloadClientReason = "malformed"
	// DownloadClientUnavailable is a failure inside the client.
	DownloadClientUnavailable DownloadClientReason = "unavailable"
	// DownloadClientRejected is a clear refusal of a job.
	DownloadClientRejected DownloadClientReason = "rejected"
	// DownloadClientJobGone is a job that the client does not have.
	DownloadClientJobGone DownloadClientReason = "job_gone"
	// DownloadClientJobChanged is a job with this ID and another mark, or one that moved
	// during the call.
	DownloadClientJobChanged DownloadClientReason = "job_changed"
	// DownloadClientCannotKeepFiles is a job that the client can only remove with its files.
	DownloadClientCannotKeepFiles DownloadClientReason = "cannot_keep_files"
)

// DownloadClientError is safe to log and to show. It has no text of the client, because
// that can repeat a credential.
type DownloadClientError struct {
	Kind      DownloadClientKind
	Operation string
	Reason    DownloadClientReason
	// Detail is more of the reason in the words of Bloom, such as why a version is too old.
	Detail string
	// Delivery is set for Add only.
	Delivery DownloadDelivery
	// Err has no address and no text of the client.
	Err error
}

func (e *DownloadClientError) Error() string {
	parts := []string{string(e.Kind) + " " + e.Operation, string(e.Reason), string(e.Delivery), e.Detail}
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), ": ")
}

func (e *DownloadClientError) Unwrap() error { return e.Err }
