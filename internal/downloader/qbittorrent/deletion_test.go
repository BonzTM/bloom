package qbittorrent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// neighbor is a torrent of somebody else. The first letters of its hash name it.
func neighbor(name, folder, content string, more ...map[string]any) map[string]any {
	one := record(map[string]any{"hash": name + strings.Repeat("0", 40-len(name)), "name": name, "tags": "", "save_path": folder, "content_path": content})
	for _, fields := range more {
		maps.Copy(one, fields)
	}
	return one
}

// withFiles answers for each torrent, by the first letters of its hash.
func (s *standin) withFiles(files map[string]string) {
	s.answers["torrents/files"] = func(w http.ResponseWriter, r *http.Request) {
		for start, list := range files {
			if strings.HasPrefix(r.Form.Get("hash"), start) {
				text(http.StatusOK, list)(w, r)
				return
			}
		}
		text(http.StatusNotFound, "")(w, r)
	}
}

const filmFiles = `[{"name":"Film/a.mkv","size":7},{"name":"Film/b.srt","size":3}]`

// deletionCase is what lies beside our torrent, whose files are /downloads/tv/x/Film/a.mkv and b.srt.
type deletionCase struct {
	own    map[string]any
	others []map[string]any
	files  map[string]string
	no     core.DownloadDeletionRefusal
	err    core.DownloadClientReason
}

// crowd are many torrents, each with its own folder below the same one.
func crowd(number int, folder, content string) []map[string]any {
	many := make([]map[string]any, number)
	for index := range many {
		name := fmt.Sprintf("c%03d", index)
		many[index] = neighbor(name, folder, strings.ReplaceAll(content, "%", name))
	}
	return many
}

func deletionCases() map[string]deletionCase {
	film := func(list string) map[string]string {
		return map[string]string{hashA: filmFiles, "b": list, "c": `[{"name":"other","size":1}]`}
	}
	return map[string]deletionCase{
		"alone": {},
		"60 others in the same save folder, each with its own": {others: crowd(60, "/downloads/tv/x", "/downloads/tv/x/%"), files: film("")},
		"another one in a folder with a similar name":          {others: []map[string]any{neighbor("b", "/downloads/tv/x", "/downloads/tv/x/Film 2")}, files: film(filmFiles)},
		"another one in our folder, with its own files":        {others: []map[string]any{neighbor("b", "/downloads/tv/x", "/downloads/tv/x/Film")}, files: film(`[{"name":"Film/c.mkv","size":7}]`)},
		"a magnet link of somebody else without its data":      {others: []map[string]any{neighbor("b", "/downloads/tv/x", "", map[string]any{"size": -1})}},
		"another one has one of the files": {
			others: []map[string]any{neighbor("b", "/downloads/tv/x", "/downloads/tv/x/Film")}, files: film(`[{"name":"Film/b.srt","size":3}]`), no: core.DownloadFilesShared,
		},
		"another one is exactly one of the files": {
			others: []map[string]any{neighbor("b", "/downloads/tv/x/Film", "/downloads/tv/x/Film/a.mkv")}, files: film(`[{"name":"a.mkv","size":7}]`), no: core.DownloadFilesShared,
		},
		"another one without a folder of its own has one of them": {
			others: []map[string]any{neighbor("b", "/downloads/tv/x", "/downloads/tv/x")}, files: film(`[{"name":"z","size":1},{"name":"Film/a.mkv","size":7}]`), no: core.DownloadFilesShared,
		},
		"the same file in other letters": {
			others: []map[string]any{neighbor("b", `/Downloads\tv/x/`, "/Downloads/TV/x/FILM")}, files: film(`[{"name":"film/A.mkv","size":7}]`), no: core.DownloadFilesShared,
		},
		"an unfinished one will come here": {
			others: []map[string]any{neighbor("b", "/else", "/downloads/tv/x/Film", map[string]any{"download_path": "/downloads/tv/x"})}, files: film(filmFiles), no: core.DownloadFilesShared,
		},
		"51 others lie in our folder":         {others: crowd(51, "/downloads/tv/x/Film", "/downloads/tv/x/Film/%"), files: film(""), no: core.DownloadFilesCrowded},
		"50 others lie in our folder":         {others: crowd(50, "/downloads/tv/x/Film", "/downloads/tv/x/Film/%"), files: film("")},
		"the files of another one are hidden": {others: []map[string]any{neighbor("b", "/downloads/tv/x", "/downloads/tv/x/Film")}, files: map[string]string{hashA: filmFiles}, err: core.DownloadClientMalformed},
		"another one cannot be read":          {others: []map[string]any{{"hash": 5}}, err: core.DownloadClientMalformed},
		"one of our files is somewhere else":  {files: film(""), own: map[string]any{"content_path": "/downloads/tv/x/Film/a.mkv"}, no: core.DownloadFilesUnknown},
		"it has no files yet":                 {files: map[string]string{hashA: `[]`}, own: map[string]any{"state": "metaDL", "content_path": ""}, no: core.DownloadFilesUnknown},
		"it says that it has none":            {files: map[string]string{hashA: `[]`}, no: core.DownloadFilesUnknown},
		"its parts are checked":               {own: map[string]any{"state": "checkingUP"}, no: core.DownloadFilesBusy},
		"its files are moved":                 {own: map[string]any{"state": "moving"}, no: core.DownloadFilesBusy},
		"without its mark":                    {own: map[string]any{"tags": "keep"}, err: core.DownloadClientJobChanged},
	}
}

