package nzbget

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// DL-8 with the answers of the oldest and the newest version: a job for each end, and one
// of somebody else.
func TestDL8RecordedJobs(t *testing.T) {
	t.Parallel()
	for version, locked := range map[string]core.DownloadState{"16.4": core.DownloadFailed, "26.3": core.DownloadNeedsAttention} {
		s := newStandin(t)
		for _, method := range []string{"status", "listgroups", "history"} {
			s.answers[method] = recorded(t, version+"-"+method)
		}
		found, err := s.client().Jobs(t.Context())
		if err != nil || len(found.Skipped) != 0 {
			t.Fatalf("%s: %+v, %v", version, found, err)
		}
		got := map[string]core.DownloadJob{}
		for _, job := range found.Jobs {
			title, _, _ := strings.Cut(job.Name, " [")
			got[title] = job
		}
		want := map[string]core.DownloadState{
			"Waits for its processing": core.DownloadProcessing, "Runs": core.DownloadDownloading, "Waits": core.DownloadQueued, "Paused": core.DownloadPaused,
			"Finished": core.DownloadFinished, "Par failed": core.DownloadFailed, "Unpack failed": core.DownloadFailed, "Needs a password": locked,
			"Marked good": core.DownloadFinished, "Not an NZB": core.DownloadFailed, "Hidden": core.DownloadFinished,
		}
		for title, state := range want {
			if got[title].State != state || got[title].ID == "" {
				t.Errorf("%s: %s is %+v, want %s", version, title, got[title], state)
			}
		}
		if len(found.Jobs) != len(want) {
			t.Errorf("%s: %d jobs, want %d", version, len(found.Jobs), len(want))
		}
		checkRecorded(t, version, got)
	}
}

func checkRecorded(t *testing.T, version string, got map[string]core.DownloadJob) {
	t.Helper()
	runs, finished, failed, gone := got["Runs"], got["Finished"], got["Unpack failed"], got["Hidden"]
	if runs.Size != 4000000 || runs.Left <= 0 || runs.Left >= runs.Size || !runs.EndedAt.IsZero() || runs.Category != "bloom-tv" {
		t.Errorf("%s: runs %+v", version, runs)
	}
	if finished.Location != "/w/d/tv/"+finished.Name || finished.EndedAt.Year() != 2027 || finished.Archived {
		t.Errorf("%s: finished %+v", version, finished)
	}
	// 26.3 names a final folder too, where nothing is.
	if !strings.HasPrefix(failed.Location, "/w/d/inter/Unpack failed [") || failed.ClientState != "FAILURE/UNPACK" {
		t.Errorf("%s: failed %+v", version, failed)
	}
	if !gone.Archived || gone.Location != "" || gone.Size != 350000 {
		t.Errorf("%s: hidden %+v", version, gone)
	}
}

func TestDL8EachState(t *testing.T) {
	t.Parallel()
	queue := map[string]core.DownloadState{"FETCHING": core.DownloadQueued, "NEW_WORD": core.DownloadUnknown}
	for _, word := range []string{"PP_QUEUED", "LOADING_PARS", "VERIFYING_SOURCES", "REPAIRING", "VERIFYING_REPAIRED", "RENAMING", "UNPACKING", "MOVING", "POST_UNPACK_RENAMING", "EXECUTING_SCRIPT", "PP_FINISHED", "QS_QUEUED", "QS_EXECUTING"} {
		queue[word] = core.DownloadProcessing
	}
	history := map[string]core.DownloadState{
		"SUCCESS/ALL": core.DownloadFinished, "SUCCESS/HEALTH": core.DownloadFinished, "WARNING/SCRIPT": core.DownloadNeedsAttention, "WARNING/SPACE": core.DownloadNeedsAttention,
		"FAILURE/MOVE": core.DownloadFailed, "FAILURE/HEALTH": core.DownloadFailed, "DELETED/MANUAL": core.DownloadFailed, "DELETED/COPY": core.DownloadFailed, "OTHER/WORD": core.DownloadUnknown,
	}
	for method, words := range map[string]map[string]core.DownloadState{"listgroups": queue, "history": history} {
		for word, want := range words {
			s := newStandin(t)
			s.answers[method] = result(record(t, map[string]any{"Status": word}))
			found, err := s.client().Jobs(t.Context())
			if err != nil || len(found.Jobs) != 1 || found.Jobs[0].State != want || found.Jobs[0].ClientState != word {
				t.Errorf("%s: %+v, %v; want %s", word, found, err, want)
			}
		}
	}
}

