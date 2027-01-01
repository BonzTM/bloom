package sabnzbd

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// What the two real programs said about the same jobs.
func TestDL8RecordedJobs(t *testing.T) {
	t.Parallel()
	running := []string{
		"Long Film 2025: downloading Downloading", "Waiting Film: queued Downloading", "Paused Film: paused Paused",
	}
	paused := []string{"Long Film 2025: paused Queued", "Waiting Film: paused Queued", "Paused Film: paused Paused"}
	history := map[string]string{
		"Single Film 2026":   "processing Running at /config/incomplete/",
		"Good Show S01E02":   "finished Completed at /config/complete/tv/",
		"Broken Show S01E01": "failed Failed at /config/incomplete/",
	}
	for _, recordedVersion := range []string{"4.2.0", "5.2.1"} {
		for queue, want := range map[string][]string{"queue": running, "queue-paused": paused} {
			s := newStandin(t)
			s.answers["queue"], s.answers["history"] = recorded(t, recordedVersion, queue), recorded(t, recordedVersion, "history")
			found, err := s.client(testKey).Jobs(t.Context())
			if err != nil || len(found.Jobs) != 6 || len(found.Skipped) != 0 {
				t.Fatalf("%s: %d jobs, %+v skipped, %v", recordedVersion, len(found.Jobs), found.Skipped, err)
			}
			for index, job := range found.Jobs {
				title, _, _ := strings.Cut(job.Name, " [")
				got := fmt.Sprintf("%s: %s %s", title, job.State, job.ClientState)
				if index < 3 && (got != want[index] || job.Size != 2998927 || job.Left <= 0 || job.Left > job.Size || job.Location != "" || !job.EndedAt.IsZero()) {
					t.Errorf("%s %s: %s %+v, want %s", recordedVersion, queue, got, job, want[index])
				}
				ended := job.State == core.DownloadFinished || job.State == core.DownloadFailed
				if index >= 3 && (fmt.Sprintf("%s %s at %s%s", job.State, job.ClientState, strings.TrimSuffix(job.Location, job.Name), "") != history[title] || job.EndedAt.IsZero() == ended) {
					t.Errorf("%s: %s %+v, want %s", recordedVersion, title, job, history[title])
				}
				if (job.State == core.DownloadFailed) != strings.HasPrefix(job.Failure, "Download failed - Not on your server(s)") {
					t.Errorf("%s: the failure is %q", title, job.Failure)
				}
				if job.ID == "" || !job.Mark.Valid() || job.Category != "bloom-tv" || job.Archived {
					t.Errorf("%s: %+v", title, job)
				}
			}
		}
	}
}

// DL-8: one row for each state of the research table, in the queue and in the history.
func TestDL8EachState(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		place, word string
		head        map[string]any
		more        map[string]any
		want        core.DownloadState
	}{
		{place: "queue", word: "Queued", want: core.DownloadQueued},
		{place: "queue", word: "Propagating", want: core.DownloadQueued},
		{place: "queue", word: "Checking", want: core.DownloadQueued},
		{place: "queue", word: "Grabbing", want: core.DownloadQueued},
		{place: "queue", word: "Downloading", want: core.DownloadDownloading},
		{place: "queue", word: "Fetching", want: core.DownloadDownloading},
		{place: "queue", word: "Paused", want: core.DownloadPaused},
		{place: "queue", word: "Queued", head: map[string]any{"paused": true}, want: core.DownloadPaused},
		{place: "queue", word: "Downloading", head: map[string]any{"status": "Paused"}, want: core.DownloadPaused},
		{place: "queue", word: "Downloading", head: map[string]any{"paused": true}, more: map[string]any{"priority": "Force"}, want: core.DownloadDownloading},
		{place: "queue", word: "Downloading", head: map[string]any{"paused": true}, more: map[string]any{"priority": 2}, want: core.DownloadDownloading},
		{place: "queue", word: "Downloading", more: map[string]any{"priority": 0}, want: core.DownloadDownloading},
		{place: "queue", word: "Deleted", want: core.DownloadUnknown},
		{place: "queue", word: "Dancing", head: map[string]any{"paused": true}, want: core.DownloadUnknown},
		{place: "history", word: "Queued", want: core.DownloadProcessing},
		{place: "history", word: "QuickCheck", want: core.DownloadProcessing},
		{place: "history", word: "Verifying", want: core.DownloadProcessing},
		{place: "history", word: "Repairing", want: core.DownloadProcessing},
		{place: "history", word: "Fetching", want: core.DownloadProcessing},
		{place: "history", word: "Extracting", want: core.DownloadProcessing},
		{place: "history", word: "Moving", want: core.DownloadProcessing},
		{place: "history", word: "Running", want: core.DownloadProcessing},
		{place: "history", word: "Completed", want: core.DownloadFinished},
		{place: "history", word: "Failed", want: core.DownloadFailed},
		{place: "history", word: "Dancing", want: core.DownloadUnknown},
		{place: "history", word: "", want: core.DownloadUnknown},
	} {
		s := newStandin(t)
		s.answers[test.place] = says(list(t, test.place, test.head, slot(map[string]any{"status": test.word}, test.more)))
		found, err := s.client(testKey).Jobs(t.Context())
		if err != nil || len(found.Jobs) != 1 || found.Jobs[0].State != test.want || found.Jobs[0].ClientState != test.word {
			t.Errorf("%s %q %v %v: %+v, %v; want %s", test.place, test.word, test.head, test.more, found, err, test.want)
		}
	}
}

