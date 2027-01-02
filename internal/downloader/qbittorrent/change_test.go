package qbittorrent

import (
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

func addition(t *testing.T, file string) core.DownloadAddition {
	t.Helper()
	return core.DownloadAddition{Name: "Show: S01/E01", Mark: mark("a"), Category: "bloom-tv", File: recorded(t, file)}
}

// accepts adds a torrent as this version does, with the tags of the call.
func (s *standin) accepts(id, answer string) {
	s.answers["torrents/add"] = func(w http.ResponseWriter, r *http.Request) {
		s.torrents = append(s.torrents, record(map[string]any{"hash": id, "tags": r.FormValue("tags")}))
		text(http.StatusOK, answer)(w, r)
	}
}

// A hybrid torrent has two hashes, and each build here took another one as the ID.
func TestAddReturnsTheIDOfThisVersion(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ version, file, id string }{
		{"5.0.0", "multi1.torrent", hashA},
		{"5.3.2", "multi1.torrent", hashA},
		{"5.0.0", "hybrid.torrent", "4767f0c2d957faf5552251115d44eb6bb75bf69b"},
		{"5.3.2", "hybrid.torrent", "89a3510a20cc502d8f00698b7b6d1c12def0a67a"},
		{"5.3.2", "v2.torrent", "66477c84c355d7e94e8aaeafe3b6871eda7441d9"},
	} {
		s := newStandin(t, test.version)
		s.accepts(test.id, string(recorded(t, test.version+"-add.json")))
		id, err := s.client().Add(t.Context(), addition(t, test.file))
		if err != nil || id != test.id {
			t.Errorf("%s %s: %q, %v; want %s", test.version, test.file, id, err, test.id)
		}
		calls := s.received("torrents/add")
		if len(calls) != 1 || calls[0].file != string(recorded(t, test.file)) {
			t.Fatalf("%d calls", len(calls))
		}
		for name, want := range map[string]string{
			"savepath": "/downloads/tv/Show- S01-E01 [" + string(mark("a")) + "]", "autoTMM": "false", "contentLayout": "Original",
			"tags": string(mark("a")), "category": "bloom-tv", "rename": "Show: S01/E01", "urls": "",
		} {
			if got := calls[0].values.Get(name); got != want {
				t.Errorf("%s is %q, want %q", name, got, want)
			}
		}
	}
}

func TestAddTakesAMagnetLink(t *testing.T) {
	t.Parallel()
	raw, err := hex.DecodeString(hashA)
	if err != nil {
		t.Fatal(err)
	}
	for _, topic := range []string{"urn:btih:" + hashA, "urn:btih:" + strings.ToUpper(hashA), "urn:btih:" + base32.StdEncoding.EncodeToString(raw), "urn:btmh:1220" + hashA + strings.Repeat("0", 24)} {
		s := newStandin(t, "5.0.0")
		s.accepts(hashA, "Ok.")
		link := "magnet:?xt=" + topic + "&tr=http://one.invalid/key"
		id, err := s.client().Add(t.Context(), core.DownloadAddition{Name: "Film", Mark: mark("a"), Magnet: core.NewSecretText(link)})
		if err != nil || id != hashA {
			t.Errorf("%s: %q, %v", topic, id, err)
		}
		if calls := s.received("torrents/add"); len(calls) != 1 || calls[0].values.Get("urls") != link || calls[0].values.Get("savepath") != "/downloads/Film ["+string(mark("a"))+"]" {
			t.Errorf("calls %+v", calls)
		}
	}
}

