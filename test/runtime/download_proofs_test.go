//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/access"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// checkUsedID: DL-7. The job of Bloom is gone, and a job of somebody else has its ID. A client
// that begins to count again does that, and so does a person who adds the same torrent.
func checkUsedID(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	const name = "A file of somebody else"
	for _, kind := range clientKinds {
		sent, id := s.atClient(ctx, t, kind, false, 0)
		s.downloadClients.Change(func(job *standin.ClientJob) bool { return job.Client != kind || job.ID != id })
		other := standin.ClientJob{Client: kind, ID: id, Name: name, Tags: "private", Category: standin.ClientCategory, Finished: true}
		s.downloadClients.Put(other)
		if status, refused := s.answer(ctx, t, s.api, http.MethodGet, removal(sent), nil); status != http.StatusUnprocessableEntity || refused.Code != "download_client_check_failed" {
			t.Errorf("%s: the question about a used ID: %d %+v", kind, status, refused)
		}
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, removal(sent), object{"way": "keep_files"}); status < http.StatusBadRequest {
			t.Errorf("%s: a removal by a used ID: %d %+v", kind, status, refused)
		}
		s.missingSoon(ctx, t, sent)
		if now := s.until(ctx, t, kind+", with a used ID", sent.ID, "following"); now.Job.State == "finished" {
			t.Errorf("%s: Bloom follows the job of somebody else: %+v", kind, now)
		}
		s.assertChanges(t, "with a used ID", kind, id)
		if !slices.ContainsFunc(s.downloadClients.Jobs(kind), func(job standin.ClientJob) bool {
			return job.ID == id && job.Name == name && job.Tags == other.Tags && !job.Paused
		}) {
			t.Errorf("%s: the job of somebody else changed", kind)
		}
	}
	if _, body, err := s.api.Send(ctx, http.MethodGet, downloadsPath+"?page_size=100", nil); err != nil || bytes.Contains(body, []byte(name)) {
		t.Errorf("the list has a job of somebody else: %v", err)
	}
}

// missingSoon moves the clock past the 5 minutes, and waits until Bloom misses the job.
func (s *downloadSite) missingSoon(ctx context.Context, t *testing.T, one download) {
	t.Helper()
	ago := time.Now().UTC().Add(-5 * time.Minute).Format("2006-01-02T15:04:05.000000Z")
	s.wait(ctx, t, shortPass, "a list without the job", func(ctx context.Context) error {
		moved, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE downloads SET absent_since = '"+ago+"' WHERE id = '"+one.ID+"' AND absent_since IS NOT NULL")
		if err == nil && moved != 1 {
			err = errors.New("no look has missed it yet")
		}
		return err
	})
	s.see(ctx, t, "its job is missing", one, func(now download) bool { return now.MissingSince != nil })
}

// checkOnlySearching: DL-15. Somebody who may only search calls each route of Downloaders.
func checkOnlySearching(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	sent, id := s.atClient(ctx, t, "sabnzbd", true, 1)
	var role struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "only-searching-role", http.MethodPost, "/roles", object{"name": "only searching", "permissions": []string{"releases.search"}}, &role)
	s.do(ctx, t, http.StatusCreated, "only-searching", http.MethodPost, "/accounts", object{"username": "only-searching", "password": memberPassword, "role_ids": []string{role.ID}}, nil)
	person, err := s.bloom.SignIn(ctx, "only-searching", memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	matrix, err := access.Expected()
	if err != nil {
		t.Fatal(err)
	}
	before, calls := s.managed(ctx, t), 0
	for route := range matrix {
		method, path, _ := strings.Cut(route, " ")
		if !strings.HasPrefix(path, "/downloaders/") {
			continue
		}
		calls++
		record := sent.ID
		if strings.HasPrefix(path, clientsPath) {
			record = s.clients["sabnzbd"]
		}
		path = strings.Replace(path, "{id}", record, 1)
		status, body, err := person.SendText(ctx, method, path, "application/json", access.Calls[route].Body)
		if err != nil || status != http.StatusForbidden || !bytes.Contains(body, []byte(`"code":"forbidden"`)) {
			t.Errorf("%s: %d %s (%v), want 403", route, status, body, err)
		}
		if method == http.MethodGet {
			s.do(ctx, t, http.StatusOK, "only-searching-owner", method, path, nil, nil)
		}
	}
	if after := s.managed(ctx, t); calls < 19 || after != before {
		t.Errorf("after %d calls the records are\n%s\nand were\n%s", calls, after, before)
	}
	s.assertChanges(t, "somebody who may only search", "sabnzbd", id)
	if err := person.Expect(ctx, http.StatusAccepted, "only-searching-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "release"}, nil); err != nil {
		t.Errorf("the same person searches: %v", err)
	}
}