func (test deletionCase) standin(t *testing.T) *standin {
	t.Helper()
	s := newStandin(t, "5.3.2")
	s.torrents = append([]map[string]any{record(map[string]any{"state": "stalledUP"}, test.own)}, test.others...)
	if test.files == nil {
		test.files = map[string]string{hashA: filmFiles}
	}
	s.withFiles(test.files)
	s.answers["app/getDirectoryContent"] = s.folder(test.files[hashA])
	return s
}

// folder answers as the disk does: with the files of this torrent, and after a deletion without them.
func (s *standin) folder(list string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var files []fileName
		if err := json.Unmarshal([]byte(list), &files); err != nil {
			s.t.Error(err)
		}
		left := []string{}
		for _, file := range files {
			path := fmt.Sprint(s.torrents[0]["save_path"]) + "/" + file.Name
			if filepath.Dir(path) == r.Form.Get("dirPath") && !s.hasDeleted() {
				left = append(left, strconv.Quote(path))
			}
		}
		if len(left) == 0 {
			text(http.StatusNotFound, "Directory does not exist")(w, r)
			return
		}
		text(http.StatusOK, "["+strings.Join(left, ",")+"]")(w, r)
	}
}

// hasDeleted is only for an answer, which has the lock.
func (s *standin) hasDeleted() bool {
	return slices.ContainsFunc(s.calls, func(one request) bool { return one.path == "torrents/delete" })
}

// deletions are the calls that delete files.
func (s *standin) deletions() (calls []request) {
	for _, one := range s.received("torrents/delete") {
		if one.values.Get("deleteFiles") != "false" {
			calls = append(calls, one)
		}
	}
	return calls
}