// DL-7, and the rule that only what never arrived or was refused may be sent again.
func TestAddSaysWhetherTheJobCanExist(t *testing.T) {
	t.Parallel()
	others := map[string]any{"tags": "somebody else's"}
	answers := func(path string, answer http.HandlerFunc) func(*standin) {
		return func(s *standin) { s.answers[path] = answer }
	}
	lost := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	for name, test := range map[string]struct {
		setup  func(*standin)
		reason core.DownloadClientReason
		want   core.DownloadDelivery
		sent   int
	}{
		"DL-7: merging is on": {answers("app/preferences", text(http.StatusOK, `{"merge_trackers":true,"save_path":"/d"}`)), core.DownloadClientMergesTrackers, core.DownloadNotSent, 0},
		"DL-7: it is there":   {func(s *standin) { s.torrents = []map[string]any{record(others)} }, core.DownloadClientAlreadyThere, core.DownloadNotSent, 0},
		"DL-7: somebody adds it at the same moment": {func(s *standin) {
			s.answers["torrents/add"] = func(w http.ResponseWriter, r *http.Request) {
				s.torrents = []map[string]any{record(others)}
				text(http.StatusConflict, "Conflict")(w, r)
			}
		}, core.DownloadClientAlreadyThere, core.DownloadRefused, 1},
		"the category is gone": {answers("torrents/categories", text(http.StatusOK, `{}`)), core.DownloadClientUnknownCategory, core.DownloadNotSent, 0},
		"no answer before":     {answers("torrents/categories", lost), core.DownloadClientUnreachable, core.DownloadNotSent, 0},
		"no torrent, 5.0":      {answers("torrents/add", text(http.StatusOK, "Fails.")), core.DownloadClientRejected, core.DownloadRefused, 1},
		"no torrent":           {answers("torrents/add", text(http.StatusUnsupportedMediaType, "Error: 'release.torrent' is not a valid torrent file.")), core.DownloadClientRejected, core.DownloadRefused, 1},
		"the answer is lost":   {answers("torrents/add", lost), core.DownloadClientUnreachable, core.DownloadUncertain, 1},
		"a failure inside":     {answers("torrents/add", text(http.StatusInternalServerError, "")), core.DownloadClientUnavailable, core.DownloadUncertain, 1},
		// A gateway before qBittorrent can give up on an addition that qBittorrent has.
		"a gateway has a limit":      {answers("torrents/add", text(http.StatusRequestEntityTooLarge, "<html>")), core.DownloadClientMalformed, core.DownloadUncertain, 1},
		"a gateway answers 409":      {answers("torrents/add", text(http.StatusConflict, `{"error":"busy"}`)), core.DownloadClientMalformed, core.DownloadUncertain, 1},
		"a gateway wants a sign-in":  {answers("torrents/add", text(http.StatusForbidden, "<html>Sign in")), core.DownloadClientAccessDenied, core.DownloadUncertain, 1},
		"a gateway ends its session": {answers("torrents/add", text(http.StatusUnauthorized, `{"error":"session"}`)), core.DownloadClientAccessDenied, core.DownloadUncertain, 1},
		"it never shows":             {answers("torrents/add", text(http.StatusOK, "Ok.")), core.DownloadClientMalformed, core.DownloadUncertain, 1},
		"the look after it is lost": {func(s *standin) {
			s.answers["torrents/add"] = func(w http.ResponseWriter, r *http.Request) {
				s.answers["torrents/info"] = lost
				text(http.StatusOK, "Ok.")(w, r)
			}
		}, core.DownloadClientUnreachable, core.DownloadUncertain, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStandin(t, "5.3.2")
			test.setup(s)
			id, err := s.client().Add(t.Context(), addition(t, "multi1.torrent"))
			failed, ok := errors.AsType[*core.DownloadClientError](err)
			if !ok || id != "" || failed.Reason != test.reason || failed.Delivery != test.want {
				t.Errorf("%q, %v; want %s and %s", id, err, test.reason, test.want)
			}
			if sent := len(s.received("torrents/add")); sent != test.sent {
				t.Errorf("%d additions, want %d", sent, test.sent)
			}
		})
	}
}

// A torrent with this mark is the one of this download, so nothing is sent twice.
func TestAddFindsItsOwnTorrent(t *testing.T) {
	t.Parallel()
	s := newStandin(t, "5.3.2")
	s.torrents = []map[string]any{record()}
	id, err := s.client().Add(t.Context(), addition(t, "multi1.torrent"))
	if err != nil || id != hashA || len(s.received("torrents/add")) != 0 {
		t.Errorf("%q, %v, %d additions", id, err, len(s.received("torrents/add")))
	}
}

// With a folder for unfinished downloads, the torrent gets a marked one there too. Two
// releases with the same file names would share their files otherwise.
func TestAddMarksTheFolderForUnfinishedDownloads(t *testing.T) {
	t.Parallel()
	for enabled, want := range map[string][]string{"true": {"/part/Show- S01-E01 [" + string(mark("a")) + "]"}, "false": nil} {
		s := newStandin(t, "5.3.2")
		s.accepts(hashA, string(recorded(t, "5.3.2-add.json")))
		s.answers["app/preferences"] = text(http.StatusOK, `{"save_path":"/downloads","temp_path":"/part","temp_path_enabled":`+enabled+`}`)
		if _, err := s.client().Add(t.Context(), addition(t, "multi1.torrent")); err != nil {
			t.Fatal(err)
		}
		if got := s.received("torrents/add")[0].values["downloadPath"]; !slices.Equal(got, want) {
			t.Errorf("enabled %s: %q, want %q", enabled, got, want)
		}
	}
}

