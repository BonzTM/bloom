package http

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader/queue"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const sealedReference = "sealed-reference-91f2"

var downloadPath = downloadsRoute + "/" + strings.ReplaceAll("nnnnnnnn-nnnn-4nnn-8nnn-nnnnnnnnnnnn", "n", "7")

type fakeDownloads struct {
	err     error
	open    bool // the release is open already
	calls   []string
	filter  core.DownloadFilter
	several int
	plan    core.DownloadRemovalPlan
	unclear bool  // the answer to a removal is lost
	marks   []int // how many results each question had
}

func (*fakeDownloads) download() core.Download {
	at, season := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC), 0
	return core.Download{
		ID: strings.TrimPrefix(downloadPath, downloadsRoute+"/"), AccountID: "a", AccountName: "alice", ClientID: strings.TrimPrefix(downloadClientPath, downloadClientsRoute+"/"),
		ClientKind: core.DownloadClientSABnzbd, ClientName: "Client", Category: "tv", Phase: core.DownloadWaiting, Reason: "unreachable", NextTryAt: at, CreatedAt: at, UpdatedAt: at,
		IntentAt: at.Add(time.Minute), Mark: "bloom-aaaaaaaaaaaaaaaaaaaaaaaaaa", Hashes: core.TorrentHashes{One: "hash"},
		Release: core.DownloadRelease{
			SiteID: "site", SiteName: "Site", Protocol: core.IndexerNewznab, Fingerprint: "print", Name: "A.Release", Size: 5,
			Title: core.DownloadSubject{Kind: core.MediaKindSeries, TMDBID: 1, Name: "Zoë", Season: &season}, SealedRef: core.NewSecretText(sealedReference),
		},
		Look: core.DownloadLook{Number: 1, At: at, State: core.DownloadFailed, ClientState: "Failed", Location: "/data", Failure: "missing articles", EndedAt: &at, Skipped: core.DownloadSkipSize},
	}
}

func (f *fakeDownloads) answer(call string) (core.Download, error) {
	f.calls = append(f.calls, call)
	if f.err != nil {
		return core.Download{}, f.err
	}
	return f.download(), nil
}

func (f *fakeDownloads) Send(_ context.Context, accountID, releaseID, clientID string) (core.Download, bool, error) {
	download, err := f.answer("send " + accountID + " " + releaseID + " " + clientID)
	return download, err == nil && !f.open, err
}

func (f *fakeDownloads) SendAgain(_ context.Context, accountID, id string) (core.Download, error) {
	return f.answer("again " + accountID + " " + id)
}

func (f *fakeDownloads) Retry(_ context.Context, accountID, id string) (core.Download, error) {
	return f.answer("retry " + accountID + " " + id)
}

func (f *fakeDownloads) GiveUp(_ context.Context, id string) (core.Download, error) {
	return f.answer("give up " + id)
}

func (f *fakeDownloads) Handle(_ context.Context, id string) (core.Download, error) {
	return f.answer("handle " + id)
}

func (f *fakeDownloads) Plan(_ context.Context, id string) (core.DownloadRemovalPlan, error) {
	_, err := f.answer("plan " + id)
	return f.plan, err
}

func (f *fakeDownloads) Remove(_ context.Context, id string, way core.DownloadRemovalWay, fingerprint string) (core.Download, error) {
	download, err := f.answer(strings.TrimSpace("remove " + id + " " + string(way) + " " + fingerprint))
	if download.RemovedAt = download.CreatedAt; f.unclear {
		download.RemovedAt, download.Removal = time.Time{}, core.DownloadRemoval{ID: id, Way: way, At: download.CreatedAt, Until: download.CreatedAt.Add(time.Minute)}
	}
	return download, err
}

func (f *fakeDownloads) blocked(call string) (core.BlockedRelease, bool, error) {
	f.calls = append(f.calls, call)
	if f.err != nil {
		return core.BlockedRelease{}, false, f.err
	}
	return core.BlockedRelease{
		ID: blockedID, Fingerprint: "print", Hashes: core.TorrentHashes{One: "print"}, Name: "A.Release", SiteName: "Site", Protocol: core.IndexerTorznab,
		AccountID: "a", AccountName: "alice", BlockedAt: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC),
	}, !f.open, nil
}

