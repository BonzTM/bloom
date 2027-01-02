//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// fileSites adds a site for Usenet and one for torrents, and returns the results of a search
// at both by their title.
func (s *searchSite) fileSites(ctx context.Context, t *testing.T, person *harness.Client) map[string]string {
	t.Helper()
	for name, site := range map[string]object{"Files": s.newIndexer("Files", "newznab", "/files/api", standin.IndexerKey), "Torrents": s.newIndexer("Torrents", "torznab", "/torrents/api", standin.IndexerKey)} {
		if s.ids[name] == "" {
			var saved indexerSite
			s.do(ctx, t, http.StatusCreated, "search-site-"+name, http.MethodPost, "/indexers/sites", site, &saved)
			s.ids[name] = saved.ID
		}
	}
	s.onlySites(ctx, t, "Files", "Torrents")
	id := s.search(ctx, t, person).ID
	s.until(ctx, t, person, id, "both sites answered", func(search releaseSearch) bool { return search.Found == 7 })
	var page struct {
		Items []struct{ ID, Title string }
	}
	if err := person.Expect(ctx, http.StatusOK, "file-results", http.MethodGet, "/indexers/searches/"+id+"/results", nil, &page); err != nil {
		t.Fatal(err)
	}
	releases := map[string]string{}
	for _, item := range page.Items {
		releases[item.Title] = item.ID
	}
	return releases
}

func (s *searchSite) save(ctx context.Context, t *testing.T, person *harness.Client, release string) (int, []byte, refusal) {
	t.Helper()
	status, body, err := person.Send(ctx, http.MethodPost, "/indexers/releases/"+release+"/file", nil)
	if err != nil {
		t.Fatal(err)
	}
	var refused refusal
	if status != http.StatusOK {
		if err := json.Unmarshal(body, &refused); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	return status, body, refused
}

// checkSaveFiles: IX-9.
func checkSaveFiles(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	person := s.person(ctx, t, s.bloom, s.people[0])
	releases := s.fileSites(ctx, t, person)
	s.withoutFileLimit(ctx, t)
	magnet, err := json.Marshal(map[string]string{"magnet": standin.Magnet})
	if err != nil {
		t.Fatal(err)
	}
	for title, want := range map[string]string{"whole": standin.NZB, "torrent": standin.Torrent, "linked": string(magnet)} {
		if status, body, _ := s.save(ctx, t, person, releases[title]); status != http.StatusOK || string(bytes.TrimSpace(body)) != want {
			t.Errorf("%s: %d %q, want %q", title, status, body, want)
		}
	}
	for title, want := range map[string]refusal{
		"page": {Code: "indexer_check_failed", Reason: "malformed"}, "gone": {Code: "indexer_check_failed", Reason: "gone"}, "large": {Code: "indexer_check_failed", Reason: "too_large"},
		"elsewhere": {Code: "indexer_check_failed", Reason: "host_not_allowed", Host: "elsewhere.example.com"},
	} {
		if status, _, refused := s.save(ctx, t, person, releases[title]); status != http.StatusUnprocessableEntity || refused != want {
			t.Errorf("%s: %d %+v, want %+v", title, status, refused, want)
		}
	}
	if status, _, refused := s.save(ctx, t, s.person(ctx, t, s.bloom, s.people[1]), releases["whole"]); status != http.StatusNotFound || refused.Code != "not_found" {
		t.Errorf("somebody else: %d %+v", status, refused)
	}
	s.checkSaveLog(t, releases)
	search, _, _ := strings.Cut(releases["whole"], ".")
	yesterday := time.Now().Add(-25 * time.Hour).UTC().Format("2006-01-02T15:04:05.000000Z")
	if changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE release_searches SET created_at = '"+yesterday+"' WHERE id = '"+search+"'"); err != nil || changed != 1 {
		t.Fatalf("moved %d searches, %v", changed, err)
	}
	if status, _, refused := s.save(ctx, t, person, releases["whole"]); status != http.StatusGone || refused.Code != "search_expired" {
		t.Errorf("a day later: %d %+v", status, refused)
	}
}

func (s *searchSite) withoutFileLimit(ctx context.Context, t *testing.T) {
	t.Helper()
	if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE indexer_sites SET fetches_per_day = NULL"); err != nil {
		t.Fatal(err)
	}
}

