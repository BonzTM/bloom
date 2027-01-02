package sabnzbd

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

func addition() core.DownloadAddition {
	return core.DownloadAddition{Name: "Film 2026", Mark: mark("a"), Category: "Bloom-TV", File: []byte("<nzb/>")}
}

func TestAddSendsOneFile(t *testing.T) {
	t.Parallel()
	for _, recordedVersion := range []string{"4.2.0", "5.2.1"} {
		s := newStandin(t)
		s.answers["addfile"] = recorded(t, recordedVersion, "add")
		id, err := s.client(testKey).Add(t.Context(), addition())
		if err != nil || len(id) < 20 {
			t.Fatalf("%s: ID %q, %v", recordedVersion, id, err)
		}
		calls := s.received("addfile")
		if len(calls) != 1 || calls[0].file != string(mark("a"))+".nzb:<nzb/>" || calls[0].values["cat"] != "bloom-tv" || calls[0].values["nzbname"] != named("Film 2026", "a") {
			t.Errorf("calls %v", calls)
		}
	}
}

// Only an addition that the client never got, or clearly refused, may be sent again.
func TestAddSaysWhetherTheJobCanExist(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		setup    func(*standin)
		category string
		reason   core.DownloadClientReason
		want     core.DownloadDelivery
		uploads  int
	}{
		"an unknown category":           {category: "films", reason: core.DownloadClientUnknownCategory, want: core.DownloadNotSent},
		"no answer before":              {setup: func(s *standin) { s.answers["get_cats"] = lost }, reason: core.DownloadClientUnreachable, want: core.DownloadNotSent},
		"a failure before":              {setup: func(s *standin) { s.answers["get_cats"] = answers(http.StatusBadGateway, "") }, reason: core.DownloadClientUnavailable, want: core.DownloadNotSent},
		"it refuses the file":           {setup: func(s *standin) { s.answers["addfile"] = recorded(t, "5.2.1", "add-refused") }, reason: core.DownloadClientRejected, want: core.DownloadRefused, uploads: 1},
		"it refuses the file, 4.2":      {setup: func(s *standin) { s.answers["addfile"] = recorded(t, "4.2.0", "add-refused") }, reason: core.DownloadClientRejected, want: core.DownloadRefused, uploads: 1},
		"the key ends meanwhile":        {setup: func(s *standin) { s.answers["addfile"] = answers(http.StatusForbidden, "API Key Incorrect") }, reason: core.DownloadClientWrongKey, want: core.DownloadRefused, uploads: 1},
		"a gateway stops the upload":    {setup: func(s *standin) { s.answers["addfile"] = answers(http.StatusRequestEntityTooLarge, "") }, reason: core.DownloadClientMalformed, want: core.DownloadUncertain, uploads: 1},
		"a gateway answers for itself":  {setup: func(s *standin) { s.answers["addfile"] = says(`{"error":"upstream timed out"}`) }, reason: core.DownloadClientMalformed, want: core.DownloadUncertain, uploads: 1},
		"a gateway reports no success":  {setup: func(s *standin) { s.answers["addfile"] = says(`{"status":false,"error":"upstream timed out"}`) }, reason: core.DownloadClientRejected, want: core.DownloadUncertain, uploads: 1},
		"a gateway refuses the sign-in": {setup: func(s *standin) { s.answers["addfile"] = answers(http.StatusForbidden, "<html>sign in") }, reason: core.DownloadClientAccessDenied, want: core.DownloadUncertain, uploads: 1},
		"the answer is lost":            {setup: func(s *standin) { s.answers["addfile"] = lost }, reason: core.DownloadClientUnreachable, want: core.DownloadUncertain, uploads: 1},
		"a failure inside":              {setup: func(s *standin) { s.answers["addfile"] = answers(http.StatusInternalServerError, "") }, reason: core.DownloadClientUnavailable, want: core.DownloadUncertain, uploads: 1},
		"a web page":                    {setup: func(s *standin) { s.answers["addfile"] = says("<html>") }, reason: core.DownloadClientMalformed, want: core.DownloadUncertain, uploads: 1},
		"no ID":                         {setup: func(s *standin) { s.answers["addfile"] = says(`{"status":true,"nzo_ids":[]}`) }, reason: core.DownloadClientMalformed, want: core.DownloadUncertain, uploads: 1},
		"two IDs":                       {setup: func(s *standin) { s.answers["addfile"] = says(`{"status":true,"nzo_ids":["a","b"]}`) }, reason: core.DownloadClientMalformed, want: core.DownloadUncertain, uploads: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStandin(t)
			if test.setup != nil {
				test.setup(s)
			}
			one := addition()
			if test.category != "" {
				one.Category = test.category
			}
			id, err := s.client(testKey).Add(t.Context(), one)
			failed, ok := errors.AsType[*core.DownloadClientError](err)
			if !ok || id != "" || failed.Reason != test.reason || failed.Delivery != test.want {
				t.Errorf("ID %q, %v; want %s and %s", id, err, test.reason, test.want)
			}
			if uploads := len(s.received("addfile")); uploads != test.uploads {
				t.Errorf("%d uploads, want %d", uploads, test.uploads)
			}
		})
	}
	s := newStandin(t)
	s.server.Close()
	_, err := s.client(testKey).Add(t.Context(), addition())
	if failed, ok := errors.AsType[*core.DownloadClientError](err); !ok || failed.Delivery != core.DownloadNotSent {
		t.Errorf("nothing listens: %v", err)
	}
}