// DL-12: Bloom offers to delete the files only when no other torrent can miss them, and the call
// itself asks all of it again.
func TestDeletionOnlyOfFilesThatAreOurs(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	free, err := deletionCase{}.standin(t).client().PlanDeletion(t.Context(), ref)
	if err != nil || len(free.Files) != 2 || free.Files[0] != (core.DownloadFile{Path: "/downloads/tv/x/Film/a.mkv", Size: 7}) || free.Fingerprint == "" {
		t.Fatalf("PlanDeletion = %+v, %v", free, err)
	}
	for name, test := range deletionCases() {
		s := test.standin(t)
		plan, err := s.client().PlanDeletion(t.Context(), ref)
		if downloader.ReasonOf(err) != test.err || plan.Refusal != test.no || (plan.Fingerprint == "") != (test.no != "" || test.err != "") {
			t.Errorf("%s: %+v, %v, want %q %q", name, plan, err, test.no, test.err)
		}
		if len(s.received("torrents/delete")) != 0 {
			t.Errorf("%s: a question deleted something", name)
		}
		_, err = s.client().RemoveWithFiles(t.Context(), ref, free.Fingerprint)
		want := 1
		if test.no != "" || test.err != "" {
			want = 0
		}
		if calls := s.deletions(); len(calls) != want || (err == nil) != (want == 1) || test.no != "" && !errors.Is(err, core.ErrDownloadFilesChanged) {
			t.Errorf("%s: %d deletions, %v, want %d", name, len(calls), err, want)
		} else if want == 1 && (calls[0].values.Get("hashes") != hashA || calls[0].values.Get("deleteFiles") != "true") {
			t.Errorf("%s: the call is %v", name, calls[0].values)
		}
	}
}

// DL-12: something is not as the person saw it.
func TestDeletionNeedsTheSameFiles(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	free, err := deletionCase{}.standin(t).client().PlanDeletion(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		own         map[string]any
		files       string
		fingerprint string
	}{
		"a file more":      {files: `[{"name":"Film/a.mkv","size":7},{"name":"Film/b.srt","size":3},{"name":"Film/c","size":1}]`, fingerprint: free.Fingerprint},
		"a file less":      {files: `[{"name":"Film/a.mkv","size":7}]`, fingerprint: free.Fingerprint},
		"another size":     {files: `[{"name":"Film/a.mkv","size":8},{"name":"Film/b.srt","size":3}]`, fingerprint: free.Fingerprint},
		"another name":     {files: `[{"name":"Film/a2.mkv","size":7},{"name":"Film/b.srt","size":3}]`, fingerprint: free.Fingerprint},
		"another folder":   {own: map[string]any{"save_path": "/library", "content_path": "/library/Film"}, files: filmFiles, fingerprint: free.Fingerprint},
		"no fingerprint":   {files: filmFiles},
		"some fingerprint": {files: filmFiles, fingerprint: strings.Repeat("0", 64)},
	} {
		s := deletionCase{own: test.own, files: map[string]string{hashA: test.files}}.standin(t)
		if _, err := s.client().RemoveWithFiles(t.Context(), ref, test.fingerprint); !errors.Is(err, core.ErrDownloadFilesChanged) || len(s.received("torrents/delete")) != 0 {
			t.Errorf("%s: %v, and %d calls", name, err, len(s.received("torrents/delete")))
		}
	}
	s := deletionCase{files: map[string]string{hashA: `[{"name":"Film/b.srt","size":3},{"name":"Film/a.mkv","size":7}]`}}.standin(t)
	if _, err := s.client().RemoveWithFiles(t.Context(), ref, free.Fingerprint); err != nil || len(s.deletions()) != 1 {
		t.Errorf("the same files in another order: %v, and %d deletions", err, len(s.deletions()))
	}
	old := deletionCase{}.standin(t)
	old.version = "4.6.7"
	if _, err := old.client().RemoveWithFiles(t.Context(), ref, free.Fingerprint); downloader.ReasonOf(err) != core.DownloadClientOldVersion || len(old.received("torrents/delete")) != 0 {
		t.Errorf("an older version: %v, and %d calls", err, len(old.received("torrents/delete")))
	}
}