// Somebody pauses NZBGet as a whole. Its jobs still say QUEUED, and only one with the
// highest priority goes on.
func TestDL8AWholeQueueIsPaused(t *testing.T) {
	t.Parallel()
	for priority, want := range map[int]core.DownloadState{0: core.DownloadPaused, 100: core.DownloadPaused, 900: core.DownloadQueued} {
		s := newStandin(t)
		s.answers["status"] = result(`{"DownloadPaused":true}`)
		s.answers["listgroups"] = result(record(t, map[string]any{"Status": "QUEUED", "MaxPriority": priority}))
		if found, err := s.client().Jobs(t.Context()); err != nil || len(found.Jobs) != 1 || found.Jobs[0].State != want || found.Jobs[0].QueuePaused != (want == core.DownloadPaused) {
			t.Errorf("priority %d: %+v, %v; want %s", priority, found, err, want)
		}
	}
}

// Somebody, or Bloom, paused this job itself. That stays so when the queue goes on.
func TestDL8AJobIsPausedInAPausedQueue(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	s.answers["status"] = result(`{"DownloadPaused":true}`)
	s.answers["listgroups"] = result(record(t, map[string]any{"Status": "PAUSED"}))
	if found, err := s.client().Jobs(t.Context()); err != nil || len(found.Jobs) != 1 || found.Jobs[0].State != core.DownloadPaused || found.Jobs[0].QueuePaused {
		t.Errorf("%+v, %v", found, err)
	}
}

func TestDL8BrokenRecords(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	name := func(letter string) string { return `"NZBName":"Film [` + string(mark(letter)) + `]"` }
	s.answers["listgroups"] = result(`[{"NZBID":1,` + name("a") + `,"Status":5},{` + name("b") + `,"Status":"QUEUED"},
		{"NZBID":3,` + name("c") + `,"Status":"QUEUED","FileSizeHi":-1},{"NZBID":4,` + name("d") + `,"Status":"QUEUED"},{"NZBID":"x","NZBName":"Somebody else"}]`)
	found, err := s.client().Jobs(t.Context())
	want := []core.SkippedDownloadJob{{Mark: mark("a"), Reason: core.DownloadSkipUnreadable}, {Mark: mark("b"), Reason: core.DownloadSkipID}, {Mark: mark("c"), Reason: core.DownloadSkipSize}}
	if err != nil || !slices.Equal(found.Skipped, want) || len(found.Jobs) != 1 || found.Jobs[0].ID != "4" {
		t.Errorf("%+v, %v", found, err)
	}
	for method, answer := range map[string]string{"status": `{}`, "listgroups": `null`, "history": `{}`} {
		s := newStandin(t)
		s.answers[method] = result(answer)
		if jobs, err := s.client().Jobs(t.Context()); downloader.ReasonOf(err) != core.DownloadClientMalformed {
			t.Errorf("%s: %+v, %v", method, jobs, err)
		}
	}
}

// A release of 3 GB and one of 9 GB. 16.4 writes the lower half with a sign for a hidden job.
func TestLargeSizes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ high, low, want int64 }{{0, 3000000000, 3000000000}, {0, -1294967296, 3000000000}, {2, 410065408, 9000000000}} {
		s := newStandin(t)
		s.answers["history"] = result(record(t, map[string]any{"FileSizeHi": test.high, "FileSizeLo": test.low}))
		if found, err := s.client().Jobs(t.Context()); err != nil || len(found.Jobs) != 1 || found.Jobs[0].Size != test.want {
			t.Errorf("%+v: %+v, %v", test, found, err)
		}
	}
}

// A script of the operator moved the files of a finished job. And a job moves to the history
// between the two answers, so it is in both.
func TestTheLastPlaceCounts(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	s.answers["listgroups"] = result(record(t, map[string]any{"Status": "PP_FINISHED"}))
	s.answers["history"] = result(record(t, map[string]any{"FinalDir": "/library/Film"}))
	found, err := s.client().Jobs(t.Context())
	if err != nil || len(found.Jobs) != 1 || found.Jobs[0].State != core.DownloadFinished || found.Jobs[0].Location != "/library/Film" || !found.Jobs[0].EndedAt.Equal(time.Unix(1798844213, 0)) {
		t.Errorf("%+v, %v", found, err)
	}
}

// A year of downloads, because NZBGet has no pages.
func TestALongHistory(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	records := make([]json.RawMessage, 5000)
	for index := range records {
		records[index] = json.RawMessage(fmt.Sprintf(`{"NZBID":%d,"Name":"x [%s]","Kind":"DUP","Status":"SUCCESS/HIDDEN","Parameters":%q}`, index+1, mark("a"), strings.Repeat("p", 2000)))
	}
	body, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	s.answers["history"] = result(string(body))
	if found, err := s.client().Jobs(t.Context()); err != nil || len(found.Jobs) != len(records) {
		t.Errorf("%d jobs, %v", len(found.Jobs), err)
	}
}