func lost(http.ResponseWriter, request) { panic(http.ErrAbortHandler) }

// The mark survives each title. The real program cuts a name at a password and at its
// length, so neither may come before the mark.
func TestJobNameKeepsTheMark(t *testing.T) {
	t.Parallel()
	for title, want := range map[string]string{
		"Film 2026": "Film 2026", `A: "B" <C>?*|`: "A- 'B' -C----", "A / B": "A - B", `A\B`: "A-B", "A {{pw}}": "A (pw)", "A password=x": "A password x",
		"http://x/ {{y}}": "http---x- (y)", "tab\tand\nline": "tabandline", "Film {\n{pw}}": "Film (pw)", "Film pass\tword=x": "Film password x", "": "", "Ünï 日本": "Ünï 日本", " Film ": "Film",
		strings.Repeat("L", 300): strings.Repeat("L", 150), strings.Repeat("日", 100): strings.Repeat("日", 50),
		"Film " + string(mark("b")): "Film " + string(mark("b")),
	} {
		if got := downloader.JobName(core.DownloadClientSABnzbd, title, mark("a")); got != strings.TrimSpace(want+" ["+string(mark("a"))+"]") {
			t.Errorf("%q becomes %q", title, got)
		}
	}
}

func TestAddRefusesWhatSABnzbdCannotTake(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	for name, change := range map[string]func(*core.DownloadAddition){
		"no mark":       func(a *core.DownloadAddition) { a.Mark = "" },
		"no file":       func(a *core.DownloadAddition) { a.File = nil },
		"a magnet link": func(a *core.DownloadAddition) { a.Magnet = core.NewSecretText("magnet:?xt=urn:btih:1") },
		"a second mark": func(a *core.DownloadAddition) { a.Name = "Film " + string(mark("b")) },
	} {
		one := addition()
		change(&one)
		if _, err := s.client(testKey).Add(t.Context(), one); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if calls := s.received(""); len(calls) != 0 {
		t.Errorf("calls %v", calls)
	}
}

// A job goes only when its ID and its mark match, and its files always stay.
func TestRemoveKeepsTheFiles(t *testing.T) {
	t.Parallel()
	ours := slot(map[string]any{"nzo_id": "id-1", "status": "Paused"})
	renamed := slot(map[string]any{"nzo_id": "id-1", "filename": "Somebody renamed it", "name": "Somebody renamed it"})
	another := slot(map[string]any{"nzo_id": "id-1", "filename": named("Film", "b"), "name": named("Film", "b")})
	for name, test := range map[string]struct {
		place   string
		archive string
		record  map[string]any
		answer  string
		want    core.DownloadClientReason
		changes int
	}{
		"in the queue":             {place: "queue", record: ours, answer: `{"status":true,"nzo_ids":["id-1"]}`, changes: 1},
		"in the history":           {place: "history", archive: "0", record: ours, answer: `{"status":true}`, changes: 1},
		"in the archive":           {place: "history", archive: "1", record: ours, answer: `{"status":true}`, changes: 1},
		"it ended a moment ago":    {place: "queue", record: ours, answer: `{"status":false,"nzo_ids":[]}`, want: core.DownloadClientJobChanged, changes: 1},
		"without its mark":         {place: "queue", record: renamed, want: core.DownloadClientJobChanged},
		"another mark":             {place: "history", archive: "0", record: another, want: core.DownloadClientJobChanged},
		"another ID in the answer": {place: "queue", record: slot(map[string]any{"nzo_id": "id-2"}), want: core.DownloadClientJobGone},
		"nowhere":                  {place: "queue", want: core.DownloadClientJobGone},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStandin(t)
			if test.record != nil {
				found, empty := says(list(t, test.place, nil, test.record)), s.answers[test.place]
				s.answers[test.place] = func(w http.ResponseWriter, one request) {
					if one.values["nzo_ids"] != "id-1" {
						t.Errorf("asked for %q", one.values["nzo_ids"])
					}
					if one.values["archive"] != test.archive {
						empty(w, one)
						return
					}
					found(w, one)
				}
			}
			s.answers[test.place+"/delete"] = says(test.answer)
			err := s.client(testKey).Remove(t.Context(), core.DownloadJobRef{ID: "id-1", Mark: mark("a")})
			if got := reasonOf(t, err); got != test.want {
				t.Errorf("reason %q, want %q", got, test.want)
			}
			changes := slices.DeleteFunc(s.received(""), func(one request) bool { return one.values["name"] != "delete" })
			if len(changes) != test.changes {
				t.Fatalf("changes %v, want %d", changes, test.changes)
			}
			for _, one := range changes {
				if one.values["mode"] != test.place || one.values["value"] != "id-1" || one.values["del_files"] != "0" || one.values["archive"] != "0" {
					t.Errorf("change %v", one.values)
				}
			}
		})
	}
}

