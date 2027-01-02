package qbittorrent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	// Before 5.2, a new torrent can show a moment after the answer.
	lookups     = 10
	lookupPause = 200 * time.Millisecond
)

var _ core.DownloadClientWriter = (*Client)(nil)

// Add gives qBittorrent a torrent file or a magnet link. The torrent gets a folder of its
// own with the mark in its name, so that it shares no file with another one.
func (c *Client) Add(ctx context.Context, addition core.DownloadAddition) (string, error) {
	const operation = "add"
	named, err := downloader.TorrentHashes(addition)
	hashes := slices.DeleteFunc([]string{named.One, named.Two}, func(hash string) bool { return hash == "" })
	folder := downloader.MarkedName(addition.Name, addition.Mark, downloader.CleanName)
	if err != nil || !addition.Mark.Valid() || core.FindDownloadMark(folder) != addition.Mark || c.guard.HoldsSecret(folder) {
		return "", fmt.Errorf("qbittorrent addition: %w", core.ErrInvalidArgument)
	}
	id, places, err := c.prepare(ctx, operation, addition, hashes)
	if err != nil || id != "" {
		return id, downloader.WithDelivery(err, core.DownloadNotSent)
	}
	body, contentType, err := form(addition, folder, places)
	if err != nil {
		return "", fmt.Errorf("qbittorrent addition: %w", err)
	}
	response, err := c.post(ctx, operation, "torrents/add", contentType, body)
	if err == nil && bytes.HasPrefix(response.Body, []byte("Fails.")) { // Before 5.2, a refusal has the status 200.
		rejected := failure(operation, core.DownloadClientRejected)
		rejected.Delivery = core.DownloadRefused
		err = rejected
	}
	if err != nil {
		return "", c.whyRejected(ctx, operation, addition.Mark, hashes, err)
	}
	return c.added(ctx, operation, addition.Mark, hashes)
}

// places are where a torrent gets its own folder. part is empty when qBittorrent has no other
// place for unfinished torrents.
type places struct{ final, part string }

// prepare decides before anything is sent. It returns the ID when the torrent is there
// already with this mark, and otherwise the places for its folder.
//
// With merging on, qBittorrent adds the trackers of a release to the torrent that is there,
// also when that is from somebody else, and even says that the addition failed. A look
// before cannot prevent that, because somebody can add it in the same moment.
func (c *Client) prepare(ctx context.Context, operation string, addition core.DownloadAddition, hashes []string) (id string, in places, err error) {
	found, err := c.settings(ctx, operation)
	if err != nil {
		return "", places{}, err
	}
	if found.MergeTrackers {
		return "", places{}, failure(operation, core.DownloadClientMergesTrackers)
	}
	category, known := found.categories[addition.Category]
	if !known && addition.Category != "" { // qBittorrent would make it.
		return "", places{}, failure(operation, core.DownloadClientUnknownCategory)
	}
	there, err := c.findAny(ctx, operation, hashes)
	if err != nil {
		return "", places{}, err
	}
	if len(there) > 0 && there[0].mark() != addition.Mark {
		return "", places{}, failure(operation, core.DownloadClientAlreadyThere)
	}
	if len(there) > 0 {
		return there[0].Hash, places{}, nil
	}
	in.final = folderOf(found.Folder, addition.Category, category.SavePath)
	if found.PartEnabled {
		in.part = found.Part
	}
	return "", in, nil
}

// whyRejected finds out whether somebody added the same torrent in the same moment.
func (c *Client) whyRejected(ctx context.Context, operation string, mark core.DownloadMark, hashes []string, err error) error {
	if downloader.ReasonOf(err) != core.DownloadClientRejected {
		return err
	}
	there, findErr := c.findAny(ctx, operation, hashes)
	if findErr == nil && len(there) > 0 && there[0].mark() != mark {
		return downloader.WithDelivery(failure(operation, core.DownloadClientAlreadyThere), core.DownloadRefused)
	}
	return err
}

// findAny finds a hybrid torrent by the hash that is not its ID too. qBittorrent filters by
// the ID only, and a magnet link can have one hash, so then it reads all torrents.
func (c *Client) findAny(ctx context.Context, operation string, hashes []string) ([]torrent, error) {
	found, err := c.find(ctx, operation, hashes)
	if err != nil || len(found) > 0 || len(hashes) > 1 {
		return found, err
	}
	err = c.pages(ctx, operation, func(record json.RawMessage) {
		var one torrent
		if json.Unmarshal(record, &one) == nil && (one.One == hashes[0] || strings.HasPrefix(one.Two, hashes[0])) {
			found = append(found, one)
		}
	})
	return found, err
}

