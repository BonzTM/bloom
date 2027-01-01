package sabnzbd

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	pageSize = 200
	// maxPages bounds a list. A longer one is an error: a cut list would make jobs missing.
	maxPages     = 50
	maxTextRunes = 500
	megabyte     = 1 << 20
	// markPart is in each mark, and SABnzbd finds it anywhere in a name.
	markPart = "bloom-"
)

// Jobs reads the queue, the history, and the archive, in the order in which a job moves.
// So a job that moves meanwhile is found in the later place. An entry of the later place
// counts.
func (c *Client) Jobs(ctx context.Context) (core.DownloadJobs, error) {
	const operation = "jobs"
	found := collection{secret: c.guard.HoldsSecret, at: map[string]int{}}
	queue := queueReader{collection: &found}
	// The whole queue, because only its order tells which job downloads.
	if err := c.pages(ctx, operation, parameters{"mode": "queue"}, queue.read); err != nil {
		return core.DownloadJobs{}, err
	}
	for _, archive := range []string{"0", "1"} { // Before 4.3, there is no archive, and both answers are the same.
		values := parameters{"mode": "history", "search": markPart, "archive": archive}
		if err := c.pages(ctx, operation, values, found.readHistory); err != nil {
			return core.DownloadJobs{}, err
		}
	}
	return found.DownloadJobs, nil
}

// page is one page of the queue or of the history. They have the same form.
type page struct {
	Status string
	Paused bool
	Total  int               `json:"noofslots"`
	Slots  []json.RawMessage `json:"slots"`
}

func (c *Client) pages(ctx context.Context, operation string, values parameters, read func(page)) error {
	mode := values["mode"]
	for number := range maxPages {
		values["start"], values["limit"] = strconv.Itoa(number*pageSize), strconv.Itoa(pageSize)
		var answer map[string]json.RawMessage
		if err := c.ask(ctx, operation, c.withKey(values), &answer); err != nil {
			return err
		}
		var one page
		if json.Unmarshal(answer[mode], &one) != nil || one.Slots == nil {
			return failure(operation, core.DownloadClientMalformed)
		}
		read(one)
		if len(one.Slots) == 0 || (number+1)*pageSize >= one.Total {
			return nil
		}
	}
	failed := failure(operation, core.DownloadClientMalformed)
	failed.Detail = "more than 10,000 jobs"
	return failed
}

// text is a value that is a text in one version and a number in another.
type text string

