//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// removal is the address of the question and of the answer.
func removal(one download) string { return downloadsPath + "/" + one.ID + "/removal" }

// see waits until the download is as the check wants it.
func (s *downloadSite) see(ctx context.Context, t *testing.T, when string, one download, want func(download) bool) {
	t.Helper()
	s.wait(ctx, t, shortPass, when, func(ctx context.Context) error {
		now, err := s.inPhase(ctx, one.ID, "following")
		if err == nil && !want(now) {
			err = fmt.Errorf("it is %+v", now)
		}
		return err
	})
}

// atClient sends a release, waits for its job, and returns the ID there.
func (s *downloadSite) atClient(ctx context.Context, t *testing.T, kind string, finished bool, jobs int) (one download, id string) {
	t.Helper()
	one = s.send(ctx, t, kind, jobs)
	s.until(ctx, t, kind+" has it", one.ID, "following")
	s.downloadClients.Change(func(job *standin.ClientJob) bool {
		if job.Client == kind && (job.Name == one.Release.Name || strings.HasPrefix(job.Name, one.Release.Name+" ")) {
			job.Finished, id = finished, job.ID
		}
		return true
	})
	if id == "" {
		t.Fatalf("%s has no job of %s", kind, one.Release.Name)
	}
	return one, id
}

func (s *downloadSite) assertChanges(t *testing.T, when, kind, id string, want ...string) {
	t.Helper()
	got := s.downloadClients.Changes(kind, id)
	for index := range want {
		want[index] = kind + " " + want[index] + " " + id
	}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("%s: %s got %q, want %q", when, kind, got, want)
	}
}

// checkRemovedOnce: DL-12 and DL-13. Bloom asks first, calls once, and the files stay for a person.
func checkRemovedOnce(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for _, one := range []struct {
		kind, call, folder string
		finished           bool
	}{
		{"sabnzbd", "queue delete", "/downloads/incomplete", false},
		{"sabnzbd", "history delete", "/downloads/", true},
		{"nzbget", "HistoryFinalDelete", "/downloads/", true},
		{"qbittorrent", "delete", "/downloads/", false},
		{"qbittorrent", "delete", "/downloads/", true},
	} {
		sent, id := s.atClient(ctx, t, one.kind, one.finished, 0)
		others := len(s.downloadClients.Jobs(one.kind))
		var plan struct {
			Way, Folder string
			Seeding     struct {
				AskedMinutes int     `json:"asked_minutes"`
				AskedRatio   float64 `json:"asked_ratio"`
				Minutes      int
				Ratio        float64
			}
		}
		s.do(ctx, t, http.StatusOK, "removal-question", http.MethodGet, removal(sent), nil, &plan)
		if plan.Way != "keep_files" || !strings.HasPrefix(plan.Folder, one.folder) {
			t.Errorf("%s: the question says %+v", one.kind, plan)
		}
		if got, want := fmt.Sprint(plan.Seeding), map[bool]string{true: "{4320 1 1860 0.42}", false: "{0 0 0 0}"}[one.kind == "qbittorrent"]; got != want {
			t.Errorf("%s: the site asks for, and the torrent has, %s, want %s", one.kind, got, want)
		}
		s.do(ctx, t, http.StatusUnprocessableEntity, "removal-without-a-way", http.MethodPost, removal(sent), object{}, nil)
		s.do(ctx, t, http.StatusConflict, "removal-in-another-way", http.MethodPost, removal(sent), object{"way": "pause"}, nil)
		s.assertChanges(t, "before the answer", one.kind, id)
		// Somebody else clicks while the client works.
		second := make(chan error, 1)
		s.downloadClients.Taken(one.kind, func() {
			second <- s.api.Expect(ctx, http.StatusConflict, "removal-second", http.MethodPost, removal(sent), object{"way": "keep_files"}, nil)
		})
		var now download
		s.do(ctx, t, http.StatusOK, "removal", http.MethodPost, removal(sent), object{"way": "keep_files"}, &now)
		if err := <-second; err != nil {
			t.Errorf("%s: the second click: %v", one.kind, err)
		}
		if now.RemovedAt == nil || len(s.downloadClients.Jobs(one.kind)) != others-1 {
			t.Errorf("%s: it is %+v, and the client had %d jobs and has %d", one.kind, now, others, len(s.downloadClients.Jobs(one.kind)))
		}
		s.assertChanges(t, "removed", one.kind, id, one.call)
		s.later(ctx, t)
		time.Sleep(3 * time.Second)
		s.see(ctx, t, "after a look without it", sent, func(now download) bool { return now.RemovedAt != nil && now.MissingSince == nil })
		s.do(ctx, t, http.StatusOK, "handled", http.MethodPost, downloadsPath+"/"+sent.ID+"/handled", nil, nil)
	}
	sent, id := s.atClient(ctx, t, "nzbget", false, 1)
	s.do(ctx, t, http.StatusConflict, "removal-with-its-folder", http.MethodPost, removal(sent), object{"way": "keep_files"}, nil)
	var now download
	s.do(ctx, t, http.StatusOK, "removal-pause", http.MethodPost, removal(sent), object{"way": "pause"}, &now)
	if now.HandledHow != "paused" || now.RemovedAt != nil {
		t.Errorf("nzbget: the paused one is %+v", now)
	}
	s.assertChanges(t, "paused", "nzbget", id, "GroupPause")
	s.downloadClients.Change(func(job *standin.ClientJob) bool {
		job.Paused = job.Paused && job.ID != id
		return true
	})
	s.later(ctx, t)
	s.see(ctx, t, "somebody resumed it", sent, func(now download) bool { return now.HandledHow == "" && now.Job.State == "downloading" })
}