// DL-12: the files always stay, and the person reads where.
func TestPlanRemoval(t *testing.T) {
	t.Parallel()
	ours := func(change map[string]any) map[string]any {
		fields := map[string]any{"nzo_id": "id-1"}
		maps.Copy(fields, change)
		return slot(fields)
	}
	for name, test := range map[string]struct {
		place  string
		record map[string]any
		status string
		want   core.DownloadRemovalPlan
		err    core.DownloadClientReason
	}{
		"in the queue": {
			"queue", ours(map[string]any{"status": "Paused", "mb": "2.00"}), `{"status":{"downloaddir":"/config/incomplete"}}`,
			core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles, Size: 2 << 20, Folder: "/config/incomplete", Inside: true},
			"",
		},
		"it does not say where": {
			"queue", ours(map[string]any{"status": "Paused", "mb": "2.00"}), `no`, core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles, Size: 2 << 20, Inside: true}, "",
		},
		"finished": {
			"history", ours(map[string]any{"status": "Completed", "bytes": 5, "storage": "/data/one"}), "", core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles, Size: 5, Folder: "/data/one"}, "",
		},
		"failed": {
			"history", ours(map[string]any{"status": "Failed", "bytes": 5, "storage": "", "path": "/incomplete/one"}), "", core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles, Size: 5, Folder: "/incomplete/one"}, "",
		},
		"failed at 4.2.0, which also made an empty folder": {
			"history", ours(map[string]any{"status": "Failed", "bytes": 5, "storage": "/complete/_FAILED_one", "path": "/incomplete/one"}), "", core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles, Size: 5, Folder: "/incomplete/one"}, "",
		},
		"it unpacks": {
			"history", ours(map[string]any{"status": "Extracting", "bytes": 5, "storage": "", "path": "/incomplete/one"}), "", core.DownloadRemovalPlan{Refusal: core.DownloadRemovalBusy, Size: 5, Folder: "/incomplete/one"}, "",
		},
		"another mark": {"queue", ours(map[string]any{"filename": named("Film", "b")}), "", core.DownloadRemovalPlan{}, core.DownloadClientJobChanged},
		"nowhere":      {"queue", slot(map[string]any{"nzo_id": "id-2"}), "", core.DownloadRemovalPlan{}, core.DownloadClientJobGone},
	} {
		s := newStandin(t)
		s.answers[test.place], s.answers["fullstatus"] = says(list(t, test.place, nil, test.record)), says(test.status)
		plan, err := s.client(testKey).PlanRemoval(t.Context(), core.DownloadJobRef{ID: "id-1", Mark: mark("a")})
		if downloader.ReasonOf(err) != test.err || plan != test.want {
			t.Errorf("%s: %+v, %v", name, plan, err)
		}
		if slices.ContainsFunc(s.received(""), func(one request) bool { return one.values["name"] == "delete" }) {
			t.Errorf("%s: a question deleted something", name)
		}
	}
}

// Somebody goes back to an image of an older SABnzbd. It would delete the folder.
func TestRemoveAsksForTheVersion(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	s.answers["queue"] = says(list(t, "queue", nil, slot(map[string]any{"nzo_id": "id-1", "status": "Paused"})))
	s.answers["version"] = says(`{"version":"4.1.0"}`)
	client, ref := s.client(testKey), core.DownloadJobRef{ID: "id-1", Mark: mark("a")}
	_, planErr := client.PlanRemoval(t.Context(), ref)
	for name, err := range map[string]error{"the question": planErr, "the removal": client.Remove(t.Context(), ref)} {
		if reasonOf(t, err) != core.DownloadClientOldVersion || !strings.Contains(err.Error(), "deletes the whole folder") {
			t.Errorf("%s: error %v", name, err)
		}
	}
	for _, one := range s.received("") {
		if one.values["name"] == "delete" {
			t.Errorf("change %v", one.values)
		}
	}
}

// SABnzbd takes a list of IDs, and words for many jobs, in the same place as one ID.
func TestRemoveTakesOneJob(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	for _, ref := range []core.DownloadJobRef{
		{ID: "", Mark: mark("a")},
		{ID: "all", Mark: mark("a")},
		{ID: "Failed", Mark: mark("a")},
		{ID: "completed", Mark: mark("a")},
		{ID: "id-1,id-2", Mark: mark("a")},
		{ID: "id-1 ", Mark: mark("a")},
		{ID: "id-1"},
	} {
		if err := s.client(testKey).Remove(t.Context(), ref); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%+v: %v", ref, err)
		}
	}
	if calls := s.received(""); len(calls) != 0 {
		t.Errorf("calls %v", calls)
	}
}
