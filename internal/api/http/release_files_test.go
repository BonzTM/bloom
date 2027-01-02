package http

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	savedRelease    = "99999999-9999-4999-8999-999999999999.1000"
	releaseFilePath = "/api/v1/indexers/releases/" + savedRelease + "/file"
	savedSite       = "55555555-5555-4555-8555-555555555551"
)

// IX-9: a person gets the file with a name that every system can store.
func TestSaveTheFileOfARelease(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.releaseSearches.file = core.IndexerFile{Data: []byte("<nzb/>")}
	for name, test := range map[string]struct {
		title    string
		protocol core.IndexerProtocol
		kind     string
		want     string
	}{
		"an NZB":                     {"Big.Buck.Bunny.2008", core.IndexerNewznab, "application/x-nzb", "Big.Buck.Bunny.2008.nzb"},
		"a torrent":                  {"Big Buck Bunny", core.IndexerTorznab, "application/x-bittorrent", "Big Buck Bunny.torrent"},
		"a name with its ending":     {"bunny.NZB", core.IndexerNewznab, "application/x-nzb", "bunny.nzb"},
		"letters of other scripts":   {"Zoë 映画", core.IndexerNewznab, "application/x-nzb", "Zoë 映画.nzb"},
		"a path":                     {`../../etc/pass:wd\x?*"<>|`, core.IndexerNewznab, "application/x-nzb", "_.._etc_pass_wd_x______.nzb"},
		"a line break and a mark":    {"a\r\nSet-Cookie: b\u202egnp", core.IndexerNewznab, "application/x-nzb", "a__Set-Cookie_ bgnp.nzb"},
		"only what no file can have": {" .. ", core.IndexerNewznab, "application/x-nzb", "release.nzb"},
		"a very long name":           {strings.Repeat("ö", 200), core.IndexerNewznab, "application/x-nzb", strings.Repeat("ö", 75) + ".nzb"},
	} {
		h.releaseSearches.saved = core.FoundRelease{ID: savedRelease, SiteID: savedSite, Title: test.title, Protocol: test.protocol}
		h.audit.reset()
		got := h.sendJSON(t, http.MethodPost, releaseFilePath, "", cookie)
		way, parameters, err := mime.ParseMediaType(got.Header().Get("Content-Disposition"))
		if got.Code != http.StatusOK || got.Body.String() != "<nzb/>" || got.Header().Get("Content-Type") != test.kind || err != nil || way != "attachment" || parameters["filename"] != test.want {
			t.Errorf("%s: %d %q as %q %q, want %q", name, got.Code, got.Body, got.Header().Get("Content-Type"), got.Header().Get("Content-Disposition"), test.want)
		}
		if got.Header().Get("X-Content-Type-Options") != "nosniff" || got.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: the headers are %v", name, got.Header())
		}
		events := h.audit.snapshot()
		if len(events) != 1 || events[0].Action != "release.save" || events[0].Result != telemetry.AuditSuccess || events[0].Actor != h.store.accounts["alice"].ID ||
			events[0].Resource != "indexer_site:"+savedSite+"/release:"+savedRelease {
			t.Errorf("%s: the security log has %+v", name, events)
		}
		if text := fmt.Sprintf("%+v", events); strings.Contains(text, test.title) {
			t.Errorf("%s: the security log has the title", name)
		}
	}
	if h.releaseSearches.account != h.store.accounts["alice"].ID || h.releaseSearches.savedID != savedRelease {
		t.Errorf("the service got %q for %q", h.releaseSearches.savedID, h.releaseSearches.account)
	}
}

func TestSaveAMagnetLink(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	const magnet = "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=a"
	h.releaseSearches.saved = core.FoundRelease{ID: savedRelease, SiteID: savedSite, Title: "a", Protocol: core.IndexerTorznab}
	h.releaseSearches.file = core.IndexerFile{Magnet: core.NewSecretText(magnet)}
	got := h.sendJSON(t, http.MethodPost, releaseFilePath, "", cookie)
	if want := `{"magnet":"` + strings.ReplaceAll(magnet, "&", `\u0026`) + `"}`; got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != want {
		t.Errorf("POST = %d %s, want %s", got.Code, got.Body, want)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), got.Body.Bytes(), "#/components/schemas/ReleaseMagnet")
	if text := fmt.Sprintf("%+v", h.audit.snapshot()); strings.Contains(text, "magnet") {
		t.Errorf("the security log has the link: %s", text)
	}
}