// Only one line may let a download client delete files.
func TestOnePlaceDeletesFiles(t *testing.T) {
	t.Parallel()
	found := map[string]int{}
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, err := os.ReadFile(path)
		for _, word := range []string{`"deleteFiles": {"true"}`, `"deleteFiles": {"false"}`, "deleteFiles", "del_files"} {
			found[word] += strings.Count(string(content), word)
		}
		return err
	})
	want := map[string]int{`"deleteFiles": {"true"}`: 1, `"deleteFiles": {"false"}`: 1, "deleteFiles": 2}
	if err != nil {
		t.Fatal(err)
	}
	for word, number := range want {
		if found[word] != number {
			t.Errorf("%s stands %d times, want %d", word, found[word], number)
		}
	}
	if found["del_files"] == 0 {
		t.Error("the search did not read the other clients")
	}
}

// qBittorrent says yes to a deletion that fails, such as one to a trash that it cannot use. So
// Bloom looks whether the files are gone.
func TestDeletionIsSeen(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	const folder = "/downloads/tv/x/Film"
	for name, test := range map[string]struct {
		// folders are the answers after the call, one for each look. The last one stays.
		folders []string
		status  int
		left    bool
	}{
		"its folder is gone":                 {[]string{"Directory does not exist"}, http.StatusNotFound, false},
		"only files of others are left":      {[]string{`["` + folder + `/notes.txt"]`}, http.StatusOK, false},
		"it takes a moment":                  {[]string{`["` + folder + `/a.mkv","` + folder + `/b.srt"]`, `["` + folder + `/b.srt"]`, `[]`}, http.StatusOK, false},
		"they stay":                          {[]string{`["` + folder + `/a.mkv","` + folder + `/b.srt"]`}, http.StatusOK, true},
		"one of them stays":                  {[]string{`["` + folder + `/b.srt"]`}, http.StatusOK, true},
		"one of them stays, as it was named": {[]string{`["` + folder + `/a.mkv.!qB"]`}, http.StatusOK, true},
		"another not found, of a gateway":    {[]string{`<html>Not Found`}, http.StatusNotFound, true},
		"the folder cannot be read":          {[]string{`no`}, http.StatusOK, true},
		"qBittorrent ends now":               {[]string{``}, http.StatusBadGateway, true},
	} {
		s := deletionCase{}.standin(t)
		looks, before := 0, s.answers["app/getDirectoryContent"]
		s.answers["app/getDirectoryContent"] = func(w http.ResponseWriter, r *http.Request) {
			if !s.hasDeleted() {
				before(w, r)
				return
			}
			if r.Form.Get("dirPath") != folder {
				t.Errorf("%s: it looks into %q", name, r.Form.Get("dirPath"))
			}
			text(test.status, test.folders[min(looks, len(test.folders)-1)])(w, r)
			looks++
		}
		client := s.client()
		client.lookWait = time.Millisecond
		free, err := client.PlanDeletion(t.Context(), ref)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.RemoveWithFiles(t.Context(), ref, free.Fingerprint)
		if errors.Is(err, core.ErrDownloadFilesLeft) != test.left || (err != nil) != test.left || len(s.deletions()) != 1 {
			t.Errorf("%s: %v, and %d deletions", name, err, len(s.deletions()))
		}
	}
}

// A page shows a long path only in part. The look afterwards needs the whole one: a folder that
// does not exist looks like one whose files are gone.
func TestDeletionOfALongPath(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	name := strings.Repeat("Long.Name.", 20)
	deep := "/downloads/tv/x/" + name + "/" + name + "/" + name + "/" + name
	s := deletionCase{own: map[string]any{"content_path": "/downloads/tv/x/" + name}, files: map[string]string{
		hashA: `[{"name":"` + strings.TrimPrefix(deep, "/downloads/tv/x/") + `/a.mkv","size":7}]`,
	}}.standin(t)
	s.answers["app/getDirectoryContent"] = func(w http.ResponseWriter, r *http.Request) {
		if r.Form.Get("dirPath") == deep {
			text(http.StatusOK, `["`+deep+`/a.mkv"]`)(w, r)
			return
		}
		text(http.StatusNotFound, "Directory does not exist")(w, r)
	}
	client := s.client()
	client.lookWait = time.Millisecond
	plan, err := client.PlanDeletion(t.Context(), ref)
	if err != nil || plan.Files[0].Path == deep+"/a.mkv" {
		t.Fatalf("PlanDeletion = %+v, %v, and the path is not cut", plan, err)
	}
	if _, err := client.RemoveWithFiles(t.Context(), ref, plan.Fingerprint); !errors.Is(err, core.ErrDownloadFilesLeft) {
		t.Errorf("the file is still there: %v", err)
	}
}

