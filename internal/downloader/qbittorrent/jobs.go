package qbittorrent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

const (
	pageSize = 200
	// maxPages bounds the list. A longer one is an error: a cut list would make jobs missing.
	maxPages = 50
	// pauseFor is how long one answer about the session counts. It can be large, because it has
	// every torrent.
	pauseFor = time.Minute
)

// states has the words of qBittorrent 5. "stalled" means that no other computer gives or
// takes a part right now, not that the download hangs.
var states = map[string]core.DownloadState{
	"queuedDL": core.DownloadQueued, "checkingDL": core.DownloadQueued, "checkingResumeData": core.DownloadQueued,
	"downloading": core.DownloadDownloading, "forcedDL": core.DownloadDownloading, "stalledDL": core.DownloadDownloading,
	"metaDL": core.DownloadDownloading, "forcedMetaDL": core.DownloadDownloading,
	"stoppedDL": core.DownloadPaused, "moving": core.DownloadProcessing,
	"uploading": core.DownloadFinished, "forcedUP": core.DownloadFinished, "queuedUP": core.DownloadFinished,
	"stalledUP": core.DownloadFinished, "checkingUP": core.DownloadFinished, "stoppedUP": core.DownloadFinished,
	"error": core.DownloadFailed, "missingFiles": core.DownloadFailed,
}

type torrent struct {
	Hash     string
	Name     string
	State    string
	Tags     string
	Category string
	Size     int64
	Left     int64  `json:"amount_left"`
	Content  string `json:"content_path"`
	Folder   string `json:"save_path"`
	Part     string `json:"download_path"` // For an unfinished torrent. It can be empty.
	Ended    int64  `json:"completion_on"`
	One      string `json:"infohash_v1"`
	Two      string `json:"infohash_v2"`
	Error    string
	Seeded   int64 `json:"seeding_time"`
	Ratio    float64
}

// mark is in a tag. Somebody who takes the tag off takes the torrent out of Bloom.
func (t torrent) mark() core.DownloadMark { return core.FindDownloadMark(t.Tags) }

// folder is where the files are now. An unfinished torrent can have another place than a
// finished one, and keeps it in its answer afterwards. One of both can lie in the other.
func (t torrent) folder() string {
	part, final := within(t.Part, t.Content), within(t.Folder, t.Content)
	if part && (!final || len(t.Part) > len(t.Folder)) {
		return t.Part
	}
	return t.Folder
}

