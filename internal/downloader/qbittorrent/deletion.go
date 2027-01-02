package qbittorrent

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/outbound"
)

// maxNeighbors bounds how many torrents in the same place Bloom reads before a deletion.
const maxNeighbors = 50

// maxFolders bounds into how many folders of one torrent Bloom looks.
const maxFolders = 50

// examined is what Bloom knows directly before a deletion. files has the whole paths.
type examined struct {
	files []core.DownloadFile
	// seen has the place of each file that is on the disk now. written are those that must be there,
	// because qBittorrent has a part of them.
	seen, written map[string]bool
	trash         bool
	fingerprint   string
	refusal       core.DownloadDeletionRefusal
}

// PlanDeletion names the files that would be gone, or says why they must stay.
func (c *Client) PlanDeletion(ctx context.Context, ref core.DownloadJobRef) (core.DownloadDeletionPlan, error) {
	now, err := c.examine(ctx, "plan a deletion", ref)
	if err != nil || now.refusal != "" {
		return core.DownloadDeletionPlan{Refusal: now.refusal}, err
	}
	plan := core.DownloadDeletionPlan{Files: make([]core.DownloadFile, len(now.files)), Trash: now.trash, Fingerprint: now.fingerprint}
	for index, file := range now.files {
		plan.Files[index] = core.DownloadFile{Path: downloader.Shown(file.Path, c.guard.HoldsSecret), Size: file.Size}
	}
	return plan, nil
}

// RemoveWithFiles is the only place where Bloom lets a client delete files. qBittorrent deletes
// those of this torrent, and then the folders that are empty.
func (c *Client) RemoveWithFiles(ctx context.Context, ref core.DownloadJobRef, wanted string) (trash bool, err error) {
	const operation = "remove with its files"
	now, err := c.examine(ctx, operation, ref)
	if err != nil {
		return false, downloader.WithDelivery(err, core.DownloadNotSent)
	}
	if wanted == "" || now.refusal != "" || now.fingerprint != wanted {
		return false, fmt.Errorf("%s: %w", operation, core.ErrDownloadFilesChanged)
	}
	values := url.Values{"hashes": {ref.ID}, "deleteFiles": {"true"}}
	if _, err = c.post(ctx, operation, "torrents/delete", formType, []byte(values.Encode())); err != nil {
		return false, downloader.WithDelivery(err, "")
	}
	if !c.seesGone(ctx, operation, now) {
		return false, fmt.Errorf("%s: %w", operation, core.ErrDownloadFilesLeft)
	}
	return now.trash, nil
}

// examine reads all that a deletion depends on.
func (c *Client) examine(ctx context.Context, operation string, ref core.DownloadJobRef) (examined, error) {
	if err := checkRef(ref); err != nil {
		return examined{}, err
	}
	// Somebody can have gone back to an older image since the test of the connection.
	if _, err := c.version(ctx, operation); err != nil {
		return examined{}, err
	}
	trash, known, err := c.usesTrash(ctx, operation)
	if err != nil {
		return examined{}, err
	}
	if !known {
		return examined{refusal: core.DownloadFilesUnknown}, nil
	}
	all, err := c.everyTorrent(ctx, operation)
	if err != nil {
		return examined{}, err
	}
	own := slices.IndexFunc(all, func(one torrent) bool { return one.Hash == ref.ID })
	if own < 0 {
		return examined{}, failure(operation, core.DownloadClientJobGone)
	}
	if all[own].mark() != ref.Mark {
		return examined{}, failure(operation, core.DownloadClientJobChanged)
	}
	records, err := c.fileNames(ctx, operation, ref.ID)
	if err != nil {
		return examined{}, err
	}
	now := examined{trash: trash, written: map[string]bool{}}
	if now.files, err = c.filesOf(operation, all[own], records); err != nil {
		return examined{}, err
	}
	reliable := knowsProgress(all[own], records)
	for index, record := range records {
		file := place(now.files[index].Path)
		now.written[file] = now.written[file] || !reliable || *record.Progress > 0
	}
	if now.seen, err = c.onDisk(ctx, operation, now, false); err != nil {
		return examined{}, err
	}
	now.fingerprint = fingerprint(ref, now.files, trash)
	now.refusal, err = c.refusesDeletion(ctx, operation, now, all, own)
	return now, err
}

