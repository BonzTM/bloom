package nzbget

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// pauseLooks is how often Pause looks, a second apart. A part comes in less time than that.
const pauseLooks = 15

// Add gives NZBGet an NZB file. A file that is none becomes a failed job, which Jobs shows.
func (c *Client) Add(ctx context.Context, addition core.DownloadAddition) (string, error) {
	const operation = "add"
	name := downloader.JobName(core.DownloadClientNZBGet, addition.Name, addition.Mark)
	if len(addition.File) == 0 || !addition.Mark.Valid() || core.FindDownloadMark(name) != addition.Mark || c.guard.HoldsSecret(name) {
		return "", fmt.Errorf("nzbget addition: %w", core.ErrInvalidArgument)
	}
	if err := c.checkCategory(ctx, operation, addition.Category); err != nil {
		return "", downloader.WithDelivery(err, core.DownloadNotSent)
	}
	// Without FORCE, NZBGet does not download a release that it had before, and a person who
	// sends one again would only get a deleted job.
	arguments := []any{
		name + ".nzb", base64.StdEncoding.EncodeToString(addition.File), addition.Category,
		0, false, false, // the priority, at the top, paused
		"", 0, "FORCE",
		[]any{}, // the key and score of duplicates, their mode, parameters
	}
	var id int64
	if err := c.call(ctx, operation, "append", arguments, &id); err != nil {
		return "", err
	}
	if id <= 0 {
		// Its disk is full, for example. But a script of the operator can also have taken the
		// file, and NZBGet can find it later in its folder.
		unclear := failure(operation, core.DownloadClientUnavailable)
		unclear.Delivery, unclear.Err = core.DownloadUncertain, errNoNumber
		return "", unclear
	}
	return strconv.FormatInt(id, 10), nil
}

// checkCategory exists because NZBGet takes an unknown category without a word.
func (c *Client) checkCategory(ctx context.Context, operation, category string) error {
	if category == "" {
		return nil
	}
	categories, err := c.categories(ctx, operation)
	if err != nil {
		return err
	}
	if !slices.Contains(categories, category) {
		return unknownCategory(operation, category)
	}
	return nil
}

// Remove takes a finished job out of the history. Every other job keeps its entry, because
// NZBGet can delete its whole folder with it.
func (c *Client) Remove(ctx context.Context, ref core.DownloadJobRef) error {
	const operation = "remove"
	one, err := c.ours(ctx, operation, ref)
	if err != nil {
		return err
	}
	if !one.keepsFiles() {
		return failure(operation, core.DownloadClientCannotKeepFiles)
	}
	// HistoryDelete would only hide it.
	return c.edit(ctx, operation, "HistoryFinalDelete", one.ID)
}

// keepsFiles is true for a finished job. Its status is not enough: when somebody marks a
// failed job as good, it is SUCCESS/GOOD, and its removal still deletes the folder.
func (e entry) keepsFiles() bool {
	if e.inQueue || e.state() != core.DownloadFinished {
		return false
	}
	return e.Kind == hidden || e.DeleteStatus == "NONE" && e.ParStatus != "FAILURE" && !e.unpackFailed()
}

// PlanRemoval says what would happen to the job. Only a finished one leaves without its folder.
func (c *Client) PlanRemoval(ctx context.Context, ref core.DownloadJobRef) (core.DownloadRemovalPlan, error) {
	one, err := c.ours(ctx, "plan a removal", ref)
	if err != nil {
		return core.DownloadRemovalPlan{}, err
	}
	shown := downloader.Shown(one.location(), c.guard.HoldsSecret)
	plan := core.DownloadRemovalPlan{Size: size(one.FileSizeHi, one.FileSizeLo), Folder: shown}
	switch state := one.state(); {
	case one.keepsFiles():
		plan.Way = core.DownloadRemovalKeepsFiles
	case !one.inQueue:
		plan.Refusal = core.DownloadRemovalDeletesFolder
	case state == core.DownloadQueued || state == core.DownloadDownloading || state == core.DownloadPaused:
		plan.Way = core.DownloadRemovalPauses
	default:
		plan.Refusal = core.DownloadRemovalBusy
	}
	return plan, nil
}

// Pause stops a job that waits or downloads, and looks whether it did. The parts that are on
// their way still come, and 21.1 forgets the pause when the first one of a job is among them.
func (c *Client) Pause(ctx context.Context, ref core.DownloadJobRef) error {
	const operation = "pause"
	for range pauseLooks {
		one, err := c.ours(ctx, operation, ref)
		if err != nil {
			return err
		}
		switch {
		case !one.inQueue: // It ended, and a person has to see how.
			return failure(operation, core.DownloadClientJobChanged)
		case one.state() == core.DownloadPaused:
			return nil
		case one.state() == core.DownloadProcessing: // It says yes for this one too, and goes on.
			busy := failure(operation, core.DownloadClientRejected)
			busy.Detail = "NZBGet cannot pause a job that it checks or unpacks"
			return busy
		}
		if err := c.edit(ctx, operation, "GroupPause", one.ID); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return failure(operation, core.DownloadClientTimeout)
		case <-time.After(c.pauseWait):
		}
	}
	return failure(operation, core.DownloadClientTimeout)
}

// ours reads the job with this ID again, and fails when the mark is not the same.
func (c *Client) ours(ctx context.Context, operation string, ref core.DownloadJobRef) (entry, error) {
	id, err := strconv.ParseInt(ref.ID, 10, 32)
	if err != nil || id <= 0 || !ref.Mark.Valid() {
		return entry{}, fmt.Errorf("nzbget job: %w", core.ErrInvalidArgument)
	}
	var found entry
	err = c.entries(ctx, operation, func(one entry, _ json.RawMessage, broken bool) {
		if !broken && one.ID == id {
			found = one
		}
	})
	switch {
	case err != nil:
		return entry{}, downloader.WithDelivery(err, "")
	case found.ID == 0:
		return entry{}, failure(operation, core.DownloadClientJobGone)
	case found.mark() != ref.Mark:
		return entry{}, failure(operation, core.DownloadClientJobChanged)
	}
	return found, nil
}

// edit has the form of 16, which each later version takes too. NZBGet says no when the job
// moved a moment ago.
func (c *Client) edit(ctx context.Context, operation, command string, id int64) error {
	var done bool
	if err := c.call(ctx, operation, "editqueue", []any{command, 0, "", []int64{id}}, &done); err != nil {
		return downloader.WithDelivery(err, "")
	}
	if !done {
		return failure(operation, core.DownloadClientJobChanged)
	}
	return nil
}