// DL-12: the trash still takes space, so the person has to know. A change of that setting after the
// question is a change too.
func TestDeletionToTheTrash(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	with := func(option string) *Client {
		s := deletionCase{}.standin(t)
		s.answers["app/preferences"] = text(http.StatusOK, `{"save_path":"/downloads","torrent_content_remove_option":"`+option+`"}`)
		return s.client()
	}
	trash, err := with("MoveToTrash").PlanDeletion(t.Context(), ref)
	if err != nil || !trash.Trash {
		t.Fatalf("PlanDeletion = %+v, %v", trash, err)
	}
	if kept, err := with("MoveToTrash").RemoveWithFiles(t.Context(), ref, trash.Fingerprint); err != nil || !kept {
		t.Errorf("to the trash: %t, %v", kept, err)
	}
	if _, err := with("Delete").RemoveWithFiles(t.Context(), ref, trash.Fingerprint); !errors.Is(err, core.ErrDownloadFilesChanged) {
		t.Errorf("somebody turned the trash off: %v", err)
	}
	if free, err := with("Delete").PlanDeletion(t.Context(), ref); err != nil || free.Trash {
		t.Errorf("without the trash: %+v, %v", free, err)
	}
}

// A disk that is not mounted looks like one whose files are gone. Then nobody may read that they were
// deleted, because they are there again when the disk is.
// One file that is there is enough for the offer. The other one was not seen, so nobody can say
// afterwards that it has gone.
func TestDeletionNeedsTheFilesThere(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	free, err := deletionCase{}.standin(t).client().PlanDeletion(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		status int
		body   string
		offers bool
		no     core.DownloadDeletionRefusal
		err    core.DownloadClientReason
	}{
		"the disk is not mounted":        {status: http.StatusNotFound, body: "Directory does not exist", no: core.DownloadFilesMissing},
		"the folder is empty":            {status: http.StatusOK, body: `[]`, no: core.DownloadFilesMissing},
		"only files of others are there": {status: http.StatusOK, body: `["/downloads/tv/x/Film/notes.txt"]`, no: core.DownloadFilesMissing},
		"one of the files is there":      {status: http.StatusOK, body: `["/downloads/tv/x/Film/b.srt"]`, offers: true},
		"one that is not complete":       {status: http.StatusOK, body: `["/downloads/tv/x/Film/a.mkv.!qB"]`, offers: true},
		"nobody can look":                {status: http.StatusNotFound, body: "<html>", err: core.DownloadClientMalformed},
	} {
		s := deletionCase{}.standin(t)
		there := text(test.status, test.body)
		s.answers["app/getDirectoryContent"] = func(w http.ResponseWriter, r *http.Request) {
			if s.hasDeleted() {
				text(http.StatusNotFound, "Directory does not exist")(w, r)
				return
			}
			there(w, r)
		}
		plan, err := s.client().PlanDeletion(t.Context(), ref)
		if plan.Refusal != test.no || downloader.ReasonOf(err) != test.err || (plan.Fingerprint != "") != test.offers {
			t.Errorf("%s: the question is %+v, %v", name, plan, err)
		}
		_, err = s.client().RemoveWithFiles(t.Context(), ref, free.Fingerprint)
		if calls := len(s.received("torrents/delete")); (calls == 1) != test.offers || test.offers && !errors.Is(err, core.ErrDownloadFilesLeft) || err == nil || test.no != "" && !errors.Is(err, core.ErrDownloadFilesChanged) {
			t.Errorf("%s: %d calls, %v", name, calls, err)
		}
	}
}

