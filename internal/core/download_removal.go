package core

import (
	"context"
	"errors"
	"time"
)

// ErrDownloadRemovalChanged reports that the job is not as it was when somebody was asked.
var ErrDownloadRemovalChanged = errors.New("the job has changed since the question about its removal")

// DownloadRemovalWay is what Bloom can do with a job that a person wants to be rid of. None of
// them deletes a file.
type DownloadRemovalWay string

const (
	// DownloadRemovalKeepsFiles takes the job out of the client.
	DownloadRemovalKeepsFiles DownloadRemovalWay = "keep_files"
	// DownloadRemovalPauses stops the job where it is, because the client would delete what it has.
	DownloadRemovalPauses DownloadRemovalWay = "pause"
)

// Valid reports whether w belongs to the closed set.
func (w DownloadRemovalWay) Valid() bool {
	return w == DownloadRemovalKeepsFiles || w == DownloadRemovalPauses
}

// DownloadRemovalRefusal is why Bloom can do nothing with a job for now.
type DownloadRemovalRefusal string

const (
	// DownloadRemovalDeletesFolder is a client that can delete the whole folder with the job,
	// also what others have put there.
	DownloadRemovalDeletesFolder DownloadRemovalRefusal = "deletes_folder"
	// DownloadRemovalBusy is a job that the client checks, unpacks, or moves now.
	DownloadRemovalBusy DownloadRemovalRefusal = "busy"
	// DownloadRemovalUnsupported is a kind of client whose jobs Bloom cannot remove.
	DownloadRemovalUnsupported DownloadRemovalRefusal = "unsupported"
)

// DownloadRemovalPlan is what a person has to know before they decide. Either Way or Refusal is
// set.
type DownloadRemovalPlan struct {
	Way     DownloadRemovalWay
	Refusal DownloadRemovalRefusal
	Size    int64
	// Folder is where the files are. It is empty when the client does not say it.
	Folder string
	// Inside says that the files are in a folder with the name of the job inside of Folder.
	Inside bool
}

// DownloadRemovalPlanner is a client that says what the removal of a job would mean. It reads
// the job again, compares the ID and the mark, and changes nothing.
type DownloadRemovalPlanner interface {
	PlanRemoval(ctx context.Context, job DownloadJobRef) (DownloadRemovalPlan, error)
}

// DownloadRemoval is the turn of one removal. It is stored before the call, so that nobody
// repeats one whose answer was lost.
type DownloadRemoval struct {
	ID  string
	Way DownloadRemovalWay
	// At is when it began, and Until when the turn ends by itself.
	At, Until time.Time
}

// DownloadRemovalState is where a removal without an answer stands.
type DownloadRemovalState string

const (
	// DownloadRemovalRuns still has its turn.
	DownloadRemovalRuns DownloadRemovalState = "running"
	// DownloadRemovalUnclear waits for a look at the client.
	DownloadRemovalUnclear DownloadRemovalState = "unclear"
	// DownloadRemovalFailed means that the client still has the job after the turn.
	DownloadRemovalFailed DownloadRemovalState = "failed"
)

// RemovalState returns nothing for a download without a removal that waits.
func (d Download) RemovalState(now time.Time) DownloadRemovalState {
	switch {
	case d.Removal.At.IsZero():
		return ""
	case d.Look.At.After(d.Removal.Until):
		return DownloadRemovalFailed
	case now.Before(d.Removal.Until):
		return DownloadRemovalRuns
	default:
		return DownloadRemovalUnclear
	}
}

// JobRef names the job of a download for its client.
func (d Download) JobRef() DownloadJobRef { return DownloadJobRef{ID: d.JobID, Mark: d.Mark} }

// Removable reports whether the client has a job that Bloom can ask it to remove. The client
// decides what is possible with it.
func (d Download) Removable(now time.Time) bool {
	return d.Phase == DownloadFollowing && d.JobID != "" && !d.ClientGone && !d.Missing && d.RemovedAt.IsZero() && d.RemovalState(now) != DownloadRemovalRuns
}

// OlderThanItsRemoval reports whether a look began before Bloom removed or paused the job. It
// still has the job as it was.
func (d Download) OlderThanItsRemoval(look DownloadLook) bool {
	paused := d.HandledHow == DownloadHandledByPause && !look.At.After(d.HandledAt)
	return paused || !look.At.After(d.RemovedAt)
}

// DownloadRemovals stores what people ask for and what came of it.
type DownloadRemovals interface {
	// BeginDownloadRemoval returns ErrDownloadPhase when the download has no job that can be
	// removed, and while another removal has its turn.
	BeginDownloadRemoval(ctx context.Context, removal DownloadRemoval) error
	// EndDownloadRemoval is for a clear answer: worked says whether the client did it. Without an
	// answer, nobody calls this, and the next look at the client tells.
	EndDownloadRemoval(ctx context.Context, removal DownloadRemoval, worked bool, at time.Time) error
	// HurryDownloadLook makes the next look at the client of a download due.
	HurryDownloadLook(ctx context.Context, downloadID string, at time.Time) error
}