// knowsProgress compares the files with the whole torrent. For a moment after a check of its parts,
// qBittorrent says 0 for files that are complete. A hundredth is for what was rounded. For a torrent
// that failed, both say 0, whatever is on the disk.
func knowsProgress(whole torrent, records []fileName) bool {
	if states[whole.State] == core.DownloadFailed {
		return false
	}
	written := 0.0
	for _, record := range records {
		if record.Progress == nil {
			return false
		}
		written += *record.Progress * float64(record.Size)
	}
	return written >= float64(whole.Size-whole.Left)-float64(whole.Size)/100
}

// usesTrash is not known for another word than the two that qBittorrent has today.
func (c *Client) usesTrash(ctx context.Context, operation string) (trash, known bool, err error) {
	var preferences struct {
		Removal string `json:"torrent_content_remove_option"`
	}
	err = c.read(ctx, operation, "app/preferences", nil, &preferences)
	trash = preferences.Removal == "MoveToTrash"
	return trash, trash || preferences.Removal == "Delete", err
}

// refusesDeletion says why the files must stay, or nothing.
func (c *Client) refusesDeletion(ctx context.Context, operation string, now examined, all []torrent, own int) (core.DownloadDeletionRefusal, error) {
	if all[own].State == "moving" || strings.HasPrefix(all[own].State, "checking") {
		return core.DownloadFilesBusy, nil
	}
	content := all[own].Content
	if len(now.files) == 0 || content == "" || slices.ContainsFunc(now.files, func(file core.DownloadFile) bool { return !lies(content, file.Path) }) {
		return core.DownloadFilesUnknown, nil
	}
	// A disk that is not mounted would look afterwards as if the files were gone.
	if len(now.seen) == 0 {
		return core.DownloadFilesMissing, nil
	}
	return c.sharing(ctx, operation, now.files, neighbors(all, own))
}

// goneLooks is how often Bloom looks whether the files are gone, a second apart.
const goneLooks = 8

// seesGone looks into the folders, because qBittorrent says yes before it deletes, and writes only
// into its log when it cannot. A folder that nobody may read looks like an empty one. So a file has
// gone only when it was there before. One that was never written has nothing that could be left.
func (c *Client) seesGone(ctx context.Context, operation string, before examined) bool {
	for file, written := range before.written {
		if written && !before.seen[file] {
			return false
		}
	}
	for look := range goneLooks {
		if look > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(c.lookWait):
			}
		}
		left, err := c.onDisk(ctx, operation, before, true)
		if err != nil {
			return false
		}
		if len(left) == 0 {
			return true
		}
	}
	return false
}

// onDisk returns the place of each of the files that is there. It looks into the folders with a
// written file first, and into the others only when asked. Their number has a bound, and what lies
// behind it counts as not seen.
func (c *Client) onDisk(ctx context.Context, operation string, now examined, others bool) (map[string]bool, error) {
	folders, seen := byFolder(now.files), map[string]bool{}
	var first, rest []string
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		if holdsAny(folders[folder], now.written) {
			first = append(first, folder)
		} else if others {
			rest = append(rest, folder)
		}
	}
	all := slices.Concat(first, rest)
	for _, folder := range all[:min(len(all), maxFolders)] {
		names, err := c.inFolder(ctx, operation, folder)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if file := place(strings.TrimSuffix(name, unfinishedEnding)); folders[folder][file] {
				seen[file] = true
			}
		}
	}
	return seen, nil
}

func holdsAny(files, written map[string]bool) bool {
	for file := range files {
		if written[file] {
			return true
		}
	}
	return false
}