// Clients with many torrents have automatic clean-ups. When one leaves between two pages, the ones
// behind it move up, and one of them is in no page.
func TestDeletionReadsAllTorrentsAtOnce(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	shares := neighbor("b", "/downloads/tv/x", "/downloads/tv/x/Film")
	others := append(crowd(pageSize-1, "/downloads/tv", "/downloads/tv/%"), shares)
	s := deletionCase{others: others, files: map[string]string{hashA: filmFiles, "b": filmFiles}}.standin(t)
	all := s.torrents
	s.answers["torrents/info"] = func(w http.ResponseWriter, r *http.Request) {
		found := all
		if hash := r.Form.Get("hashes"); hash != "" {
			found = all[:1]
		}
		if limit, err := strconv.Atoi(r.Form.Get("limit")); err == nil {
			offset, _ := strconv.Atoi(r.Form.Get("offset")) //nolint:errcheck // Absent is 0.
			if offset > 0 {
				found = slices.Concat(all[:1], all[2:]) // One left since the first page.
			}
			found = found[min(offset, len(found)):min(offset+limit, len(found))]
		}
		body, err := json.Marshal(found)
		if err != nil {
			t.Error(err)
		}
		text(http.StatusOK, string(body))(w, r)
	}
	if plan, err := s.client().PlanDeletion(t.Context(), ref); err != nil || plan.Refusal != core.DownloadFilesShared {
		t.Errorf("another torrent has the files, and the question is %q, %v", plan.Refusal, err)
	}
}

// The answer about a folder that nobody may read is an empty list, as if its files were gone. Only
// what was there before, and is not there after, has gone.
func TestDeletionKnowsOnlyWhatItSaw(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	const folder = "/downloads/tv/x/Film"
	for name, test := range map[string]struct {
		files  string
		before string
		left   bool
	}{
		"both were there": {files: `[{"name":"Film/a.mkv","size":7,"progress":1},{"name":"Film/b.srt","size":3,"progress":1}]`, before: `["` + folder + `/a.mkv","` + folder + `/b.srt"]`},
		"one was hidden before, such as .nfo": {
			files: `[{"name":"Film/a.mkv","size":7,"progress":1},{"name":"Film/.nfo","size":3,"progress":1}]`, before: `["` + folder + `/a.mkv"]`, left: true,
		},
		"one was never written, because nobody wants it": {
			files: `[{"name":"Film/a.mkv","size":7,"progress":1},{"name":"Film/sample.mkv","size":3,"progress":0}]`, before: `["` + folder + `/a.mkv"]`,
		},
		"a part of one was not seen": {
			files: `[{"name":"Film/a.mkv","size":7,"progress":1},{"name":"Film/b.srt","size":3,"progress":0.1}]`, before: `["` + folder + `/a.mkv"]`, left: true,
		},
		"nobody says whether one was written": {
			files: `[{"name":"Film/a.mkv","size":7},{"name":"Film/b.srt","size":3}]`, before: `["` + folder + `/a.mkv"]`, left: true,
		},
		"another folder cannot be read": {
			files: `[{"name":"Film/a.mkv","size":7,"progress":1},{"name":"Film/sub/b.srt","size":3,"progress":1}]`, before: `["` + folder + `/a.mkv"]`, left: true,
		},
	} {
		s := deletionCase{files: map[string]string{hashA: test.files}}.standin(t)
		s.answers["app/getDirectoryContent"] = func(w http.ResponseWriter, r *http.Request) {
			if r.Form.Get("dirPath") != folder || s.hasDeleted() {
				text(http.StatusOK, `[]`)(w, r)
				return
			}
			text(http.StatusOK, test.before)(w, r)
		}
		client := s.client()
		client.lookWait = time.Millisecond
		plan, err := client.PlanDeletion(t.Context(), ref)
		if err != nil || plan.Refusal != "" {
			t.Fatalf("%s: %+v, %v", name, plan, err)
		}
		if _, err = client.RemoveWithFiles(t.Context(), ref, plan.Fingerprint); errors.Is(err, core.ErrDownloadFilesLeft) != test.left || (err != nil) != test.left {
			t.Errorf("%s: %v, want the files left: %t", name, err, test.left)
		}
	}
}