// One site has a magnet link with the version 1 hash, and the hybrid torrent is there
// already from another one. qBittorrent lists it under its version 2 hash only.
func TestAMagnetLinkFindsTheHybridTorrent(t *testing.T) {
	t.Parallel()
	const one, two = "4767f0c2d957faf5552251115d44eb6bb75bf69b", "89a3510a20cc502d8f00698b7b6d1c12def0a67a"
	link := core.DownloadAddition{Name: "Film", Mark: mark("a"), Magnet: core.NewSecretText("magnet:?xt=urn:btih:" + one)}
	hybrid := func(letter string) map[string]any {
		return record(map[string]any{"hash": two, "infohash_v1": one, "infohash_v2": two + strings.Repeat("0", 24), "tags": string(mark(letter))})
	}
	s := newStandin(t, "5.3.2")
	s.torrents = []map[string]any{record(), hybrid("a")}
	if id, err := s.client().Add(t.Context(), link); err != nil || id != two {
		t.Errorf("ours: %q, %v", id, err)
	}
	twice := link // Some sites write the hash in both of its forms.
	twice.Magnet = core.NewSecretText(link.Magnet.Reveal() + "&xt=urn:btih:" + strings.ToUpper(one))
	if id, err := s.client().Add(t.Context(), twice); err != nil || id != two {
		t.Errorf("the same hash twice: %q, %v", id, err)
	}
	s.torrents = []map[string]any{record(), hybrid("b")}
	if id, err := s.client().Add(t.Context(), link); downloader.ReasonOf(err) != core.DownloadClientAlreadyThere {
		t.Errorf("somebody else's: %q, %v", id, err)
	}
	if sent := len(s.received("torrents/add")); sent != 0 {
		t.Errorf("%d additions", sent)
	}
	s.torrents = nil
	s.answers["torrents/add"] = func(w http.ResponseWriter, r *http.Request) {
		s.torrents = []map[string]any{hybrid("b")}
		text(http.StatusConflict, "Conflict")(w, r)
	}
	if id, err := s.client().Add(t.Context(), link); downloader.ReasonOf(err) != core.DownloadClientAlreadyThere {
		t.Errorf("at the same moment: %q, %v", id, err)
	}
}