// added returns the ID that qBittorrent gave the torrent. A hybrid torrent has two hashes,
// and the torrent library of the build decides which one is its ID.
func (c *Client) added(ctx context.Context, operation string, mark core.DownloadMark, hashes []string) (string, error) {
	for range lookups {
		there, err := c.findAny(ctx, operation, hashes)
		if err != nil {
			return "", downloader.WithDelivery(err, core.DownloadUncertain)
		}
		if at := slices.IndexFunc(there, func(one torrent) bool { return one.mark() == mark && downloader.IsTorrentHash(one.Hash) }); at >= 0 {
			return there[at].Hash, nil
		}
		select {
		case <-ctx.Done():
			return "", downloader.WithDelivery(failure(operation, core.DownloadClientTimeout), core.DownloadUncertain)
		case <-time.After(lookupPause):
		}
	}
	return "", downloader.WithDelivery(failure(operation, core.DownloadClientMalformed), core.DownloadUncertain)
}

// form asks for fixed folders, because qBittorrent uses the one of the category only in
// its automatic mode, and could move the files later there.
func form(addition core.DownloadAddition, folder string, in places) (body []byte, contentType string, err error) {
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	fields := [][2]string{
		{"savepath", join(in.final, folder)},
		{"autoTMM", "false"},
		{"contentLayout", "Original"},
		{"tags", downloader.JobName(core.DownloadClientQBittorrent, addition.Name, addition.Mark)},
		{"category", addition.Category},
		{"rename", strings.TrimSpace(addition.Name)},
	}
	if in.part != "" {
		fields = append(fields, [2]string{"downloadPath", join(in.part, folder)})
	}
	if len(addition.File) == 0 {
		fields = append(fields, [2]string{"urls", addition.Magnet.Reveal()})
	} else {
		part, partErr := writer.CreateFormFile("torrents", "release.torrent")
		if partErr != nil {
			return nil, "", partErr
		}
		_, err = part.Write(addition.File)
	}
	for _, field := range fields {
		err = errors.Join(err, writer.WriteField(field[0], field[1]))
	}
	err = errors.Join(err, writer.Close())
	return buffer.Bytes(), writer.FormDataContentType(), err
}

var absolute = regexp.MustCompile(`^(/|\\|[A-Za-z]:)`)

// folderOf is where qBittorrent puts the torrents of a category: without a folder of its
// own, the category has one with its name.
func folderOf(general, category, own string) string {
	switch {
	case category == "":
		return general
	case own == "":
		return join(general, category)
	case absolute.MatchString(own):
		return own
	default:
		return join(general, own)
	}
}

// Remove takes a torrent out and leaves its files. qBittorrent says yes to each call, also
// without such a torrent, so only the look before finds a wrong one.
func (c *Client) Remove(ctx context.Context, ref core.DownloadJobRef) error {
	const operation = "remove"
	if err := checkRef(ref); err != nil {
		return err
	}
	one, err := c.ours(ctx, operation, ref)
	if err != nil {
		return err
	}
	values := url.Values{"hashes": {one.Hash}, "deleteFiles": {"false"}}
	_, err = c.post(ctx, operation, "torrents/delete", formType, []byte(values.Encode()))
	return downloader.WithDelivery(err, "")
}

// PlanRemoval says what would happen to the torrent. Its files always stay. While qBittorrent moves
// them, they are in two folders, so it waits.
func (c *Client) PlanRemoval(ctx context.Context, ref core.DownloadJobRef) (core.DownloadRemovalPlan, error) {
	if err := checkRef(ref); err != nil {
		return core.DownloadRemovalPlan{}, err
	}
	one, err := c.ours(ctx, "plan a removal", ref)
	if err != nil {
		return core.DownloadRemovalPlan{}, err
	}
	plan := core.DownloadRemovalPlan{
		Way: core.DownloadRemovalKeepsFiles, Size: max(one.Size, 0), Folder: downloader.Shown(cmp.Or(one.Content, one.folder()), c.guard.HoldsSecret),
		Seeded: core.SeedingDone(one.Seeded, one.Ratio),
	}
	if one.State == "moving" {
		plan.Way, plan.Refusal = "", core.DownloadRemovalBusy
	}
	return plan, nil
}

func (c *Client) post(ctx context.Context, operation, path, contentType string, body []byte) (outbound.Response, error) {
	return c.signedIn(ctx, operation, func(session http.Header) (outbound.Response, error) {
		return c.guard.Post(ctx, outbound.Post{URL: c.endpoint + path, Header: session, ContentType: contentType, Body: body, MaxBytes: maxAnswerBytes})
	})
}