func (t *text) UnmarshalJSON(data []byte) error {
	var value string
	if json.Unmarshal(data, &value) == nil {
		*t = text(value)
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	*t = text(number.String())
	return nil
}

// collection has each job once.
type collection struct {
	core.DownloadJobs
	at     map[string]int
	secret func(string) bool
}

func (c *collection) add(job core.DownloadJob) {
	if at, known := c.at[job.ID]; known {
		c.Jobs[at] = job
		return
	}
	c.at[job.ID] = len(c.Jobs)
	c.Jobs = append(c.Jobs, job)
}

func (c *collection) skip(mark core.DownloadMark, reason core.DownloadSkip) {
	c.Skipped = append(c.Skipped, core.SkippedDownloadJob{Mark: mark, Reason: reason})
}

// shown returns a text of SABnzbd for a page: short, and never with the key.
func (c *collection) shown(value string) string {
	value = strings.ToValidUTF8(strings.TrimSpace(value), "")
	if c.secret(value) {
		return ""
	}
	if utf8.RuneCountInString(value) > maxTextRunes {
		value = string([]rune(value)[:maxTextRunes])
	}
	return value
}

// queueReader goes through the queue from its start.
type queueReader struct {
	*collection
	downloads bool // A job before this one downloads.
}

type queueSlot struct {
	ID       string `json:"nzo_id"`
	Name     string `json:"filename"`
	Status   string
	Priority text
	Category string `json:"cat"`
	Size     text   `json:"mb"`
	Left     text   `json:"mbleft"`
}

func (q *queueReader) read(one page) {
	paused := one.Paused || one.Status == "Paused"
	for _, raw := range one.Slots {
		var slot queueSlot
		broken := json.Unmarshal(raw, &slot) != nil
		state := q.state(slot, paused) // Also for the jobs of others, because they take their turn.
		mark := core.FindDownloadMark(slot.Name)
		if broken {
			mark = core.FindDownloadMark(string(raw))
		}
		size, sizeOK := megabytes(slot.Size)
		left, leftOK := megabytes(slot.Left)
		switch {
		case mark == "": // Somebody else's.
		case broken:
			q.skip(mark, core.DownloadSkipUnreadable)
		case slot.ID == "":
			q.skip(mark, core.DownloadSkipID)
		case !sizeOK || !leftOK:
			q.skip(mark, core.DownloadSkipSize)
		default:
			q.add(core.DownloadJob{
				ID: slot.ID, Mark: mark, Name: q.shown(slot.Name), State: state,
				Category: q.shown(slot.Category), ClientState: q.shown(slot.Status), Size: size, Left: left,
			})
		}
	}
}

// state reads the word of a job in the queue. SABnzbd says "Downloading" for each job of a
// queue that runs, also for those that wait for their turn. It works from the top, so the
// first one downloads. With several news servers, a later one can get articles at the same
// time. No answer says so, but its bytes go down: see DownloadJob.Left. And in a paused queue, the jobs still say "Queued": only the
// queue itself and the jobs with the priority Force tell the truth.
func (q *queueReader) state(slot queueSlot, paused bool) core.DownloadState {
	forced := slot.Priority == "Force" || slot.Priority == "2"
	switch slot.Status {
	case "Paused":
		return core.DownloadPaused
	case "Queued", "Propagating", "Checking", "Grabbing":
		if paused && !forced {
			return core.DownloadPaused
		}
		return core.DownloadQueued
	case "Downloading", "Fetching":
		if paused && !forced {
			return core.DownloadPaused
		}
		if q.downloads {
			return core.DownloadQueued
		}
		q.downloads = true
		return core.DownloadDownloading
	default:
		return core.DownloadUnknown
	}
}

// megabytes reads a size such as "2.86". SABnzbd rounds it to two digits.
func megabytes(value text) (int64, bool) {
	size, err := strconv.ParseFloat(string(value), 64)
	if err != nil || math.IsNaN(size) || size < 0 || size > math.MaxInt64/megabyte/2 {
		return 0, false
	}
	return int64(size * megabyte), true
}

type historySlot struct {
	ID       string `json:"nzo_id"`
	Name     string
	Status   string
	Category string
	Bytes    int64
	Storage  string
	Path     string
	Failure  string `json:"fail_message"`
	Ended    int64  `json:"completed"`
	Archive  bool
}

// historyStates has the words of the history. "Queued" waits for its processing there.
var historyStates = map[string]core.DownloadState{
	"Completed": core.DownloadFinished, "Failed": core.DownloadFailed, "Queued": core.DownloadProcessing,
	"QuickCheck": core.DownloadProcessing, "Verifying": core.DownloadProcessing, "Repairing": core.DownloadProcessing,
	"Extracting": core.DownloadProcessing, "Moving": core.DownloadProcessing, "Running": core.DownloadProcessing,
	"Fetching": core.DownloadProcessing, // More repair files for a job that is checked.
}

func (c *collection) readHistory(one page) {
	for _, raw := range one.Slots {
		var slot historySlot
		broken := json.Unmarshal(raw, &slot) != nil
		mark := core.FindDownloadMark(slot.Name)
		if broken {
			mark = core.FindDownloadMark(string(raw))
		}
		switch {
		case mark == "": // Somebody else's.
		case broken:
			c.skip(mark, core.DownloadSkipUnreadable)
		case slot.ID == "":
			c.skip(mark, core.DownloadSkipID)
		case slot.Bytes < 0:
			c.skip(mark, core.DownloadSkipSize)
		default:
			c.add(c.historyJob(slot, mark))
		}
	}
}

func (c *collection) historyJob(slot historySlot, mark core.DownloadMark) core.DownloadJob {
	job := core.DownloadJob{
		ID: slot.ID, Mark: mark, Name: c.shown(slot.Name), State: historyStates[slot.Status],
		Category: c.shown(slot.Category), ClientState: c.shown(slot.Status), Size: slot.Bytes, Location: c.shown(slot.Storage),
		Failure: c.shown(slot.Failure), Archived: slot.Archive,
	}
	if job.State == "" {
		job.State = core.DownloadUnknown
	}
	if job.Location == "" {
		job.Location = c.shown(slot.Path) // Until the files are at their last place.
	}
	if slot.Ended > 0 && (job.State == core.DownloadFinished || job.State == core.DownloadFailed) {
		job.EndedAt = time.Unix(slot.Ended, 0).UTC()
	}
	return job
}