// SABnzbd works from the top. The job of somebody else takes its turn too.
func TestDL8OnlyTheFirstJobDownloads(t *testing.T) {
	t.Parallel()
	row := func(id, name, status string) map[string]any {
		return slot(map[string]any{"nzo_id": id, "filename": name, "status": status})
	}
	s := newStandin(t)
	s.answers["queue"] = says(list(t, "queue", nil, row("1", named("Paused", "a"), "Paused"), row("2", "Somebody else's", "Downloading"), row("3", named("Waits", "b"), "Downloading")))
	found, err := s.client(testKey).Jobs(t.Context())
	if err != nil || len(found.Jobs) != 2 || found.Jobs[0].State != core.DownloadPaused || found.Jobs[1].State != core.DownloadQueued {
		t.Errorf("%+v, %v", found, err)
	}
}

// DL-8: a broken record is reported with its reason, and the others are current. A broken
// record of somebody else is nobody's business.
func TestDL8BrokenRecords(t *testing.T) {
	t.Parallel()
	good := slot(map[string]any{"nzo_id": "good", "filename": named("Good", "g"), "name": named("Good", "g"), "status": "Paused"})
	for name, test := range map[string]struct {
		broken any
		want   core.DownloadSkip
	}{
		"no ID":                {slot(map[string]any{"nzo_id": nil, "status": "Paused"}), core.DownloadSkipID},
		"an ID that is a list": {slot(map[string]any{"nzo_id": []int{1}}), core.DownloadSkipUnreadable},
		"only a text":          {named("Film", "a"), core.DownloadSkipUnreadable},
		"no size":              {slot(map[string]any{"mb": "much", "bytes": -1}), core.DownloadSkipSize},
		"a size that is NaN":   {slot(map[string]any{"mb": "NaN", "bytes": -1}), core.DownloadSkipSize},
		"an endless size":      {slot(map[string]any{"mbleft": "Inf", "bytes": -1}), core.DownloadSkipSize},
		"a negative size":      {slot(map[string]any{"mbleft": "-1", "bytes": -1}), core.DownloadSkipSize},
		"somebody else's":      {slot(map[string]any{"nzo_id": []int{1}, "filename": "x", "name": "x"}), ""},
		"nothing":              {nil, ""},
	} {
		for _, place := range []string{"queue", "history"} {
			s := newStandin(t)
			s.answers[place] = says(list(t, place, nil, test.broken, good))
			if place == "history" {
				s.answers["history"] = onlyWithoutArchive(says(list(t, place, nil, test.broken, good)))
			}
			found, err := s.client(testKey).Jobs(t.Context())
			if err != nil || len(found.Jobs) != 1 || found.Jobs[0].ID != "good" {
				t.Errorf("%s in the %s: %+v, %v", name, place, found, err)
			}
			want := []core.SkippedDownloadJob(nil)
			if test.want != "" {
				want = []core.SkippedDownloadJob{{Mark: mark("a"), Reason: test.want}}
			}
			if !reflect.DeepEqual(found.Skipped, want) {
				t.Errorf("%s in the %s: skipped %+v, want %+v", name, place, found.Skipped, want)
			}
		}
	}
}