// managed is what the routes of Downloaders change, without what Bloom does by itself.
func (s *downloadSite) managed(ctx context.Context, t *testing.T) string {
	t.Helper()
	var lines []string
	snapshot := s.snapshot(ctx, t)
	for table, columns := range map[string][]string{
		"downloads": {"id", "handled_at", "removal_at", "removed_at"}, "blocked_releases": {"id"}, "download_clients": {"id", "name", "revision"},
	} {
		for _, row := range snapshot[table].Rows {
			line := []string{table}
			for _, column := range columns {
				line = append(line, row[column])
			}
			lines = append(lines, strings.Join(line, " "))
		}
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// checkTrackerSecret: DL-16. A torrent of a private site has the secret of a person in the
// address of its tracker, and qBittorrent sends it back in each list, also in a record that
// Bloom cannot read. assertNoSecret looks for it at the end.
func checkTrackerSecret(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	sent, id := s.atClient(ctx, t, "qbittorrent", true, 1)
	broken := func(yes bool) {
		s.downloadClients.Change(func(job *standin.ClientJob) bool {
			job.Broken = yes && job.Client == "qbittorrent" && job.ID == id
			return true
		})
	}
	s.see(ctx, t, "the torrent is finished", sent, func(now download) bool { return now.Job.State == "finished" })
	s.do(ctx, t, http.StatusOK, "secret-question", http.MethodGet, removal(sent), nil, nil)
	broken(true)
	s.later(ctx, t)
	s.see(ctx, t, "its record is broken", sent, func(now download) bool { return now.Job.Problem == "unreadable" })
	s.do(ctx, t, http.StatusOK, "secret-broken", http.MethodGet, downloadsPath+"/"+sent.ID, nil, nil)
	if status, refused := s.answer(ctx, t, s.api, http.MethodGet, removal(sent), nil); status != http.StatusUnprocessableEntity {
		t.Errorf("a question about a broken record: %d %+v", status, refused)
	}
	broken(false)
	s.later(ctx, t)
	s.see(ctx, t, "its record is good again", sent, func(now download) bool { return now.Job.Problem == "" })
	if !slices.ContainsFunc(s.downloadClients.Jobs("qbittorrent"), func(job standin.ClientJob) bool {
		return job.ID == id && bytes.Contains(job.File, []byte(standin.TrackerKey))
	}) {
		t.Error("qBittorrent did not get the secret, so this shows nothing")
	}
}

// assertNoSecret: DL-16. After every check, no record, log, answer, metric, or trace has a
// secret of a site, a torrent, or a client. Each place has something else that is found.
func (s *downloadSite) assertNoSecret(ctx context.Context, t *testing.T) {
	t.Helper()
	s.keepMetrics(ctx, t, "end", s.bloom)
	if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary)); err != nil { // The stop sends the last traces.
		t.Fatal(err)
	}
	secrets := map[string]string{
		"the key of a tracker": standin.TrackerKey, "the key of a client": standin.ClientKey, "the password of a client": standin.ClientPassword, "the key of a site": standin.IndexerKey,
	}
	places := s.output(ctx, t, s.collector)
	for place, control := range map[string]string{
		"records": "many-torrents", "traces": "outbound POST", "logs": "download.send", "answers": "many-torrents", "metrics": "/downloaders/downloads",
	} {
		content := places[place]
		if !strings.Contains(content, control) {
			t.Errorf("the %s do not have %q, so this shows nothing", place, control)
		}
		for name, secret := range secrets {
			if strings.Contains(content, secret) || strings.Contains(content, hex.EncodeToString([]byte(secret))) {
				t.Errorf("the %s have %s", place, name)
			}
		}
		if standin.HasIndexerKey(content) {
			t.Errorf("the %s have the key of a site in another form", place)
		}
	}
	t.Logf("%d places have none of %d secrets", len(places), len(secrets))
}