func (f *fakeDownloads) BlockDownload(_ context.Context, accountID, id string) (core.BlockedRelease, bool, error) {
	return f.blocked("block " + accountID + " " + id)
}

func (f *fakeDownloads) BlockFound(_ context.Context, accountID, releaseID string) (core.BlockedRelease, bool, error) {
	return f.blocked("block found " + accountID + " " + releaseID)
}

func (f *fakeDownloads) Unblock(_ context.Context, id string) error {
	_, _, err := f.blocked("unblock " + id)
	return err
}

func (f *fakeDownloads) ListBlocked(_ context.Context, after *core.BlockedReleaseCursor, pageSize int) ([]core.BlockedRelease, error) {
	from := "the beginning"
	if after != nil {
		from = after.BlockedAt.Format(time.RFC3339Nano) + " " + after.ID
	}
	one, _, err := f.blocked("list blocked from " + from)
	return slices.Repeat([]core.BlockedRelease{one}, min(f.several, pageSize)), err
}

// BlockedFingerprints makes the results of every search blocked.
func (f *fakeDownloads) BlockedFingerprints(_ context.Context, fingerprints []string) ([]string, error) {
	f.marks = append(f.marks, len(fingerprints))
	return fingerprints, f.err
}

func (f *fakeDownloads) Get(_ context.Context, id string) (core.Download, error) {
	return f.answer("get " + id)
}

func (f *fakeDownloads) List(_ context.Context, filter core.DownloadFilter) ([]core.Download, error) {
	f.filter = filter
	found := make([]core.Download, min(f.several, filter.PageSize))
	for index := range found {
		found[index] = f.download()
	}
	return found, f.err
}

var sendBody = `{"release_id":"search.3","client_id":"` + strings.TrimPrefix(downloadClientPath, downloadClientsRoute+"/") + `"}`

