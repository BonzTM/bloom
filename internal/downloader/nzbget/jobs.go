package nzbget

import (
	"cmp"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// forcePriority is from where on a job runs while everything else is paused.
const forcePriority = 900

// hidden is the kind of a job that somebody took out of the history. NZBGet keeps its name,
// also after the time for the history is over, but nothing about its files.
const hidden = "DUP"

var queueStates = map[string]core.DownloadState{
	"QUEUED": core.DownloadQueued, "FETCHING": core.DownloadQueued, "DOWNLOADING": core.DownloadDownloading, "PAUSED": core.DownloadPaused,
	"PP_QUEUED": core.DownloadProcessing, "LOADING_PARS": core.DownloadProcessing, "VERIFYING_SOURCES": core.DownloadProcessing,
	"REPAIRING": core.DownloadProcessing, "VERIFYING_REPAIRED": core.DownloadProcessing, "RENAMING": core.DownloadProcessing,
	"UNPACKING": core.DownloadProcessing, "MOVING": core.DownloadProcessing, "POST_UNPACK_RENAMING": core.DownloadProcessing,
	"EXECUTING_SCRIPT": core.DownloadProcessing, "PP_FINISHED": core.DownloadProcessing,
	"QS_QUEUED": core.DownloadProcessing, "QS_EXECUTING": core.DownloadProcessing,
}

// historyStates has the first half of the status, such as SUCCESS/UNPACK.
var historyStates = map[string]core.DownloadState{
	"SUCCESS": core.DownloadFinished, "WARNING": core.DownloadNeedsAttention, "FAILURE": core.DownloadFailed, "DELETED": core.DownloadFailed,
}

// entry is a job in the queue or in the history.
type entry struct {
	ID       int64 `json:"NZBID"`
	Kind     string
	NZBName  string
	Name     string // A hidden job has only this one.
	Status   string
	Category string
	Priority int `json:"MaxPriority"`
	DestDir  string
	FinalDir string

	FileSizeLo, FileSizeHi           int64
	RemainingSizeLo, RemainingSizeHi int64

	ParStatus, UnpackStatus, DeleteStatus string
	HistoryTime                           int64

	inQueue bool
}

func (e entry) mark() core.DownloadMark { return core.FindDownloadMark(cmp.Or(e.NZBName, e.Name)) }

func (e entry) state() core.DownloadState {
	if e.inQueue {
		return cmp.Or(queueStates[e.Status], core.DownloadUnknown)
	}
	word, _, _ := strings.Cut(e.Status, "/")
	return cmp.Or(historyStates[word], core.DownloadUnknown)
}

// unpackFailed is true when the files are still where they were downloaded.
func (e entry) unpackFailed() bool {
	return e.UnpackStatus == "FAILURE" || e.UnpackStatus == "PASSWORD" || e.UnpackStatus == "SPACE"
}

// location is the folder with the files. After a failed unpacking, FinalDir names a folder
// that never came to be. Otherwise it is from a script that moved the files.
func (e entry) location() string {
	if e.FinalDir != "" && !e.inQueue && !e.unpackFailed() {
		return e.FinalDir
	}
	return e.DestDir
}

// size puts both halves together. 16.4 writes the lower one of a hidden job with a sign.
func size(high, low int64) int64 { return high<<32 | int64(uint32(low)) } //nolint:gosec // The sign is a bit of the number here.

// Jobs reads the queue before the history, because a job moves from there to here. An entry
// of the history counts.
func (c *Client) Jobs(ctx context.Context) (core.DownloadJobs, error) {
	const operation = "jobs"
	var status struct{ DownloadPaused *bool }
	if err := c.call(ctx, operation, "status", nil, &status); err != nil {
		return core.DownloadJobs{}, downloader.WithDelivery(err, "")
	}
	if status.DownloadPaused == nil {
		return core.DownloadJobs{}, failure(operation, core.DownloadClientMalformed)
	}
	var found core.DownloadJobs
	at := map[string]int{}
	err := c.entries(ctx, operation, func(one entry, record json.RawMessage, broken bool) {
		if skip := skipped(one, record, broken); skip != nil {
			found.Skipped = append(found.Skipped, *skip)
			return
		}
		if one.mark() == "" {
			return // Somebody else's.
		}
		job := c.job(one, *status.DownloadPaused)
		if index, known := at[job.ID]; known {
			found.Jobs[index] = job
			return
		}
		at[job.ID] = len(found.Jobs)
		found.Jobs = append(found.Jobs, job)
	})
	if err != nil {
		return core.DownloadJobs{}, downloader.WithDelivery(err, "")
	}
	return found, nil
}

// entries reads each job of the queue, and then of the history with its hidden ones.
func (c *Client) entries(ctx context.Context, operation string, read func(one entry, record json.RawMessage, broken bool)) error {
	for _, place := range []struct {
		method   string
		argument any
	}{{"listgroups", 0}, {"history", true}} {
		var records []json.RawMessage
		if err := c.call(ctx, operation, place.method, []any{place.argument}, &records); err != nil {
			return err
		}
		for _, record := range records {
			var one entry
			broken := json.Unmarshal(record, &one) != nil
			one.inQueue = place.method == "listgroups"
			read(one, record, broken)
		}
	}
	return nil
}

// skipped returns why a job of Bloom cannot be read, or nothing.
func skipped(one entry, record json.RawMessage, broken bool) *core.SkippedDownloadJob {
	mark := one.mark()
	if broken {
		mark = core.FindDownloadMark(string(record))
	}
	var reason core.DownloadSkip
	switch {
	case mark == "":
		return nil
	case broken:
		reason = core.DownloadSkipUnreadable
	case one.ID <= 0:
		reason = core.DownloadSkipID
	case one.FileSizeHi < 0 || one.RemainingSizeHi < 0:
		reason = core.DownloadSkipSize
	default:
		return nil
	}
	return &core.SkippedDownloadJob{Mark: mark, Reason: reason}
}

// job knows that the whole queue is paused, because the jobs in it still say QUEUED then.
func (c *Client) job(one entry, paused bool) core.DownloadJob {
	shown := func(value string) string { return downloader.Shown(value, c.guard.HoldsSecret) }
	job := core.DownloadJob{
		ID: strconv.FormatInt(one.ID, 10), Mark: one.mark(), Name: shown(cmp.Or(one.NZBName, one.Name)), State: one.state(),
		Category: shown(one.Category), ClientState: shown(one.Status), Size: size(one.FileSizeHi, one.FileSizeLo),
		Left: size(one.RemainingSizeHi, one.RemainingSizeLo), Location: shown(one.location()), Archived: one.Kind == hidden,
	}
	if paused && job.State == core.DownloadQueued && one.Priority < forcePriority {
		job.State, job.QueuePaused = core.DownloadPaused, true
	}
	if !one.inQueue && one.HistoryTime > 0 {
		job.EndedAt = time.Unix(one.HistoryTime, 0).UTC()
	}
	return job
}