// checkSaveLog: each attempt has one line with its site, its result, and its reason.
func (s *searchSite) checkSaveLog(t *testing.T, releases map[string]string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(s.evidence, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]string{}
	for line := range strings.Lines(string(content)) {
		var entry struct{ Action, Resource, Result, Reason, Title string }
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Action == "release.save" {
			lines[entry.Resource] += entry.Result + " " + entry.Reason + entry.Title + ";"
		}
	}
	for title, want := range map[string]string{
		"whole": "success saved;", "torrent": "success saved;", "linked": "success saved;", "page": "failure malformed;", "gone": "failure gone;",
		"large": "failure too_large;", "elsewhere": "failure host_not_allowed;",
	} {
		site := "Files"
		if title == "torrent" || title == "linked" {
			site = "Torrents"
		}
		if got := lines["indexer_site:"+s.ids[site]+"/release:"+releases[title]]; got != want {
			t.Errorf("%s: the security log has %q, want %q", title, got, want)
		}
	}
	if got := lines["release:unresolved"]; got != "failure not_found;" {
		t.Errorf("somebody else: the security log has %q", got)
	}
}

// checkFileLimit: IX-7 for files. Two processes get three files at once, and the limit is 2.
func checkFileLimit(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	person := s.person(ctx, t, s.bloom, s.people[0])
	releases := s.fileSites(ctx, t, person)
	if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE indexer_sites SET fetches_per_day = 2 WHERE name = 'Files'"); err != nil {
		t.Fatal(err)
	}
	if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "DELETE FROM indexer_site_uses"); err != nil {
		t.Fatal(err)
	}
	began, other := time.Now(), s.person(ctx, t, s.second, s.people[0])
	answers := make(chan string, 3)
	for index := range cap(answers) {
		client := []*harness.Client{person, other}[index%2]
		go func() {
			status, body, err := client.Send(ctx, http.MethodPost, "/indexers/releases/"+releases["whole"]+"/file", nil)
			var refused struct {
				Code, Reason string
				Until        time.Time
			}
			if status != http.StatusOK && err == nil {
				err = json.Unmarshal(body, &refused)
			}
			answers <- fmt.Sprint(status, " ", refused.Code, " ", refused.Reason, " ", status == http.StatusOK || refused.Until.Sub(began).Round(time.Hour) == 24*time.Hour, " ", err)
		}()
	}
	got := map[string]int{}
	for range cap(answers) {
		got[<-answers]++
	}
	if calls := len(s.indexer.Calls("", "/file/whole")) - s.callsBefore("/file/whole", began); calls != 2 || got["200   true <nil>"] != 2 || got["429 indexer_site_waits daily_limit true <nil>"] != 1 {
		t.Errorf("three files made %d calls, and ended as %v", calls, got)
	}
	if status, _, _ := s.save(ctx, t, person, releases["torrent"]); status != http.StatusOK {
		t.Errorf("the other site: %d", status)
	}
	s.withoutFileLimit(ctx, t)
	s.onlySites(ctx, t, "Three")
}

func (s *searchSite) callsBefore(path string, moment time.Time) int {
	count := 0
	for _, call := range s.indexer.Calls("", path) {
		if call.At.Before(moment) {
			count++
		}
	}
	return count
}

// checkSearchSecrets: IX-11. After every action, good and bad, the key of the sites is in no
// record, log, answer, or trace. The same places have the name of a site, and the sites
// have got the key.
func checkSearchSecrets(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	if err := s.bloom.Stop(); err != nil { // It sends the last traces.
		t.Fatal(err)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	if s.indexer.WithKey() == 0 || len(s.indexer.Calls("", "/file/elsewhere")) == 0 {
		t.Error("no site got the key, so this shows nothing")
	}
	places := map[string]string{}
	for table, content := range s.snapshot(ctx, t) {
		places["records"] += fmt.Sprint(table, content.Rows)
	}
	for _, call := range s.collector.Calls("", "") {
		places["traces"] += call.Body
	}
	err := filepath.WalkDir(s.evidence, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "-calls.json") { // The stand-ins keep what they got.
			return err
		}
		content, err := os.ReadFile(path)
		places["log and answers"] += string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for place, control := range map[string]string{"records": "Torrents", "log and answers": "Torrents", "traces": "outbound GET"} {
		if content := places[place]; !strings.Contains(content, control) || strings.Contains(content, standin.IndexerKey) {
			t.Errorf("the %s: has the control %t, has the key %t", place, strings.Contains(content, control), strings.Contains(content, standin.IndexerKey))
		}
	}
}
