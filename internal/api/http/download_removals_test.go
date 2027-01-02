package http

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// DL-12, DL-15: what a person reads before and after a removal, and what the security log keeps.
func TestDownloadRemoval(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	h.downloads.plan = core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles, Size: 5, Folder: "/data", Inside: true}
	response := h.sendJSON(t, http.MethodGet, downloadPath+"/removal", "", cookie)
	if want := `{"way":"keep_files","size":5,"folder":"/data","inside":true}`; response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != want {
		t.Errorf("the question = %d %s, want %s", response.Code, response.Body, want)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/DownloadRemovalPlan")
	h.downloads.plan.Asked, h.downloads.plan.Seeded = core.Seeding{Time: 72 * time.Hour, Percent: 110}, core.Seeding{Time: 31*time.Hour + 59*time.Second, Percent: 42}
	response = h.sendJSON(t, http.MethodGet, downloadPath+"/removal", "", cookie)
	if want := `"seeding":{"asked_minutes":4320,"asked_ratio":1.1,"minutes":1860,"ratio":0.42}`; !strings.Contains(response.Body.String(), want) {
		t.Errorf("the question = %s, want %s", response.Body, want)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/DownloadRemovalPlan")
	for reason, test := range map[string]struct {
		way     string
		unclear bool
		want    string
	}{
		"keep_files":         {"keep_files", false, `"removed_at":"2027-01-02T12:00:00Z"`},
		"pause_unclear":      {"pause", true, `"removal":{"way":"pause","state":`},
		"keep_files_unclear": {"keep_files", true, `"removal":{"way":"keep_files","state":`},
	} {
		h.audit.reset()
		h.downloads.calls, h.downloads.unclear = nil, test.unclear
		response := h.sendJSON(t, http.MethodPost, downloadPath+"/removal", `{"way":"`+test.way+`"}`, cookie)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), test.want) {
			t.Errorf("%s = %d %s, want %s", reason, response.Code, response.Body, test.want)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/Download")
		id := h.downloads.download().ID
		if want := "remove " + id + " " + test.way; len(h.downloads.calls) != 1 || h.downloads.calls[0] != want {
			t.Errorf("%s: the service got %q, want %q", reason, h.downloads.calls, want)
		}
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Action != "download.remove" || events[0].Reason != reason || events[0].Result != telemetry.AuditSuccess || events[0].Resource != "download:"+id {
			t.Errorf("%s: the security log has %+v", reason, events)
		}
	}
}

// A script that leaves the way out, or asks for more than the question offers, changes nothing.
func TestDownloadRemovalRefusals(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	for _, body := range []string{`{}`, `{"way":""}`, `{"way":"delete_files"}`, `{"way":"keep_files","fingerprint":"1.print"}`, `{"way":"delete_files","fingerprint":"` + strings.Repeat("x", 201) + `"}`, `{"way":"keep_files","files":"delete"}`, ``} {
		if response := h.sendJSON(t, http.MethodPost, downloadPath+"/removal", body, cookie); response.Code < 400 || response.Code >= 500 || len(h.downloads.calls) != 0 {
			t.Errorf("%s = %d %s, and %v ran", body, response.Code, response.Body, h.downloads.calls)
		}
	}
	for reason, test := range map[string]struct {
		err    error
		status int
		want   string
	}{
		"download_removal_changed": {fmt.Errorf("remove: %w", core.ErrDownloadRemovalChanged), http.StatusConflict, `"code":"download_removal_changed"`},
		"download_files_changed":   {core.ErrDownloadFilesChanged, http.StatusConflict, `"code":"download_files_changed"`},
		"download_in_other_phase":  {core.ErrDownloadPhase, http.StatusConflict, `"code":"download_in_other_phase"`},
		"job_gone":                 {downloader.Failure(core.DownloadClientSABnzbd, "remove", core.DownloadClientJobGone), http.StatusUnprocessableEntity, `"reason":"job_gone"`},
		"not_found":                {core.ErrNotFound, http.StatusNotFound, `"code":"not_found"`},
	} {
		h.downloads.err = test.err
		h.audit.reset()
		for method, body := range map[string]string{http.MethodGet: "", http.MethodPost: `{"way":"keep_files"}`} {
			response := h.sendJSON(t, method, downloadPath+"/removal", body, cookie)
			if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) {
				t.Errorf("%s: %s = %d %s, want %d %s", reason, method, response.Code, response.Body, test.status, test.want)
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
		}
		if events := h.audit.snapshot(); len(events) != 1 || events[0].Result != telemetry.AuditFailure || events[0].Reason != reason {
			t.Errorf("%s: the security log has %+v", reason, events)
		}
	}
}