func TestSaveAFileFails(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	until := h.clock.Now().Add(3 * time.Hour)
	failed := func(kind core.IndexerErrorKind) error { return &core.IndexerError{Operation: "fetch", Kind: kind} }
	for name, test := range map[string]struct {
		err          error
		status       int
		want, reason string
	}{
		"the daily limit":       {&core.IndexerPauseError{Pause: core.IndexerPauseLimit, Until: until}, 429, `"code":"indexer_site_waits","message":*,"reason":"daily_limit","until":"` + until.Format(time.RFC3339) + `"`, "daily_limit"},
		"after a failure":       {&core.IndexerPauseError{Pause: core.IndexerPauseWait, Until: until, Reason: "unauthorized"}, 429, `"reason":"unauthorized","until":`, "unauthorized"},
		"a moved site":          {fmt.Errorf("%w: cipher", core.ErrReleaseMoved), 409, `"code":"release_moved"`, "release_moved"},
		"a site that is off":    {core.ErrIndexerSiteOff, 409, `"code":"indexer_site_off"`, "indexer_site_off"},
		"a busy site":           {core.ErrIndexerBusy, 409, `"code":"indexer_site_busy"`, "indexer_site_busy"},
		"a file that is gone":   {failed(core.IndexerGone), 422, `"code":"indexer_check_failed","message":*,"reason":"gone"`, "gone"},
		"a web page":            {failed(core.IndexerMalformed), 422, `"reason":"malformed"`, "malformed"},
		"a file over the limit": {failed(core.IndexerTooLarge), 422, `"reason":"too_large"`, "too_large"},
		"yesterday":             {core.ErrReleaseExpired, 410, `"code":"search_expired"`, "search_expired"},
		"somebody else":         {core.ErrNotFound, 404, `"code":"not_found"`, "not_found"},
		"off in the middle":     {stoppedBy(core.ErrModuleOff), 404, `"code":"module_disabled"`, "module_disabled"},
		"a broken database":     {errors.New("disk"), 500, `"code":"internal"`, "internal"},
	} {
		h.audit.reset()
		h.releaseSearches.err = test.err
		got := h.sendJSON(t, http.MethodPost, releaseFilePath, "", cookie)
		want := strings.Split(test.want, "*")
		if got.Code != test.status || !strings.Contains(got.Body.String(), want[0]) || !strings.Contains(got.Body.String(), want[len(want)-1]) || got.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s = %d %s, want %d %s", name, got.Code, got.Body, test.status, test.want)
		}
		if retry := got.Header().Get("Retry-After"); (test.status == 429) != (retry == "10800") {
			t.Errorf("%s: Retry-After is %q", name, retry)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), got.Body.Bytes(), "#/components/schemas/ErrorResponse")
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Result != telemetry.AuditFailure || events[0].Reason != test.reason {
			t.Errorf("%s: the security log has %+v, want the reason %s", name, events, test.reason)
		}
	}
}

// A file can have 100 MiB, so only two are on their way at a time. A third one waits.
func TestFilesDoNotFillTheMemory(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.releaseSearches.saved = core.FoundRelease{ID: savedRelease, SiteID: savedSite, Title: "a", Protocol: core.IndexerNewznab}
	h.server.saving <- struct{}{}
	h.server.saving <- struct{}{}
	done := make(chan int)
	go func() { done <- h.sendJSON(t, http.MethodPost, releaseFilePath, "", cookie).Code }()
	select {
	case code := <-done:
		t.Fatalf("the third file came at once with %d", code)
	case <-time.After(50 * time.Millisecond):
	}
	if calls := h.releaseSearches.calls; calls != 0 {
		t.Errorf("the site was asked %d times while the third file waits", calls)
	}
	<-h.server.saving
	if code := <-done; code != http.StatusOK {
		t.Errorf("the third file = %d", code)
	}
}