// turnOver moves the clock past the turn of a removal, and lets Bloom look again.
func (s *downloadSite) turnOver(ctx context.Context, t *testing.T, one download) {
	t.Helper()
	past := func(ago time.Duration) string {
		return time.Now().UTC().Add(-ago).Format("2006-01-02T15:04:05.000000Z")
	}
	statement := "UPDATE downloads SET removal_at = '" + past(2*time.Minute) + "', removal_until = '" + past(time.Minute) + "' WHERE id = '" + one.ID + "' AND removal_at IS NOT NULL"
	if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil {
		t.Fatal(err)
	}
	s.later(ctx, t)
}

// checkRemovalWithoutAnswer: DL-12. Bloom is killed, or the answer is lost. It never calls twice,
// and the client tells how it went.
func checkRemovalWithoutAnswer(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	keep := object{"way": "keep_files"}
	for _, kind := range clientKinds {
		call := map[string]string{"sabnzbd": "history delete", "nzbget": "HistoryFinalDelete", "qbittorrent": "delete"}[kind]
		sent, id := s.atClient(ctx, t, kind, true, 1)
		kill, started := s.killed(ctx, t)
		s.downloadClients.BeforeList(kind, func() bool {
			if !s.removes(ctx, t, sent.ID) {
				return false
			}
			kill()
			return true
		})
		if err := s.api.Expect(ctx, http.StatusOK, "removal-killed-before", http.MethodPost, removal(sent), keep, nil); err == nil {
			t.Errorf("%s: a killed Bloom answers", kind)
		}
		started()
		s.turnOver(ctx, t, sent)
		s.see(ctx, t, kind+", killed before the call", sent, func(now download) bool { return now.RemovedAt == nil && now.Removal.State == "failed" })
		s.assertChanges(t, "killed before the call", kind, id)

		sent, id = s.atClient(ctx, t, kind, true, 0)
		kill, started = s.killed(ctx, t)
		s.downloadClients.Taken(kind, kill)
		if err := s.api.Expect(ctx, http.StatusOK, "removal-killed-after", http.MethodPost, removal(sent), keep, nil); err == nil {
			t.Errorf("%s: a killed Bloom answers", kind)
		}
		started()
		s.later(ctx, t)
		s.see(ctx, t, kind+", killed after the call", sent, func(now download) bool { return now.RemovedAt != nil })
		s.assertChanges(t, "killed after the call", kind, id, call)

		for _, fault := range []struct {
			name standin.AddFault
			jobs int
		}{{standin.AddCut, 0}, {standin.AddProxyAccepted, 0}, {standin.AddProxyRefused, 1}} {
			sent, id := s.atClient(ctx, t, kind, true, fault.jobs)
			s.downloadClients.ChangeFault(kind, fault.name)
			var now download
			s.do(ctx, t, http.StatusOK, "removal-unclear", http.MethodPost, removal(sent), keep, &now)
			s.downloadClients.ChangeFault(kind, "")
			if now.RemovedAt != nil || now.Removal.State != "running" {
				t.Errorf("%s: %s: at once it is %+v", kind, fault.name, now)
			}
			if fault.jobs == 1 {
				s.turnOver(ctx, t, sent)
			}
			s.see(ctx, t, kind+": "+string(fault.name), sent, func(now download) bool {
				return (now.RemovedAt != nil) == (fault.jobs == 0) && (now.Removal.State == "failed") == (fault.jobs == 1)
			})
			s.assertChanges(t, string(fault.name), kind, id, call)
		}
	}
}

// removes reads the database, so that a check can look while Bloom waits for a stand-in.
func (s *downloadSite) removes(ctx context.Context, t *testing.T, id string) bool {
	t.Helper()
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	var count int
	if err := pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM downloads WHERE id = '"+id+"' AND removal_at IS NOT NULL").Scan(&count); err != nil {
		t.Error(err)
	}
	return count == 1
}