// within is for the folders of Windows too.
func within(folder, path string) bool {
	slashes := strings.NewReplacer(`\`, "/")
	return folder != "" && strings.HasPrefix(slashes.Replace(path), strings.TrimRight(slashes.Replace(folder), "/")+"/")
}

// Jobs reads all torrents, because qBittorrent filters by a whole tag only.
func (c *Client) Jobs(ctx context.Context) (core.DownloadJobs, error) {
	const operation = "jobs"
	var found core.DownloadJobs
	err := c.pages(ctx, operation, func(record json.RawMessage) { c.addJob(&found, record) })
	if err != nil {
		return core.DownloadJobs{}, err
	}
	if slices.ContainsFunc(found.Jobs, silent) && c.sessionPaused(ctx) {
		for index := range found.Jobs {
			if found.Jobs[index].State == core.DownloadDownloading {
				found.Jobs[index].State, found.Jobs[index].QueuePaused = core.DownloadPaused, true
			}
		}
	}
	return found, nil
}

// silent is a torrent that gets nothing now. It can be the pause of the whole session, because
// a torrent does not say so itself.
func silent(job core.DownloadJob) bool {
	return job.ClientState == "stalledDL" || job.ClientState == "metaDL" || job.ClientState == "forcedMetaDL"
}

// sessionPaused is false for a version before 5.3, which does not say it. Its answer is only
// for the state, so a failure changes nothing.
func (c *Client) sessionPaused(ctx context.Context) bool {
	c.pause.Lock()
	defer c.pause.Unlock()
	if time.Since(c.pauseRead) < pauseFor {
		return c.paused
	}
	var answer struct {
		Server struct {
			Paused bool `json:"session_state"`
		} `json:"server_state"`
	}
	err := c.read(ctx, "jobs", "sync/maindata", nil, &answer)
	c.paused, c.pauseRead = err == nil && answer.Server.Paused, time.Now()
	return c.paused
}

// pages reads the record of each torrent.
func (c *Client) pages(ctx context.Context, operation string, read func(json.RawMessage)) error {
	for page := range maxPages {
		var records []json.RawMessage
		// A fixed order, so that no torrent moves between two pages.
		query := url.Values{"sort": {"hash"}, "limit": {strconv.Itoa(pageSize)}, "offset": {strconv.Itoa(page * pageSize)}}
		if err := c.read(ctx, operation, "torrents/info", query, &records); err != nil {
			return err
		}
		for _, record := range records {
			read(record)
		}
		if len(records) < pageSize {
			return nil
		}
	}
	failed := failure(operation, core.DownloadClientMalformed)
	failed.Detail = "more than 10,000 torrents"
	return failed
}

func (c *Client) addJob(found *core.DownloadJobs, record json.RawMessage) {
	var one torrent
	broken := json.Unmarshal(record, &one) != nil
	mark := one.mark()
	if broken {
		mark = core.FindDownloadMark(string(record))
	}
	skip := func(reason core.DownloadSkip) {
		found.Skipped = append(found.Skipped, core.SkippedDownloadJob{Mark: mark, Reason: reason})
	}
	switch {
	case mark == "": // Somebody else's.
	case broken:
		skip(core.DownloadSkipUnreadable)
	case !downloader.IsTorrentHash(one.Hash):
		skip(core.DownloadSkipID)
	case one.Left < 0 || one.Size < -1: // A magnet link has no size yet.
		skip(core.DownloadSkipSize)
	default:
		found.Jobs = append(found.Jobs, c.job(one, mark))
	}
}

func (c *Client) job(one torrent, mark core.DownloadMark) core.DownloadJob {
	shown := func(value string) string { return downloader.Shown(value, c.guard.HoldsSecret) }
	job := core.DownloadJob{
		ID: one.Hash, Mark: mark, Name: shown(one.Name), State: states[one.State], Category: shown(one.Category),
		ClientState: shown(one.State), Size: max(one.Size, 0), Left: one.Left, Location: shown(one.Content), Failure: shown(one.Error),
	}
	if job.State == "" {
		job.State = core.DownloadUnknown
	}
	if one.Ended > 0 && job.State == core.DownloadFinished {
		job.EndedAt = time.Unix(one.Ended, 0).UTC()
	}
	return job
}

// ours reads the torrent with this ID again, and fails when the mark is not the same. Its
// ID can be another one now, when it came from a magnet link.
func (c *Client) ours(ctx context.Context, operation string, ref core.DownloadJobRef) (torrent, error) {
	found, err := c.findAny(ctx, operation, []string{ref.ID})
	if err != nil {
		return torrent{}, err
	}
	if len(found) == 0 {
		return torrent{}, failure(operation, core.DownloadClientJobGone)
	}
	if !downloader.IsTorrentHash(found[0].Hash) { // No call may ever have an empty one, or "all".
		return torrent{}, failure(operation, core.DownloadClientMalformed)
	}
	if found[0].mark() != ref.Mark {
		return torrent{}, failure(operation, core.DownloadClientJobChanged)
	}
	return found[0], nil
}

// find returns the torrents with one of these hashes.
func (c *Client) find(ctx context.Context, operation string, hashes []string) ([]torrent, error) {
	var found []torrent
	err := c.read(ctx, operation, "torrents/info", url.Values{"hashes": {strings.Join(hashes, "|")}}, &found)
	return found, err
}

// Files lists what belongs to a torrent. Files of others can lie in the same folder, and
// another torrent can have one of these files too.
func (c *Client) Files(ctx context.Context, ref core.DownloadJobRef) ([]core.DownloadFile, error) {
	const operation = "files"
	if err := checkRef(ref); err != nil {
		return nil, err
	}
	one, err := c.ours(ctx, operation, ref)
	if err != nil {
		return nil, err
	}
	records, err := c.fileNames(ctx, operation, one.Hash)
	if err != nil {
		return nil, err
	}
	return c.filesOf(operation, one, records)
}

// filesOf has the whole path of each file, in the same order.
func (c *Client) filesOf(operation string, one torrent, records []fileName) ([]core.DownloadFile, error) {
	files := make([]core.DownloadFile, 0, len(records))
	for _, record := range records {
		if record.Name == "" || record.Size < 0 || one.Folder == "" {
			return nil, failure(operation, core.DownloadClientMalformed) // A cut list is worse than none.
		}
		files = append(files, core.DownloadFile{Path: join(one.folder(), record.Name), Size: record.Size})
	}
	return files, nil
}

// fileName is a file with its path in the torrent.
type fileName struct {
	Name string
	Size int64
	// Progress is 0 for a file of which nothing was ever written, and nil when nobody says it.
	Progress *float64
}

func (c *Client) fileNames(ctx context.Context, operation, hash string) ([]fileName, error) {
	var records []fileName
	if err := c.read(ctx, operation, "torrents/files", url.Values{"hash": {hash}}, &records); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(records, func(one fileName) bool { return one.Name == "" }) {
		return nil, failure(operation, core.DownloadClientMalformed)
	}
	return records, nil
}

// checkRef refuses a list of hashes, and "all".
func checkRef(ref core.DownloadJobRef) error {
	if !downloader.IsTorrentHash(ref.ID) || !ref.Mark.Valid() {
		return fmt.Errorf("qbittorrent job: %w", core.ErrInvalidArgument)
	}
	return nil
}

// join works for the folders of Windows too, because qBittorrent takes a slash there.
func join(folder, name string) string { return strings.TrimRight(folder, `/\`) + "/" + name }