func onlyWithoutArchive(answer func(http.ResponseWriter, request)) func(http.ResponseWriter, request) {
	return func(w http.ResponseWriter, one request) {
		if one.values["archive"] == "1" {
			answer = says(`{"history":{"noofslots":0,"slots":[]}}`)
		}
		answer(w, one)
	}
}

// A job that moves while Bloom reads is there once, in its later place. Before 4.3, both
// questions about the history have the same answer.
func TestJobsAreThereOnce(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	s.answers["queue"] = says(list(t, "queue", nil, slot(map[string]any{"status": "Downloading"})))
	s.answers["history"] = says(list(t, "history", nil, slot(map[string]any{"status": "Completed", "storage": "/done/film.mkv", "completed": 1798842261, "archive": true})))
	found, err := s.client(testKey).Jobs(t.Context())
	if err != nil || len(found.Jobs) != 1 {
		t.Fatalf("%+v, %v", found, err)
	}
	if job := found.Jobs[0]; job.State != core.DownloadFinished || job.Location != "/done/film.mkv" || !job.Archived || job.EndedAt.Unix() != 1798842261 {
		t.Errorf("job %+v", job)
	}
	calls := s.received("history")
	if len(calls) != 2 || calls[0].values["archive"] != "0" || calls[1].values["archive"] != "1" || calls[0].values["search"] != "bloom-" {
		t.Errorf("calls %v", calls)
	}
}

// A long list comes in pages. One without an end is an error, because a cut list would
// make downloads missing.
func TestLongLists(t *testing.T) {
	t.Parallel()
	pagesOf := func(total int) func(http.ResponseWriter, request) {
		return func(w http.ResponseWriter, one request) {
			start, err := strconv.Atoi(one.values["start"])
			if err != nil {
				t.Error(err)
			}
			slots := make([]any, 0, pageSize)
			for number := start; number < min(start+pageSize, total); number++ {
				slots = append(slots, slot(map[string]any{"nzo_id": strconv.Itoa(number), "status": "Downloading"}))
			}
			says(list(t, "queue", map[string]any{"noofslots": total}, slots...))(w, one)
		}
	}
	s := newStandin(t)
	s.answers["queue"] = pagesOf(450)
	found, err := s.client(testKey).Jobs(t.Context())
	if err != nil || len(found.Jobs) != 450 || len(s.received("queue")) != 3 {
		t.Fatalf("%d jobs in %d calls, %v", len(found.Jobs), len(s.received("queue")), err)
	}
	downloads := 0
	for _, job := range found.Jobs {
		if job.State == core.DownloadDownloading {
			downloads++
		}
	}
	if downloads != 1 {
		t.Errorf("%d jobs download at once over the pages", downloads)
	}
	s.answers["queue"] = pagesOf(pageSize*maxPages + 1)
	if _, err = s.client(testKey).Jobs(t.Context()); reasonOf(t, err) != core.DownloadClientMalformed || !strings.Contains(err.Error(), "10,000") {
		t.Errorf("error %v", err)
	}
}

func TestJobsNeedAWholeAnswer(t *testing.T) {
	t.Parallel()
	for _, wrong := range []string{`{}`, `{"queue":{}}`, `{"queue":{"slots":null}}`, `{"queue":[]}`, `[]`, `no JSON`, ``} {
		s := newStandin(t)
		s.answers["queue"] = says(wrong)
		if found, err := s.client(testKey).Jobs(t.Context()); reasonOf(t, err) != core.DownloadClientMalformed {
			t.Errorf("%s: %+v, %v", wrong, found, err)
		}
	}
}