// The page shows a removal without an answer, and who or what handled a download.
func TestDownloadSaysHowItsRemovalStands(t *testing.T) {
	t.Parallel()
	at := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	asked := core.Download{
		Phase: core.DownloadFollowing, HandledAt: at, HandledHow: core.DownloadHandledByPause,
		Removal: core.DownloadRemoval{Way: core.DownloadRemovalPauses, At: at, Until: at.Add(time.Minute)},
	}
	for after, want := range map[time.Duration]core.DownloadRemovalState{time.Second: core.DownloadRemovalRuns, time.Hour: core.DownloadRemovalUnclear} {
		if got := downloadDTO(asked, at.Add(after)); got.Removal == nil || got.Removal.State != want || got.HandledHow != core.DownloadHandledByPause {
			t.Errorf("after %s: %+v", after, got.Removal)
		}
	}
	asked.Look.At = at.Add(2 * time.Minute)
	if got := downloadDTO(asked, at.Add(time.Hour)).Removal; got.State != core.DownloadRemovalFailed {
		t.Errorf("the job is still there: %+v", got)
	}
}

// DL-12: the person reads how many files there are, how large, and the first ones.
func TestDownloadDeletionQuestion(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	files := make([]core.DownloadFile, 30)
	for index := range files {
		files[index] = core.DownloadFile{Path: fmt.Sprintf("/data/%02d", index), Size: 10}
	}
	h.downloads.plan = core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles, Deletion: &core.DownloadDeletionPlan{Files: files, Fingerprint: "1.print", Trash: true}}
	response := h.sendJSON(t, http.MethodGet, downloadPath+"/removal", "", cookie)
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/DownloadRemovalPlan")
	if body := response.Body.String(); !strings.Contains(body, `"deletion":{"fingerprint":"1.print","count":30,"size":300,"files":[{"path":"/data/00","size":10}`) || !strings.Contains(body, `"trash":true`) || strings.Count(body, `"path"`) != 20 {
		t.Errorf("the question = %s", body)
	}
	h.downloads.plan.Deletion = &core.DownloadDeletionPlan{Refusal: core.DownloadFilesShared}
	if response = h.sendJSON(t, http.MethodGet, downloadPath+"/removal", "", cookie); !strings.Contains(response.Body.String(), `"deletion":{"refusal":"shared"}`) {
		t.Errorf("the refusal = %s", response.Body)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/DownloadRemovalPlan")
	h.audit.reset()
	h.downloads.calls = nil
	response = h.sendJSON(t, http.MethodPost, downloadPath+"/removal", `{"way":"delete_files","fingerprint":"1.print"}`, cookie)
	if response.Code != http.StatusOK || len(h.downloads.calls) != 1 || !strings.HasSuffix(h.downloads.calls[0], " delete_files 1.print") {
		t.Errorf("the deletion = %d, and the service got %q", response.Code, h.downloads.calls)
	}
	if events := h.audit.snapshot(); len(events) != 1 || events[0].Action != "download.remove" || events[0].Reason != "delete_files" {
		t.Errorf("the security log has %+v", events)
	}
}