// As the real program does it in its automatic mode.
func TestFolderOfACategory(t *testing.T) {
	t.Parallel()
	for _, test := range [][4]string{
		{"/downloads", "", "", "/downloads"},
		{"/downloads/", "plain", "", "/downloads/plain"},
		{"/downloads", "a/b", "", "/downloads/a/b"},
		{"/downloads", "relative", "rel", "/downloads/rel"},
		{"/downloads", "tv", "/other/tv", "/other/tv"},
		{`C:\Downloads`, "tv", `D:\TV`, `D:\TV`},
		{`C:\Downloads\`, "tv", "", `C:\Downloads/tv`},
		{"/downloads", "tv", `\\nas\tv`, `\\nas\tv`},
	} {
		if got := folderOf(test[0], test[1], test[2]); got != test[3] {
			t.Errorf("%v: %q", test[:3], got)
		}
	}
}

func TestAddRefusesWhatIsNoTorrent(t *testing.T) {
	t.Parallel()
	s := newStandin(t, "5.3.2")
	for name, change := range map[string]func(*core.DownloadAddition){
		"no mark":           func(a *core.DownloadAddition) { a.Mark = "" },
		"nothing":           func(a *core.DownloadAddition) { a.File = nil },
		"a file and a link": func(a *core.DownloadAddition) { a.Magnet = core.NewSecretText("magnet:?xt=urn:btih:" + hashA) },
		"an NZB":            func(a *core.DownloadAddition) { a.File = []byte("<nzb/>") },
		"a cut torrent":     func(a *core.DownloadAddition) { a.File = a.File[:len(a.File)-30] },
		"another mark":      func(a *core.DownloadAddition) { a.Name = string(mark("b")) },
		"the password":      func(a *core.DownloadAddition) { a.Name = testPassword },
		"a web address": func(a *core.DownloadAddition) {
			a.File, a.Magnet = nil, core.NewSecretText("http://site.test/?xt=urn:btih:"+hashA)
		},
	} {
		one := addition(t, "multi1.torrent")
		change(&one)
		if _, err := s.client().Add(t.Context(), one); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(s.received("")) != 0 {
		t.Error("something was sent")
	}
}

// A magnet link has the version 1 hash as its ID. When its data comes and it is a hybrid
// torrent, 5.3.2 gives it another ID.
func TestATorrentIsFoundAfterItsIDChanged(t *testing.T) {
	t.Parallel()
	const now = "89a3510a20cc502d8f00698b7b6d1c12def0a67a"
	s := newStandin(t, "5.3.2")
	s.torrents = []map[string]any{record(map[string]any{"hash": now, "infohash_v1": hashA})}
	s.answers["torrents/files"] = text(http.StatusOK, `[]`)
	client, ref := s.client(), core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	if _, err := client.Files(t.Context(), ref); err != nil || s.received("torrents/files")[0].values.Get("hash") != now {
		t.Errorf("files: %v, %v", err, s.received("torrents/files"))
	}
	if err := client.Remove(t.Context(), core.DownloadJobRef{ID: hashA, Mark: mark("b")}); downloader.ReasonOf(err) != core.DownloadClientJobChanged {
		t.Errorf("another mark: %v", err)
	}
	if err := client.Remove(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if calls := s.received("torrents/delete"); len(calls) != 1 || calls[0].values.Get("hashes") != now {
		t.Errorf("calls %+v", calls)
	}
}

// DL-12: the files always stay, and the person reads how long it was seeded.
func TestPlanRemoval(t *testing.T) {
	t.Parallel()
	const keep = core.DownloadRemovalKeepsFiles
	for name, test := range map[string]struct {
		torrent map[string]any
		want    core.DownloadRemovalPlan
		err     core.DownloadClientReason
	}{
		"it downloads": {nil, core.DownloadRemovalPlan{Way: keep, Size: 10, Folder: "/downloads/tv/x/Film"}, ""},
		"it is seeded": {
			map[string]any{"state": "stalledUP", "seeding_time": 111659, "ratio": 0.42},
			core.DownloadRemovalPlan{Way: keep, Size: 10, Folder: "/downloads/tv/x/Film", Seeded: core.Seeding{Time: 111659 * time.Second, Percent: 42}},
			"",
		},
		"its files are gone":        {map[string]any{"state": "missingFiles"}, core.DownloadRemovalPlan{Way: keep, Size: 10, Folder: "/downloads/tv/x/Film"}, ""},
		"a magnet without its data": {map[string]any{"state": "metaDL", "size": -1, "content_path": ""}, core.DownloadRemovalPlan{Way: keep, Folder: "/downloads/tv/x"}, ""},
		"its files are moved":       {map[string]any{"state": "moving"}, core.DownloadRemovalPlan{Refusal: core.DownloadRemovalBusy, Size: 10, Folder: "/downloads/tv/x/Film"}, ""},
		"without its mark":          {map[string]any{"tags": "keep"}, core.DownloadRemovalPlan{}, core.DownloadClientJobChanged},
		"another torrent":           {map[string]any{"hash": strings.Repeat("b", 40)}, core.DownloadRemovalPlan{}, core.DownloadClientJobGone},
	} {
		s := newStandin(t, "5.3.2")
		s.torrents = []map[string]any{record(test.torrent)}
		plan, err := s.client().PlanRemoval(t.Context(), core.DownloadJobRef{ID: hashA, Mark: mark("a")})
		if downloader.ReasonOf(err) != test.err || plan != test.want {
			t.Errorf("%s: %+v, %v, want %+v", name, plan, err, test.want)
		}
		if len(s.received("torrents/delete")) != 0 {
			t.Errorf("%s: a question removed something", name)
		}
	}
}

// A torrent goes only when its ID and its mark match, and its files stay.
func TestRemoveKeepsTheFiles(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		torrent []map[string]any
		answer  http.HandlerFunc
		want    core.DownloadClientReason
		changes int
	}{
		"ours":             {torrent: []map[string]any{record()}, changes: 1},
		"without its mark": {torrent: []map[string]any{record(map[string]any{"tags": "keep"})}, want: core.DownloadClientJobChanged},
		"another mark":     {torrent: []map[string]any{record(map[string]any{"tags": string(mark("b"))})}, want: core.DownloadClientJobChanged},
		"gone":             {want: core.DownloadClientJobGone},
		"a failure inside": {torrent: []map[string]any{record()}, answer: text(http.StatusInternalServerError, ""), want: core.DownloadClientUnavailable, changes: 1},
	} {
		s := newStandin(t, "5.3.2")
		s.torrents = test.torrent
		if test.answer != nil {
			s.answers["torrents/delete"] = test.answer
		}
		err := s.client().Remove(t.Context(), core.DownloadJobRef{ID: hashA, Mark: mark("a")})
		if downloader.ReasonOf(err) != test.want || (err != nil) != (test.want != "") {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
		changes := s.received("torrents/delete")
		if len(changes) != test.changes {
			t.Errorf("%s: %d changes, want %d", name, len(changes), test.changes)
		}
		for _, one := range changes {
			if !slices.Equal(one.values["hashes"], []string{hashA}) || !slices.Equal(one.values["deleteFiles"], []string{"false"}) {
				t.Errorf("%s: change %v", name, one.values)
			}
		}
	}
	s := newStandin(t, "5.3.2")
	for _, ref := range []core.DownloadJobRef{{ID: "", Mark: mark("a")}, {ID: hashA}} {
		if err := s.client().Remove(t.Context(), ref); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%+v: %v", ref, err)
		}
	}
	if len(s.received("")) != 0 {
		t.Error("something was sent")
	}
}