// Nobody knows what another word of this setting does to the files.
func TestDeletionNeedsAKnownSetting(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	for option, want := range map[string]core.DownloadDeletionRefusal{
		`"torrent_content_remove_option":"Delete"`: "", `"torrent_content_remove_option":"MoveToTrash"`: "",
		`"torrent_content_remove_option":"Archive"`: core.DownloadFilesUnknown, `"torrent_content_remove_option":1`: "", `"merge_trackers":false`: core.DownloadFilesUnknown,
	} {
		s := deletionCase{}.standin(t)
		s.answers["app/preferences"] = text(http.StatusOK, `{"save_path":"/downloads",`+option+`}`)
		plan, err := s.client().PlanDeletion(t.Context(), ref)
		if broken := strings.HasSuffix(option, ":1"); (err != nil) != broken || plan.Refusal != want || broken && plan.Fingerprint != "" {
			t.Errorf("%s: %+v, %v", option, plan, err)
		}
	}
}

// Somebody takes one album of a large collection. Bloom looks into a bounded number of folders, and
// the one that has something comes first.
func TestDeletionInACollection(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	album := func(number int) string { return fmt.Sprintf("Film/%03d", number) }
	for name, test := range map[string]struct {
		albums int
		wanted func(number int) bool
		left   bool
	}{
		"only the one behind 50 others":     {albums: 51, wanted: func(number int) bool { return number == 51 }},
		"exactly as many as Bloom looks at": {albums: 50, wanted: func(int) bool { return true }},
		"more than Bloom looks at":          {albums: 51, wanted: func(int) bool { return true }, left: true},
	} {
		list, there := make([]string, 0, test.albums), map[string]string{}
		for number := 1; number <= test.albums; number++ {
			progress := 0
			if test.wanted(number) {
				progress = 1
				there["/downloads/tv/x/"+album(number)] = `["/downloads/tv/x/` + album(number) + `/a.flac"]`
			}
			list = append(list, fmt.Sprintf(`{"name":"%s/a.flac","size":7,"progress":%d}`, album(number), progress))
		}
		s := deletionCase{files: map[string]string{hashA: "[" + strings.Join(list, ",") + "]"}}.standin(t)
		s.answers["app/getDirectoryContent"] = func(w http.ResponseWriter, r *http.Request) {
			if body := there[r.Form.Get("dirPath")]; body != "" && !s.hasDeleted() {
				text(http.StatusOK, body)(w, r)
				return
			}
			text(http.StatusNotFound, "Directory does not exist")(w, r)
		}
		client := s.client()
		client.lookWait = time.Millisecond
		plan, err := client.PlanDeletion(t.Context(), ref)
		if err != nil || plan.Refusal != "" || len(plan.Files) != test.albums {
			t.Errorf("%s: the question is %q with %d files, %v", name, plan.Refusal, len(plan.Files), err)
			continue
		}
		_, err = client.RemoveWithFiles(t.Context(), ref, plan.Fingerprint)
		if errors.Is(err, core.ErrDownloadFilesLeft) != test.left || (err != nil) != test.left || len(s.deletions()) != 1 {
			t.Errorf("%s: %v, and %d deletions", name, err, len(s.deletions()))
		}
	}
}