func TestDownloadRoutes(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	h.downloads.several, h.downloadClients.pages = 3, 1
	for _, call := range []struct {
		method, path, body, schema, action string
		open                               bool
		status                             int
	}{
		{http.MethodPost, downloadsRoute, sendBody, "Download", "send", false, http.StatusCreated},
		{http.MethodPost, downloadsRoute, sendBody, "Download", "send", true, http.StatusOK},
		{http.MethodPost, downloadPath + "/send-again", "", "Download", "send_again", false, http.StatusCreated},
		{http.MethodPost, downloadPath + "/retry", "", "Download", "retry", false, http.StatusCreated},
		{http.MethodPost, downloadPath + "/give-up", "", "Download", "give_up", false, http.StatusOK},
		{http.MethodPost, downloadPath + "/handled", "", "Download", "handled", false, http.StatusOK},
		{http.MethodGet, downloadPath, "", "Download", "", false, http.StatusOK},
		{http.MethodGet, downloadsRoute + "?page_size=2&phase=uncertain&view=attention", "", "DownloadsResponse", "", false, http.StatusOK},
		{http.MethodGet, downloadTargetsRoute, "", "DownloadTargetsResponse", "", false, http.StatusOK},
	} {
		h.audit.reset()
		h.downloads.open = call.open
		response := h.sendJSON(t, call.method, call.path, call.body, cookie)
		if response.Code != call.status {
			t.Errorf("%s %s = %d %s, want %d", call.method, call.path, response.Code, response.Body, call.status)
			continue
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/"+call.schema)
		for _, hidden := range []string{sealedReference, "print", "10.0.0.5"} {
			if strings.Contains(response.Body.String(), hidden) {
				t.Errorf("%s %s shows %q", call.method, call.path, hidden)
			}
		}
		events := h.audit.snapshot()
		if call.action == "" && len(events) == 0 {
			continue
		}
		reason := ""
		if call.open { // Somebody else can have sent it.
			reason = "already_open"
		}
		if len(events) != 1 || events[0].Reason != reason || events[0].Action != "download."+call.action || events[0].Result != telemetry.AuditSuccess || events[0].Resource != "download:"+h.downloads.download().ID || events[0].Actor == "" {
			t.Errorf("%s %s: the security log has %+v", call.method, call.path, events)
		}
	}
	account := h.store.accounts["alice"].ID
	client := h.downloads.download().ClientID
	if want := "send " + account + " search.3 " + client; h.downloads.calls[0] != want {
		t.Errorf("the service got %q, want %q", h.downloads.calls[0], want)
	}
	if h.downloads.filter != (core.DownloadFilter{Phase: core.DownloadUnclear, View: core.DownloadViewAttention, PageSize: 3}) {
		t.Errorf("the filter is %+v", h.downloads.filter)
	}
}

// A person looks for the job in the client, so Bloom says what that client shows.
func TestDownloadNamesItsJob(t *testing.T) {
	t.Parallel()
	long, mark := strings.Repeat("Long.Name.", 20), core.DownloadMark("bloom-"+strings.Repeat("a", 26))
	for kind, want := range map[core.DownloadClientKind]string{
		core.DownloadClientSABnzbd:     long[:150] + " [" + string(mark) + "]",
		core.DownloadClientNZBGet:      long[:150] + " [" + string(mark) + "]",
		core.DownloadClientQBittorrent: string(mark),
	} {
		got := downloadDTO(core.Download{ClientKind: kind, Mark: mark, Release: core.DownloadRelease{Name: long}}, time.Now())
		if got.JobName != want {
			t.Errorf("%s shows %q, want %q", kind, got.JobName, want)
		}
	}
}

// What the page needs to say that files wait for somebody, by the clock of Bloom.
func TestDownloadSaysThatItIsLeftBehind(t *testing.T) {
	t.Parallel()
	ended := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	finished := core.Download{Phase: core.DownloadFollowing, EndedAt: ended, Look: core.DownloadLook{State: core.DownloadFinished, At: ended}}
	late := ended.Add(14 * 24 * time.Hour)
	if got := downloadDTO(finished, late.Add(-time.Second)); got.Leftover || !got.EndedAt.Equal(ended) || got.HandledAt != nil {
		t.Errorf("before 14 days: %+v", got)
	}
	if !downloadDTO(finished, late).Leftover {
		t.Error("after 14 days it is not left behind")
	}
	finished.HandledAt = late
	if got := downloadDTO(finished, late); got.Leftover || !got.HandledAt.Equal(late) {
		t.Errorf("handled: %+v", got)
	}
}

// Somebody sees how long nothing came, also when Bloom never saw a byte come.
func TestDownloadSaysHowLongItIsIdle(t *testing.T) {
	t.Parallel()
	idle := core.Download{Phase: core.DownloadFollowing, StalledAfter: time.Hour, Idle: 61*time.Minute + 900*time.Millisecond, Look: core.DownloadLook{State: core.DownloadDownloading, At: time.Now()}}
	if got := downloadDTO(idle, time.Now()); !got.Stalled || got.IdleSeconds != 3660 || got.LastByteAt != nil {
		t.Errorf("stalled %t for %d seconds, the last byte at %v", got.Stalled, got.IdleSeconds, got.LastByteAt)
	}
}

func TestDownloadRefusals(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	for name, test := range map[string]struct {
		err    error
		status int
		want   string
	}{
		"a release of somebody else": {core.ErrNotFound, 404, `"code":"not_found"`},
		"an old result":              {core.ErrReleaseExpired, 410, `"code":"search_expired"`},
		"a torrent for SABnzbd":      {queue.ErrOtherProtocol, 422, `"field":"client_id","code":"other_protocol"`},
		"another one is open":        {fmt.Errorf("replace: %w", core.ErrDownloadOpen), 409, `"code":"download_open"`},
		"another phase":              {fmt.Errorf("replace: %w", core.ErrDownloadPhase), 409, `"code":"download_in_other_phase"`},
		"no way to the file":         {fmt.Errorf("retry: %w", core.ErrDownloadRetry), 409, `"code":"download_cannot_be_retried"`},
		"another kind of client now": {core.ErrDownloadClientChanged, 409, `"code":"download_client_changed"`},
	} {
		h.downloads.err = test.err
		h.audit.reset()
		for _, call := range [][2]string{{downloadsRoute, sendBody}, {downloadPath + "/send-again", ""}, {downloadPath + "/retry", ""}, {downloadPath + "/give-up", ""}, {downloadPath + "/handled", ""}} {
			response := h.sendJSON(t, http.MethodPost, call[0], call[1], cookie)
			if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) {
				t.Errorf("%s: %s = %d %s, want %d %s", name, call[0], response.Code, response.Body, test.status, test.want)
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
		}
		// An operator reads in the security log what the person got as an answer.
		events := h.audit.snapshot()
		if len(events) != 5 || events[0].Result != telemetry.AuditFailure || events[0].Resource != "download:unresolved" || !strings.HasSuffix(test.want, `"code":"`+events[0].Reason+`"`) {
			t.Errorf("%s: the security log has %+v", name, events)
		}
	}
	h.downloads.err, h.downloads.calls = nil, nil
	for name, call := range map[string][3]string{
		"no release":       {http.MethodPost, downloadsRoute, strings.Replace(sendBody, "search.3", "", 1)},
		"no client":        {http.MethodPost, downloadsRoute, `{"release_id":"search.3"}`},
		"a wrong ID":       {http.MethodPost, downloadsRoute + "/5/give-up", ""},
		"an unknown phase": {http.MethodGet, downloadsRoute + "?phase=other", ""},
		"an unknown view":  {http.MethodGet, downloadsRoute + "?view=other", ""},
		"a wrong cursor":   {http.MethodGet, downloadsRoute + "?cursor=5", ""},
		"no page":          {http.MethodGet, downloadsRoute + "?page_size=0", ""},
	} {
		if response := h.sendJSON(t, call[0], call[1], call[2], cookie); response.Code != http.StatusUnprocessableEntity || len(h.downloads.calls) != 0 {
			t.Errorf("%s = %d %s, and %v ran", name, response.Code, response.Body, h.downloads.calls)
		}
	}
}

// DL-15: sending needs both permissions, and everything else the one for downloads.
func TestDownloadsNeedTheirPermissions(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	sends := [][2]string{{blockedReleasesRoute, blockBody}, {downloadsRoute, sendBody}, {downloadPath + "/send-again", ""}, {downloadPath + "/retry", ""}}
	others := [][3]string{
		{http.MethodGet, downloadsRoute, ""},
		{http.MethodGet, downloadPath, ""},
		{http.MethodGet, downloadTargetsRoute, ""},
		{http.MethodPost, downloadPath + "/give-up", ""},
		{http.MethodPost, downloadPath + "/handled", ""},
		{http.MethodGet, downloadPath + "/removal", ""},
		{http.MethodPost, downloadPath + "/removal", `{"way":"keep_files"}`},
		{http.MethodGet, blockedReleasesRoute, ""},
	}
	for name, test := range map[string]struct {
		permissions        []core.Permission
		maySend, mayManage bool
	}{
		"nothing":               {nil, false, false},
		"only the settings":     {[]core.Permission{core.PermissionAdminSettings}, false, false},
		"only searching":        {[]core.Permission{core.PermissionReleasesSearch}, false, false},
		"only downloads":        {[]core.Permission{core.PermissionDownloadsManage}, false, true},
		"searching and sending": {[]core.Permission{core.PermissionDownloadsManage, core.PermissionReleasesSearch}, true, true},
	} {
		h.authorization.permissions[h.store.accounts["alice"].ID] = test.permissions
		h.downloads.calls = nil
		for _, call := range sends {
			if response := h.sendJSON(t, http.MethodPost, call[0], call[1], cookie); (response.Code == http.StatusCreated) != test.maySend || !test.maySend && response.Code != http.StatusForbidden {
				t.Errorf("%s: %s = %d", name, call[0], response.Code)
			}
		}
		for _, call := range others {
			if response := h.sendJSON(t, call[0], call[1], call[2], cookie); (response.Code == http.StatusOK) != test.mayManage || !test.mayManage && response.Code != http.StatusForbidden {
				t.Errorf("%s: %s = %d", name, call[1], response.Code)
			}
		}
		if !test.mayManage && len(h.downloads.calls) != 0 {
			t.Errorf("%s: %v ran", name, h.downloads.calls)
		}
	}
}