// byFolder has the place of each file below its folder.
func byFolder(files []core.DownloadFile) map[string]map[string]bool {
	folders := map[string]map[string]bool{}
	for _, file := range files {
		folder := file.Path[:strings.LastIndexAny(file.Path, `/\`)+1]
		if folders[folder] == nil {
			folders[folder] = map[string]bool{}
		}
		folders[folder][place(file.Path)] = true
	}
	return folders
}

// unfinishedEnding is what qBittorrent can add to the name of a file while parts are missing.
const unfinishedEnding = ".!qB"

// inFolder lists the files of a folder, and nothing for one that is not there.
func (c *Client) inFolder(ctx context.Context, operation, folder string) ([]string, error) {
	query := url.Values{"dirPath": {trimFolder(folder)}, "mode": {"files"}}
	response, err := c.signedIn(ctx, operation, func(session http.Header) (outbound.Response, error) {
		return c.guard.Get(ctx, outbound.Request{URL: c.endpoint + "app/getDirectoryContent?" + query.Encode(), Header: session, MaxBytes: maxAnswerBytes})
	})
	if response.Status == http.StatusNotFound && strings.HasPrefix(strings.TrimSpace(string(response.Body)), "Directory does not exist") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	if json.Unmarshal(response.Body, &names) != nil || names == nil {
		return nil, failure(operation, core.DownloadClientMalformed)
	}
	return names, nil
}

// trimFolder keeps the slash of a root.
func trimFolder(folder string) string {
	if short := strings.TrimRight(folder, `/\`); short != "" && !strings.HasSuffix(short, ":") {
		return short
	}
	return folder
}

// everyTorrent is also for those of others. One that cannot be read can have any file, so then
// nobody knows enough to delete one. All are in one answer: between two pages, a torrent can leave,
// and another one is then in neither. The bound has room for some thousand, and above it this fails.
func (c *Client) everyTorrent(ctx context.Context, operation string) ([]torrent, error) {
	var all []torrent
	if err := c.read(ctx, operation, "torrents/info", nil, &all); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(all, func(one torrent) bool { return !downloader.IsTorrentHash(one.Hash) }) {
		return nil, failure(operation, core.DownloadClientMalformed)
	}
	return all, nil
}

// neighbors are the other torrents whose content lies in that of this one, or around it. Most
// people have one save folder for all, so the save folder says nothing.
func neighbors(all []torrent, own int) []torrent {
	var found []torrent
	for index, other := range all {
		if index == own || other.Content == "" && other.Size <= 0 { // A magnet link without its data has no file.
			continue
		}
		if other.Content == "" || lies(all[own].Content, other.Content) || lies(other.Content, all[own].Content) {
			found = append(found, other)
		}
	}
	return found
}

// sharing says why the files must stay, or nothing.
func (c *Client) sharing(ctx context.Context, operation string, files []core.DownloadFile, others []torrent) (core.DownloadDeletionRefusal, error) {
	if len(others) > maxNeighbors {
		return core.DownloadFilesCrowded, nil
	}
	ours := make(map[string]bool, len(files))
	for _, file := range files {
		ours[place(file.Path)] = true
	}
	for _, other := range others {
		names, err := c.fileNames(ctx, operation, other.Hash)
		if err != nil {
			return "", err
		}
		for _, name := range names {
			// An unfinished torrent comes from one folder to the other.
			if ours[place(join(other.Folder, name.Name))] || other.Part != "" && ours[place(join(other.Part, name.Name))] {
				return core.DownloadFilesShared, nil
			}
		}
	}
	return "", nil
}

// lies reports whether a path is this folder, or is in it.
func lies(folder, path string) bool {
	folder, path = place(folder), place(path)
	return folder == path || strings.HasPrefix(path, strings.TrimRight(folder, "/")+"/")
}

// place is one form for each file. Some systems do not tell large letters from small ones. To
// take two files for one only keeps them.
func place(name string) string {
	return strings.ToLower(path.Clean(strings.ReplaceAll(name, `\`, "/")))
}

// fingerprint is the same as long as the job, each of its files, and what happens to them are the
// same.
func fingerprint(ref core.DownloadJobRef, files []core.DownloadFile, trash bool) string {
	sorted := slices.SortedFunc(slices.Values(files), func(a, b core.DownloadFile) int { return cmp.Compare(a.Path, b.Path) })
	sum := sha256.New()
	fmt.Fprintf(sum, "%q %q %t\n", ref.ID, ref.Mark, trash)
	for _, file := range sorted {
		fmt.Fprintf(sum, "%q %d\n", file.Path, file.Size)
	}
	return hex.EncodeToString(sum.Sum(nil))
}