// For a moment after a check of its parts, 5.3.2 says that no file of a finished torrent has
// anything. Its record of the whole torrent is right then. So nobody may take a file for one that
// was never written.
func TestDeletionWithAStaleProgress(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	const folder = "/downloads/tv/x/Film"
	for name, test := range map[string]struct {
		files, before string
		left          bool
	}{
		"both files are there": {
			files: `[{"name":"Film/a.mkv","size":7,"progress":0},{"name":"Film/b.srt","size":3,"progress":0}]`, before: `["` + folder + `/a.mkv","` + folder + `/b.srt"]`,
		},
		"one is hidden": {
			files: `[{"name":"Film/a.mkv","size":7,"progress":0},{"name":"Film/.nfo","size":3,"progress":0}]`, before: `["` + folder + `/a.mkv"]`, left: true,
		},
		"one is hidden, and only its progress is stale": {
			files: `[{"name":"Film/a.mkv","size":7,"progress":1},{"name":"Film/.nfo","size":3,"progress":0}]`, before: `["` + folder + `/a.mkv"]`, left: true,
		},
	} {
		s := deletionCase{own: map[string]any{"amount_left": 0}, files: map[string]string{hashA: test.files}}.standin(t)
		s.answers["app/getDirectoryContent"] = func(w http.ResponseWriter, r *http.Request) {
			if s.hasDeleted() {
				text(http.StatusOK, `[]`)(w, r)
				return
			}
			text(http.StatusOK, test.before)(w, r)
		}
		client := s.client()
		client.lookWait = time.Millisecond
		plan, err := client.PlanDeletion(t.Context(), ref)
		if err != nil || plan.Refusal != "" {
			t.Errorf("%s: the question is %q, %v", name, plan.Refusal, err)
			continue
		}
		if _, err = client.RemoveWithFiles(t.Context(), ref, plan.Fingerprint); errors.Is(err, core.ErrDownloadFilesLeft) != test.left || (err != nil) != test.left {
			t.Errorf("%s: %v, want the files left: %t", name, err, test.left)
		}
	}
}

// One file of a finished torrent is lost, and qBittorrent sees it at its next start. Then it says
// that no file has anything, and that all is missing. What is left is still on the disk.
func TestDeletionOfAFailedTorrent(t *testing.T) {
	t.Parallel()
	ref := core.DownloadJobRef{ID: hashA, Mark: mark("a")}
	const folder = "/downloads/tv/x/Film"
	for name, test := range map[string]struct {
		state, before string
		no            core.DownloadDeletionRefusal
		left          bool
	}{
		"one file is lost":            {state: "missingFiles", before: `["` + folder + `/b.srt"]`, left: true},
		"they are back":               {state: "missingFiles", before: `["` + folder + `/a.mkv","` + folder + `/b.srt"]`},
		"all are lost":                {state: "missingFiles", before: `[]`, no: core.DownloadFilesMissing},
		"qBittorrent could not write": {state: "error", before: `["` + folder + `/a.mkv"]`, left: true},
	} {
		s := deletionCase{
			own:   map[string]any{"state": test.state, "amount_left": 10},
			files: map[string]string{hashA: `[{"name":"Film/a.mkv","size":7,"progress":0},{"name":"Film/b.srt","size":3,"progress":0}]`},
		}.standin(t)
		s.answers["app/getDirectoryContent"] = func(w http.ResponseWriter, r *http.Request) {
			if s.hasDeleted() {
				text(http.StatusOK, `[]`)(w, r)
				return
			}
			text(http.StatusOK, test.before)(w, r)
		}
		client := s.client()
		client.lookWait = time.Millisecond
		plan, err := client.PlanDeletion(t.Context(), ref)
		if err != nil || plan.Refusal != test.no {
			t.Errorf("%s: the question is %q, %v, want %q", name, plan.Refusal, err, test.no)
		}
		if plan.Refusal != "" || err != nil {
			continue
		}
		if _, err = client.RemoveWithFiles(t.Context(), ref, plan.Fingerprint); errors.Is(err, core.ErrDownloadFilesLeft) != test.left || (err != nil) != test.left {
			t.Errorf("%s: %v, want the files left: %t", name, err, test.left)
		}
	}
}
