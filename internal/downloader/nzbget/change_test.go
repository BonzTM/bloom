package nzbget

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

func addition() core.DownloadAddition {
	return core.DownloadAddition{Name: "Show: S01/E01", Mark: mark("a"), Category: "bloom-tv", File: []byte("<nzb/>")}
}

func TestAddHandsOverTheFile(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	if id, err := s.client().Add(t.Context(), addition()); err != nil || id != "7" {
		t.Fatalf("%q, %v", id, err)
	}
	calls := s.received("append")
	want := fmt.Sprint([]any{"Show- S01-E01 [" + string(mark("a")) + "].nzb", base64.StdEncoding.EncodeToString([]byte("<nzb/>")), "bloom-tv", 0, false, false, "", 0, "FORCE", []any{}})
	if len(calls) != 1 || fmt.Sprint(calls[0].Params) != want {
		t.Errorf("calls %+v, want %s", calls, want)
	}
}

// NZBGet reads an escape of JSON wrongly and can lose the mark, so a name has none.
func TestANameHasNoEscapes(t *testing.T) {
	t.Parallel()
	for title, want := range map[string]string{
		"日本 😀 Ünï": "日本 😀 Ünï", "Tom & Jerry": "Tom & Jerry", `a\b "c" <d>`: "a-b 'c' -d-", "two\nlines\u2028more": "twolines more", "End.nzb": "End.nzb",
	} {
		s := newStandin(t)
		one := addition()
		one.Name = title
		if _, err := s.client().Add(t.Context(), one); err != nil {
			t.Fatal(err)
		}
		if raw := s.received("append")[0].raw; !strings.Contains(raw, `["`+want+` [`+string(mark("a"))+`].nzb",`) || strings.Contains(raw, `\`) {
			t.Errorf("%q becomes %s", title, raw)
		}
	}
}

// Only what never arrived or was refused by NZBGet itself may be sent again.
func TestAddSaysWhetherTheJobCanExist(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		method string
		answer http.HandlerFunc
		reason core.DownloadClientReason
		want   core.DownloadDelivery
		sent   int
	}{
		"the category is gone":       {"config", result(`[]`), core.DownloadClientUnknownCategory, core.DownloadNotSent, 0},
		"no answer before":           {"config", lost, core.DownloadClientUnreachable, core.DownloadNotSent, 0},
		"it refuses":                 {"append", refuses("2", "Invalid parameter (NZBContent)"), core.DownloadClientRejected, core.DownloadRefused, 1},
		"the password changed":       {"append", answer(http.StatusUnauthorized, "", "WWW-Authenticate", `Basic realm="NZBGet"`), core.DownloadClientWrongLogin, core.DownloadRefused, 1},
		"its disk is full":           {"append", result(`-1`), core.DownloadClientUnavailable, core.DownloadUncertain, 1},
		"the answer is lost":         {"append", lost, core.DownloadClientUnreachable, core.DownloadUncertain, 1},
		"a gateway has a limit":      {"append", answer(http.StatusRequestEntityTooLarge, "<html>"), core.DownloadClientMalformed, core.DownloadUncertain, 1},
		"a gateway gives up":         {"append", answer(http.StatusGatewayTimeout, ""), core.DownloadClientUnavailable, core.DownloadUncertain, 1},
		"a gateway answers for it":   {"append", answer(http.StatusOK, `{"error":"busy"}`), core.DownloadClientMalformed, core.DownloadUncertain, 1},
		"a gateway ends its session": {"append", answer(http.StatusUnauthorized, "", "WWW-Authenticate", `Basic realm="home"`), core.DownloadClientAccessDenied, core.DownloadUncertain, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStandin(t)
			s.answers[test.method] = test.answer
			id, err := s.client().Add(t.Context(), addition())
			failed, ok := errors.AsType[*core.DownloadClientError](err)
			if !ok || id != "" || failed.Reason != test.reason || failed.Delivery != test.want {
				t.Errorf("%q, %v; want %s and %s", id, err, test.reason, test.want)
			}
			if sent := len(s.received("append")); sent != test.sent {
				t.Errorf("%d additions, want %d", sent, test.sent)
			}
		})
	}
}

func TestAddRefusesWhatItCannotMark(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	for name, change := range map[string]func(*core.DownloadAddition){
		"no mark":      func(a *core.DownloadAddition) { a.Mark = "" },
		"no file":      func(a *core.DownloadAddition) { a.File = nil },
		"another mark": func(a *core.DownloadAddition) { a.Name = string(mark("b")) },
		"the password": func(a *core.DownloadAddition) { a.Name = testPassword },
	} {
		one := addition()
		change(&one)
		if _, err := s.client().Add(t.Context(), one); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(s.received("")) != 0 {
		t.Error("something was sent")
	}
}

// NZBGet deletes the whole folder of each job here that is not finished.
func TestRemoveTakesAFinishedJobOnly(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		method string
		fields map[string]any
		want   core.DownloadClientReason
	}{
		"finished":               {method: "history"},
		"hidden":                 {"history", map[string]any{"Kind": "DUP", "Status": "SUCCESS/HIDDEN", "DeleteStatus": "", "NZBName": "", "Name": "x " + string(mark("a"))}, ""},
		"it downloads":           {"listgroups", map[string]any{"Status": "DOWNLOADING"}, core.DownloadClientCannotKeepFiles},
		"it unpacks":             {"listgroups", map[string]any{"Status": "UNPACKING"}, core.DownloadClientCannotKeepFiles},
		"the repair failed":      {"history", map[string]any{"Status": "FAILURE/PAR", "ParStatus": "FAILURE"}, core.DownloadClientCannotKeepFiles},
		"it needs a password":    {"history", map[string]any{"Status": "WARNING/PASSWORD", "UnpackStatus": "PASSWORD"}, core.DownloadClientCannotKeepFiles},
		"failed, marked as good": {"history", map[string]any{"Status": "SUCCESS/GOOD", "UnpackStatus": "FAILURE"}, core.DownloadClientCannotKeepFiles},
		"no repair, marked good": {"history", map[string]any{"Status": "SUCCESS/GOOD", "ParStatus": "FAILURE"}, core.DownloadClientCannotKeepFiles},
		"deleted, marked good":   {"history", map[string]any{"Status": "SUCCESS/MARK", "DeleteStatus": "HEALTH"}, core.DownloadClientCannotKeepFiles},
		"another mark":           {"history", map[string]any{"NZBName": "x " + string(mark("b"))}, core.DownloadClientJobChanged},
		"renamed":                {"history", map[string]any{"NZBName": "x"}, core.DownloadClientJobChanged},
		"another number":         {"history", map[string]any{"NZBID": 70}, core.DownloadClientJobGone},
	} {
		s := newStandin(t)
		s.answers[test.method] = result(record(t, test.fields))
		checkChange(t, name, s, s.client().Remove(t.Context(), core.DownloadJobRef{ID: "7", Mark: mark("a")}), test.want, "HistoryFinalDelete")
	}
}

// DL-12: what Bloom offers is what the client can do without a file going.
func TestPlanRemoval(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		method string
		fields map[string]any
		way    core.DownloadRemovalWay
		no     core.DownloadRemovalRefusal
		err    core.DownloadClientReason
	}{
		"finished":               {method: "history", way: core.DownloadRemovalKeepsFiles},
		"it downloads":           {method: "listgroups", fields: map[string]any{"Status": "DOWNLOADING"}, way: core.DownloadRemovalPauses},
		"it waits":               {method: "listgroups", fields: map[string]any{"Status": "QUEUED"}, way: core.DownloadRemovalPauses},
		"it is paused":           {method: "listgroups", fields: map[string]any{"Status": "PAUSED"}, way: core.DownloadRemovalPauses},
		"it unpacks":             {method: "listgroups", fields: map[string]any{"Status": "UNPACKING"}, no: core.DownloadRemovalBusy},
		"a word of tomorrow":     {method: "listgroups", fields: map[string]any{"Status": "DANCING"}, no: core.DownloadRemovalBusy},
		"the repair failed":      {method: "history", fields: map[string]any{"Status": "FAILURE/PAR", "ParStatus": "FAILURE"}, no: core.DownloadRemovalDeletesFolder},
		"it needs a password":    {method: "history", fields: map[string]any{"Status": "WARNING/PASSWORD", "UnpackStatus": "PASSWORD"}, no: core.DownloadRemovalDeletesFolder},
		"failed, marked as good": {method: "history", fields: map[string]any{"Status": "SUCCESS/GOOD", "UnpackStatus": "FAILURE"}, no: core.DownloadRemovalDeletesFolder},
		"another mark":           {method: "history", fields: map[string]any{"NZBName": "x " + string(mark("b"))}, err: core.DownloadClientJobChanged},
		"another number":         {method: "history", fields: map[string]any{"NZBID": 70}, err: core.DownloadClientJobGone},
	} {
		s := newStandin(t)
		s.answers[test.method] = result(record(t, test.fields))
		plan, err := s.client().PlanRemoval(t.Context(), core.DownloadJobRef{ID: "7", Mark: mark("a")})
		if downloader.ReasonOf(err) != test.err || plan.Way != test.way || plan.Refusal != test.no {
			t.Errorf("%s: %+v, %v", name, plan, err)
		}
		if test.err == "" && plan.Folder == "" {
			t.Errorf("%s: it names no folder", name)
		}
		if changes := s.received("editqueue"); len(changes) != 0 {
			t.Errorf("%s: a question changed something: %v", name, changes)
		}
	}
}

// 21.1 forgets a pause when the first part of the job comes after it, and goes on.
func TestPauseStopsAnUnfinishedJob(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		place  string
		states []string // one for each look, and the last one stays
		pauses int
		want   core.DownloadClientReason
	}{
		"it waits":             {"listgroups", []string{"QUEUED", "PAUSED"}, 1, ""},
		"its last parts come":  {"listgroups", []string{"DOWNLOADING", "DOWNLOADING", "PAUSED"}, 2, ""},
		"it is paused already": {"listgroups", []string{"PAUSED"}, 0, ""},
		"it unpacks":           {"listgroups", []string{"UNPACKING"}, 0, core.DownloadClientRejected},
		"it is complete now":   {"listgroups", []string{"DOWNLOADING", "PP_QUEUED"}, 1, core.DownloadClientRejected},
		"it never stops":       {"listgroups", []string{"DOWNLOADING"}, pauseLooks, core.DownloadClientTimeout},
		"it failed":            {"history", []string{"FAILURE/PAR"}, 0, core.DownloadClientJobChanged},
	} {
		s := newStandin(t)
		looks := 0
		s.answers[test.place] = func(w http.ResponseWriter, r *http.Request) {
			state := test.states[min(looks, len(test.states)-1)]
			looks++
			result(record(t, map[string]any{"Status": state}))(w, r)
		}
		client := s.client()
		client.pauseWait = time.Millisecond
		err := client.Pause(t.Context(), core.DownloadJobRef{ID: "7", Mark: mark("a")})
		if downloader.ReasonOf(err) != test.want || (err != nil) != (test.want != "") {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
		calls := s.received("editqueue")
		if len(calls) != test.pauses || len(calls) > 0 && fmt.Sprint(calls[0].Params) != "[GroupPause 0  [7]]" {
			t.Errorf("%s: calls %+v, want %d", name, calls, test.pauses)
		}
	}
	// The last part comes with the pause, and the job ends. Nobody may read that it is paused.
	for _, end := range []string{"SUCCESS/UNPACK", "FAILURE/PAR"} {
		s := newStandin(t)
		var asked atomic.Bool
		s.answers["editqueue"] = func(w http.ResponseWriter, r *http.Request) {
			asked.Store(true)
			result(`true`)(w, r)
		}
		s.answers["listgroups"] = func(w http.ResponseWriter, r *http.Request) {
			if asked.Load() {
				result(`[]`)(w, r)
				return
			}
			result(record(t, map[string]any{"Status": "DOWNLOADING"}))(w, r)
		}
		s.answers["history"] = func(w http.ResponseWriter, r *http.Request) { result(record(t, map[string]any{"Status": end}))(w, r) }
		client := s.client()
		client.pauseWait = time.Millisecond
		err := client.Pause(t.Context(), core.DownloadJobRef{ID: "7", Mark: mark("a")})
		if downloader.ReasonOf(err) != core.DownloadClientJobChanged {
			t.Errorf("it ends as %s during the pause: %v", end, err)
		}
	}
	s := newStandin(t)
	s.answers["listgroups"] = result(record(t, map[string]any{"Status": "QUEUED", "NZBName": "x " + string(mark("b"))}))
	checkChange(t, "another mark", s, s.client().Pause(t.Context(), core.DownloadJobRef{ID: "7", Mark: mark("a")}), core.DownloadClientJobChanged, "")
}

// checkChange wants one call for this job alone, or none after a refusal.
func checkChange(t *testing.T, name string, s *standin, err error, want core.DownloadClientReason, command string) {
	t.Helper()
	if downloader.ReasonOf(err) != want || (err != nil) != (want != "") {
		t.Errorf("%s: %v, want %q", name, err, want)
	}
	received := s.received("editqueue")
	calls := make([]string, 0, len(received))
	for _, call := range received {
		calls = append(calls, fmt.Sprint(call.Params))
	}
	var expected []string
	if want == "" && command != "" {
		expected = []string{"[" + command + " 0  [7]]"}
	}
	if !slices.Equal(calls, expected) {
		t.Errorf("%s: calls %q, want %q", name, calls, expected)
	}
}

func TestAChangeCanFail(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		answer http.HandlerFunc
		want   core.DownloadClientReason
	}{
		"it moved a moment ago": {result(`false`), core.DownloadClientJobChanged},
		"the answer is lost":    {lost, core.DownloadClientUnreachable},
	} {
		s := newStandin(t)
		s.answers["history"] = result(record(t, nil))
		s.answers["editqueue"] = test.answer
		err := s.client().Remove(t.Context(), core.DownloadJobRef{ID: "7", Mark: mark("a")})
		if failed, ok := errors.AsType[*core.DownloadClientError](err); !ok || failed.Reason != test.want || failed.Delivery != "" {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := newStandin(t)
	for _, ref := range []core.DownloadJobRef{{Mark: mark("a")}, {ID: "7"}, {ID: "all", Mark: mark("a")}} {
		if err := s.client().Remove(t.Context(), ref); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%+v: %v", ref, err)
		}
	}
	if len(s.received("")) != 0 {
		t.Error("something was sent")
	}
}
