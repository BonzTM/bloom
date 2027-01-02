package qbittorrent

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// What the two real programs said about the same torrents.
func TestDL8RecordedJobs(t *testing.T) {
	t.Parallel()
	for version, size := range map[string]int{"5.0.0": 37768, "5.3.2": 25000} { // 5.0.0 counts the filling of a hybrid torrent.
		s := newStandin(t, version)
		s.answers["torrents/info"] = text(http.StatusOK, string(recorded(t, version+"-info.json")))
		found, err := s.client().Jobs(t.Context())
		if err != nil || len(found.Skipped) != 0 {
			t.Fatalf("%+v, %v", found.Skipped, err)
		}
		got := make([]string, 0, len(found.Jobs))
		for _, job := range found.Jobs {
			got = append(got, fmt.Sprint(job.Name, " ", job.Mark[6:7], " ", job.State, " ", job.ClientState, " ", job.Size, " ", job.Left, " ", !job.EndedAt.IsZero(), " ", job.Location))
		}
		slices.Sort(got)
		folder := func(letter string) string { return "/downloads/tv/Show [" + string(mark(letter)) + "]" }
		want := []string{
			"Good Show S01E01 a finished stalledUP 50900 0 true " + folder("a") + "/Show S01E01",
			"Mag d downloading metaDL 0 0 false ",
			"Private c paused stoppedDL 1000 1000 false " + folder("c") + "/Private/p.bin",
			fmt.Sprint("Waiting Film b downloading stalledDL ", size, " ", size, " false ", folder("b"), "/Hybrid"),
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n%s\nwant\n%s", version, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// DL-8: one row for each state of the research table.
func TestDL8EachState(t *testing.T) {
	t.Parallel()
	rows := map[core.DownloadState][]string{
		core.DownloadQueued:      {"queuedDL", "checkingDL", "checkingResumeData"},
		core.DownloadDownloading: {"downloading", "forcedDL", "metaDL", "forcedMetaDL", "stalledDL"},
		core.DownloadPaused:      {"stoppedDL"},
		core.DownloadProcessing:  {"moving"},
		core.DownloadFinished:    {"uploading", "forcedUP", "queuedUP", "stalledUP", "checkingUP", "stoppedUP"},
		core.DownloadFailed:      {"error", "missingFiles"},
		core.DownloadUnknown:     {"unknown", "pausedDL", "dancing", ""},
	}
	for want, words := range rows {
		for _, word := range words {
			s := newStandin(t, "5.3.2")
			s.torrents = []map[string]any{record(map[string]any{"state": word, "completion_on": 1798843078})}
			found, err := s.client().Jobs(t.Context())
			if err != nil || len(found.Jobs) != 1 || found.Jobs[0].State != want || found.Jobs[0].ClientState != word {
				t.Errorf("%q: %+v, %v; want %s", word, found, err, want)
				continue
			}
			if ended := !found.Jobs[0].EndedAt.IsZero(); ended != (want == core.DownloadFinished) {
				t.Errorf("%q has an end: %t", word, ended)
			}
		}
	}
}

// A paused session leaves its torrents at their word. 5.3 says it beside them, and the versions
// before do not.
func TestJobsOfAPausedSession(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		word, server string
		want         core.DownloadState
		asks         bool
	}{
		"5.3 in a pause":             {"stalledDL", `{"server_state":{"session_state":true}}`, core.DownloadPaused, true},
		"5.3 while it runs":          {"metaDL", `{"server_state":{"session_state":false}}`, core.DownloadDownloading, true},
		"5.2 does not say it":        {"stalledDL", `{"server_state":{"queueing":true}}`, core.DownloadDownloading, true},
		"something else":             {"stalledDL", `no`, core.DownloadDownloading, true},
		"a torrent that gets a byte": {"downloading", `{"server_state":{"session_state":true}}`, core.DownloadDownloading, false},
	} {
		s := newStandin(t, "5.3.2")
		s.torrents = []map[string]any{record(map[string]any{"state": test.word})}
		s.answers["sync/maindata"] = text(http.StatusOK, test.server)
		client := s.client()
		for range 2 {
			if found, err := client.Jobs(t.Context()); err != nil || len(found.Jobs) != 1 || found.Jobs[0].State != test.want || found.Jobs[0].ClientState != test.word {
				t.Errorf("%s: %+v, %v", name, found.Jobs, err)
			}
		}
		if asked := len(s.received("sync/maindata")); asked != map[bool]int{true: 1}[test.asks] {
			t.Errorf("%s: %d questions about the session in two looks", name, asked)
		}
	}
}

// DL-8: a broken record is reported with its reason, and the others are current.
func TestDL8BrokenRecords(t *testing.T) {
	t.Parallel()
	good := record(map[string]any{"hash": strings.Repeat("b", 40), "tags": string(mark("g"))})
	for name, test := range map[string]struct {
		broken map[string]any
		want   core.DownloadSkip
	}{
		"no ID":                 {record(map[string]any{"hash": ""}), core.DownloadSkipID},
		"a size that is a text": {record(map[string]any{"size": "much"}), core.DownloadSkipUnreadable},
		"a negative size":       {record(map[string]any{"amount_left": -5}), core.DownloadSkipSize},
		"somebody else's":       {record(map[string]any{"tags": "", "size": "much"}), ""},
		"the mark in its name":  {record(map[string]any{"tags": "", "name": "Film [" + string(mark("a")) + "]"}), ""},
	} {
		s := newStandin(t, "5.3.2")
		s.torrents = []map[string]any{test.broken, good}
		found, err := s.client().Jobs(t.Context())
		if err != nil || len(found.Jobs) != 1 || found.Jobs[0].Mark != mark("g") {
			t.Errorf("%s: %+v, %v", name, found, err)
		}
		want := []core.SkippedDownloadJob(nil)
		if test.want != "" {
			want = []core.SkippedDownloadJob{{Mark: mark("a"), Reason: test.want}}
		}
		if !reflect.DeepEqual(found.Skipped, want) {
			t.Errorf("%s: skipped %+v, want %+v", name, found.Skipped, want)
		}
	}
}

func TestLongLists(t *testing.T) {
	t.Parallel()
	for total, want := range map[int]int{0: 1, 450: 3, 400: 3, pageSize * maxPages: 0} {
		s := newStandin(t, "5.3.2")
		s.answers["torrents/info"] = func(w http.ResponseWriter, r *http.Request) {
			offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
			if err != nil || r.URL.Query().Get("sort") != "hash" {
				t.Errorf("query %s", r.URL.RawQuery)
			}
			page := newStandin(t, "")
			for number := offset; number < min(offset+pageSize, total); number++ {
				page.torrents = append(page.torrents, record(map[string]any{"hash": fmt.Sprintf("%040x", number)}))
			}
			page.info(request{})(w, r)
		}
		found, err := s.client().Jobs(t.Context())
		if want == 0 {
			if downloader.ReasonOf(err) != core.DownloadClientMalformed || len(found.Jobs) != 0 {
				t.Errorf("%d torrents: %d jobs, %v", total, len(found.Jobs), err)
			}
			continue
		}
		if err != nil || len(found.Jobs) != total || len(s.received("torrents/info")) != want {
			t.Errorf("%d torrents: %d jobs in %d calls, %v", total, len(found.Jobs), len(s.received("torrents/info")), err)
		}
	}
}

// The files of a torrent, for the removal that asks about them.
func TestFilesOfATorrent(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	for _, version := range []string{"5.0.0", "5.3.2"} {
		s := newStandin(t, version)
		s.torrents = []map[string]any{record()}
		s.answers["torrents/files"] = text(http.StatusOK, string(recorded(t, version+"-files.json")))
		files, err := s.client().Files(t.Context(), ref)
		want := []core.DownloadFile{{Path: "/downloads/tv/x/Show S01E01/show.mkv", Size: 50000}, {Path: "/downloads/tv/x/Show S01E01/sub/show.srt", Size: 900}}
		if err != nil || !slices.Equal(files, want) {
			t.Errorf("%s: %+v, %v", version, files, err)
		}
	}
	for name, test := range map[string]struct {
		torrent []map[string]any
		answer  string
		want    core.DownloadClientReason
	}{
		"gone":                {want: core.DownloadClientJobGone},
		"another mark":        {torrent: []map[string]any{record(map[string]any{"tags": string(mark("b"))})}, want: core.DownloadClientJobChanged},
		"a file without name": {torrent: []map[string]any{record()}, answer: `[{"name":"a","size":1},{"size":1}]`, want: core.DownloadClientMalformed},
		"no list":             {torrent: []map[string]any{record()}, answer: `null`, want: core.DownloadClientMalformed},
	} {
		s := newStandin(t, "5.3.2")
		s.torrents = test.torrent
		s.answers["torrents/files"] = text(http.StatusOK, test.answer)
		if files, err := s.client().Files(t.Context(), ref); downloader.ReasonOf(err) != test.want || files != nil {
			t.Errorf("%s: %+v, %v", name, files, err)
		}
	}
}

// Many operators give unfinished downloads a folder of their own. A finished torrent still
// has it in its answer, so only the place of its content tells where its files are.
func TestFilesOfAnUnfinishedTorrent(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ download, content, want string }{
		"unfinished":                     {"/downloads/incomplete", "/downloads/incomplete/Show S01E01", "/downloads/incomplete"},
		"finished":                       {"/downloads/incomplete", "/downloads/tv/x/Show S01E01", "/downloads/tv/x"},
		"finished, below the other one":  {"/downloads", "/downloads/tv/x/Show S01E01", "/downloads/tv/x"},
		"unfinished, and a similar name": {"/downloads/tv/x-part", "/downloads/tv/x-part/Show S01E01", "/downloads/tv/x-part"},
		"Windows":                        {`D:\part`, `D:\part\Show S01E01`, `D:\part`},
		"no such folder":                 {"", "/downloads/tv/x/Show S01E01", "/downloads/tv/x"},
	} {
		s := newStandin(t, "5.3.2")
		s.torrents = []map[string]any{record(map[string]any{"download_path": test.download, "content_path": test.content})}
		s.answers["torrents/files"] = text(http.StatusOK, `[{"name":"Show S01E01/show.mkv","size":1}]`)
		files, err := s.client().Files(t.Context(), core.DownloadJobRef{ID: hashA, Mark: mark("a")})
		if err != nil || len(files) != 1 || files[0].Path != test.want+"/Show S01E01/show.mkv" {
			t.Errorf("%s: %+v, %v", name, files, err)
		}
	}
}
