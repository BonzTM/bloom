package sabnzbd

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// Add uploads an NZB. SABnzbd takes an unknown category for no category without a word, so
// Add looks at the categories first.
func (c *Client) Add(ctx context.Context, addition core.DownloadAddition) (string, error) {
	const operation = "add"
	name := downloader.JobName(core.DownloadClientSABnzbd, addition.Name, addition.Mark)
	unusable := len(addition.File) == 0 || addition.Magnet != (core.SecretText{}) || c.guard.HoldsSecret(name)
	// A title with the mark of another download would give the job two marks, and so none.
	if unusable || !addition.Mark.Valid() || core.FindDownloadMark(name) != addition.Mark {
		return "", fmt.Errorf("sabnzbd addition: %w", core.ErrInvalidArgument)
	}
	if err := c.checkCategory(ctx, operation, addition.Category); err != nil {
		return "", err
	}
	var answer struct {
		IDs []string `json:"nzo_ids"`
	}
	values := c.withKey(parameters{"mode": "addfile", "cat": known(addition.Category), "nzbname": name})
	if err := c.call(ctx, operation, values, addition.File, &answer); err != nil {
		return "", err
	}
	if len(answer.IDs) != 1 || answer.IDs[0] == "" {
		unclear := failure(operation, core.DownloadClientMalformed)
		unclear.Delivery = core.DownloadUncertain
		return "", unclear
	}
	return answer.IDs[0], nil
}

// checkCategory fails before anything is sent, whatever the reason.
func (c *Client) checkCategory(ctx context.Context, operation, category string) error {
	categories, err := c.categories(ctx, operation)
	if err == nil && slices.Contains(categories, known(category)) {
		return nil
	}
	if err == nil {
		err = failure(operation, core.DownloadClientUnknownCategory)
	}
	return downloader.WithDelivery(err, core.DownloadNotSent)
}

// Remove finds the job again and removes it where it is now. The queue says whether it
// had the job. The history always agrees, so only the look before finds a wrong one.
func (c *Client) Remove(ctx context.Context, ref core.DownloadJobRef) error {
	const operation = "remove"
	if !isID(ref.ID) || !ref.Mark.Valid() {
		return fmt.Errorf("sabnzbd job: %w", core.ErrInvalidArgument)
	}
	mode, name, err := c.find(ctx, operation, ref.ID)
	if err != nil {
		return err
	}
	if core.FindDownloadMark(name) != ref.Mark {
		return failure(operation, core.DownloadClientJobChanged)
	}
	// Somebody can have gone back to an older image since the test of the connection. It would
	// take no notice of del_files, and delete the folder.
	if _, err = c.version(ctx, operation); err != nil {
		return err
	}
	// Only del_files stands between a job and its folder, so it is always there.
	err = c.ask(ctx, operation, c.withKey(parameters{"mode": mode, "name": "delete", "value": ref.ID, "del_files": "0", "archive": "0"}), nil)
	if downloader.ReasonOf(err) == core.DownloadClientRejected {
		return failure(operation, core.DownloadClientJobChanged) // It left the queue a moment ago.
	}
	return err
}

// PlanRemoval says what would happen to the job. Its files always stay. A job that is unpacked
// has two folders at that moment, so it waits.
func (c *Client) PlanRemoval(ctx context.Context, ref core.DownloadJobRef) (core.DownloadRemovalPlan, error) {
	const operation = "plan a removal"
	if !isID(ref.ID) || !ref.Mark.Valid() {
		return core.DownloadRemovalPlan{}, fmt.Errorf("sabnzbd job: %w", core.ErrInvalidArgument)
	}
	// Nobody is asked about something that the removal refuses.
	if _, err := c.version(ctx, operation); err != nil {
		return core.DownloadRemovalPlan{}, err
	}
	found, err := c.Jobs(ctx)
	if err != nil {
		return core.DownloadRemovalPlan{}, err
	}
	index := slices.IndexFunc(found.Jobs, func(job core.DownloadJob) bool { return job.ID == ref.ID })
	if index < 0 {
		return core.DownloadRemovalPlan{}, failure(operation, core.DownloadClientJobGone)
	}
	job := found.Jobs[index]
	if job.Mark != ref.Mark {
		return core.DownloadRemovalPlan{}, failure(operation, core.DownloadClientJobChanged)
	}
	plan := core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles, Size: job.Size, Folder: job.Location}
	if job.State == core.DownloadProcessing {
		plan.Way, plan.Refusal = "", core.DownloadRemovalBusy
	} else if job.Location == "" {
		plan.Folder, plan.Inside = c.unfinishedFolder(ctx, operation), true
	}
	return plan, nil
}

// unfinishedFolder is where the parts of the jobs in the queue are, or nothing. SABnzbd names it
// only once for all of them. It is a help for the reader, so its absence is no error.
func (c *Client) unfinishedFolder(ctx context.Context, operation string) string {
	var answer struct {
		Status struct {
			Folder string `json:"downloaddir"`
		}
	}
	if c.ask(ctx, operation, c.withKey(parameters{"mode": "fullstatus", "skip_dashboard": "1"}), &answer) != nil {
		return ""
	}
	return downloader.Shown(answer.Status.Folder, c.guard.HoldsSecret)
}

// find returns the place and the name of a job.
func (c *Client) find(ctx context.Context, operation, id string) (mode, name string, err error) {
	for _, place := range []parameters{{"mode": "queue"}, {"mode": "history", "archive": "0"}, {"mode": "history", "archive": "1"}} {
		place["nzo_ids"] = id
		err := c.pages(ctx, operation, place, func(one page) {
			for _, raw := range one.Slots {
				var slot struct {
					ID       string `json:"nzo_id"`
					Name     string
					FileName string
				}
				if json.Unmarshal(raw, &slot) == nil && slot.ID == id {
					mode, name = place["mode"], cmp.Or(slot.Name, slot.FileName)
				}
			}
		})
		if err != nil || mode != "" {
			return mode, name, err
		}
	}
	return "", "", failure(operation, core.DownloadClientJobGone)
}

// isID refuses a list of jobs, and the words with which SABnzbd removes many at once.
func isID(id string) bool {
	return id != "" && !strings.ContainsAny(id, ", ") && !slices.Contains([]string{"all", "failed", "completed"}, strings.ToLower(id))
}
