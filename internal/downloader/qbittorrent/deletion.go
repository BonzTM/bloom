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

// examined is what Bloom knows directly before a deletion. files has the whole paths.
type examined struct {
	files       []core.DownloadFile
	trash       bool
	fingerprint string
	refusal     core.DownloadDeletionRefusal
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
		return false, err
	}
	if wanted == "" || now.refusal != "" || now.fingerprint != wanted {
		return false, fmt.Errorf("%s: %w", operation, core.ErrDownloadFilesChanged)
	}
	values := url.Values{"hashes": {ref.ID}, "deleteFiles": {"true"}}
	if _, err = c.post(ctx, operation, "torrents/delete", formType, []byte(values.Encode())); err != nil {
		return false, downloader.WithDelivery(err, "")
	}
	if !c.seesGone(ctx, operation, now.files) {
		return false, fmt.Errorf("%s: %w", operation, core.ErrDownloadFilesLeft)
	}
	return now.trash, nil
}

// examine reads all that a deletion depends on.
func (c *Client) examine(ctx context.Context, operation string, ref core.DownloadJobRef) (examined, error) {
	// Somebody can have gone back to an older image since the test of the connection.
	if _, err := c.version(ctx, operation); err != nil {
		return examined{}, err
	}
	var preferences struct {
		Removal string `json:"torrent_content_remove_option"`
	}
	if err := c.read(ctx, operation, "app/preferences", nil, &preferences); err != nil {
		return examined{}, err
	}
	files, err := c.Files(ctx, ref)
	if err != nil {
		return examined{}, err
	}
	all, err := c.everyTorrent(ctx, operation)
	if err != nil {
		return examined{}, err
	}
	own := slices.IndexFunc(all, func(one torrent) bool { return one.Hash == ref.ID })
	if own < 0 || all[own].mark() != ref.Mark {
		return examined{}, failure(operation, core.DownloadClientJobChanged)
	}
	refusal, err := c.refusesDeletion(ctx, operation, files, all, own)
	trash := preferences.Removal == "MoveToTrash"
	return examined{files: files, trash: trash, fingerprint: fingerprint(ref, files, trash), refusal: refusal}, err
}

// refusesDeletion says why the files must stay, or nothing.
func (c *Client) refusesDeletion(ctx context.Context, operation string, files []core.DownloadFile, all []torrent, own int) (core.DownloadDeletionRefusal, error) {
	if all[own].State == "moving" || strings.HasPrefix(all[own].State, "checking") {
		return core.DownloadFilesBusy, nil
	}
	content := all[own].Content
	if len(files) == 0 || content == "" || slices.ContainsFunc(files, func(file core.DownloadFile) bool { return !lies(content, file.Path) }) {
		return core.DownloadFilesUnknown, nil
	}
	// A disk that is not mounted would look afterwards as if the files were gone.
	found, err := c.findsOne(ctx, operation, files)
	if err != nil {
		return "", err
	}
	if !found {
		return core.DownloadFilesMissing, nil
	}
	return c.sharing(ctx, operation, files, neighbors(all, own))
}

// goneLooks is how often Bloom looks whether the files are gone, a second apart.
const goneLooks = 8

// seesGone looks into the folders, because qBittorrent says yes before it deletes, and writes only
// into its log when it cannot. Without an answer, nobody has seen it.
func (c *Client) seesGone(ctx context.Context, operation string, files []core.DownloadFile) bool {
	folders := byFolder(files)
	if len(folders) > maxNeighbors {
		return false
	}
	for look := range goneLooks {
		if look > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(c.lookWait):
			}
		}
		for folder, ours := range folders {
			left, err := c.inFolder(ctx, operation, folder)
			if err != nil {
				return false
			}
			if !hasAny(left, ours) {
				delete(folders, folder)
			}
		}
		if len(folders) == 0 {
			return true
		}
	}
	return false
}

// findsOne reports whether at least one of the files is on the disk. It looks into a few folders.
func (c *Client) findsOne(ctx context.Context, operation string, files []core.DownloadFile) (bool, error) {
	folders := byFolder(files)
	for index, folder := range slices.Sorted(maps.Keys(folders)) {
		if index == maxNeighbors {
			break
		}
		names, err := c.inFolder(ctx, operation, folder)
		if err != nil || hasAny(names, folders[folder]) {
			return err == nil, err
		}
	}
	return false, nil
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

func hasAny(names []string, ours map[string]bool) bool {
	return slices.ContainsFunc(names, func(name string) bool { return ours[place(strings.TrimSuffix(name, unfinishedEnding))] })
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
// nobody knows enough to delete one.
func (c *Client) everyTorrent(ctx context.Context, operation string) ([]torrent, error) {
	var all []torrent
	broken := false
	err := c.pages(ctx, operation, func(record json.RawMessage) {
		var one torrent
		broken = broken || json.Unmarshal(record, &one) != nil || !downloader.IsTorrentHash(one.Hash)
		all = append(all, one)
	})
	if err == nil && broken {
		err = failure(operation, core.DownloadClientMalformed)
	}
	return all, err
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
