//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// The movies of TestTitleDownloads by their TMDB number. Radarr has each without a download.
const (
	retriedFilm, otherClientFilm = 9101, 9102 // at SABnzbd, and at NZBGet
	waitingAtClientFilm          = 9103       // at qBittorrent, which is away
	notLoadedFilm                = 9104
	abandonedFilm                = 9105 // at NZBGet, which somebody removes while it runs
)

// titleSite has downloads for requested movies, and a person for each view of them.
type titleSite struct {
	*downloadSite

	approver, stranger *harness.Client // requests.approve alone, and a member without a request
	sent               map[int]download
	retry              string // the ID of the second attempt
}

// TestTitleDownloads is the proof for OP-1 and OP-2 of spec 0006 with the downloads that Bloom
// sends itself: the page of a title says what became of them, and which client failed.
func TestTitleDownloads(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	checks := []struct {
		name string
		run  func(context.Context, *testing.T, *titleSite)
	}{
		{"loads-itself", checkLoadsItself},
		{"failed-and-retried", checkFailedDownload},
		{"who-sees-what", checkWhoSeesDownloads},
		{"files-deleted", checkDeletedFiles},
		{"a-month-later", checkDownloadsLater},
		{"client-removed-and-module-off", checkDownloadsWithoutClient},
	}
	ctx := expect(t, len(checks)*len(strings.Split(*engines, ",")), 8*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := &titleSite{downloadSite: newDownloadSite(ctx, t, engine, "title-downloads"), sent: map[int]download{}}
			s.approver = s.person(ctx, t, "approver", "requests.approve")
			s.stranger = s.person(ctx, t, "stranger", "requests.read.own")
			for _, check := range checks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

// sendFor searches from the page of a movie, and sends a result to a client.
func (s *titleSite) sendFor(ctx context.Context, t *testing.T, film int, kind string) {
	t.Helper()
	site, number := "many-nzb", film%100
	if kind == "qbittorrent" {
		site = "many-torrents"
	}
	query := object{"kind": "movie", "text": fmt.Sprint("Title ", film), "year": 2020, "tmdb_id": strconv.Itoa(film)}
	release := s.foundFor(ctx, t, query, site, fmt.Sprint("Release ", number))
	var sent download
	s.do(ctx, t, http.StatusCreated, "title-send", http.MethodPost, downloadsPath, object{"release_id": release.ID, "client_id": s.clients[kind]}, &sent)
	s.sent[film] = sent
}

func (s *titleSite) page(ctx context.Context, t *testing.T, person *harness.Client, film int) string {
	t.Helper()
	document, _, err := s.browse(ctx, t, person.Cookie(), fmt.Sprintf("/requests/movies/%d/steps", film), "--dump-dom")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(visibleText(document), "\n")
}

// shows checks that the lines are on the page in this order.
func shows(t *testing.T, who, page string, lines ...string) {
	t.Helper()
	rest := page
	for _, line := range lines {
		_, after, found := strings.Cut(rest, line)
		if !found {
			t.Errorf("the page for %s has no %q in its place: %q", who, line, page)
			return
		}
		rest = after
	}
}

// hides checks that nothing of this is in a text. The same search finds each of them in known,
// so none is missing because of a wrong name.
func hides(t *testing.T, who, text, known string, names ...string) {
	t.Helper()
	for _, name := range names {
		if !strings.Contains(known, name) {
			t.Errorf("the control for %s has no %q, so its absence proves nothing", who, name)
		}
		if strings.Contains(text, name) {
			t.Errorf("%s sees %q: %s", who, name, text)
		}
	}
}

// checked returns when Bloom last looked for each request.
func (s *titleSite) checked(ctx context.Context, t *testing.T) map[string]string {
	t.Helper()
	times := map[string]string{}
	for _, row := range s.snapshot(ctx, t)["requests"].Rows {
		times[text(row["id"])] = text(row["last_availability_check_at"])
	}
	return times
}

// checkLoadsItself: Radarr has no download for these movies, and only the one that Bloom does not
// load itself says so.
func checkLoadsItself(ctx context.Context, t *testing.T, s *titleSite) {
	t.Helper()
	s.downloadClients.Away("qbittorrent", true)
	requests := map[int]string{}
	for film, kind := range map[int]string{retriedFilm: "sabnzbd", otherClientFilm: "nzbget", waitingAtClientFilm: "qbittorrent", abandonedFilm: "nzbget", notLoadedFilm: ""} {
		requests[film] = s.ask(ctx, t, "movie", film)
		if kind != "" {
			s.sendFor(ctx, t, film, kind)
		}
	}
	for _, id := range requests {
		s.approve(ctx, t, id)
	}
	s.wait(ctx, t, 2*minutePass, "the movie without any download says so", func(ctx context.Context) error {
		if got := s.trail(ctx, t, s.api, notLoadedFilm); !strings.Contains(got, "no_download") {
			return errors.New(got)
		}
		return nil
	})
	before := s.checked(ctx, t)
	s.wait(ctx, t, 2*minutePass, "Bloom checks all of them again", func(ctx context.Context) error {
		now := s.checked(ctx, t)
		for film, id := range requests {
			if now[id] <= before[id] {
				return fmt.Errorf("the last check of %d was %q", film, now[id])
			}
		}
		return nil
	})
	for _, film := range []int{retriedFilm, otherClientFilm, waitingAtClientFilm, abandonedFilm} {
		if got := s.trail(ctx, t, s.api, film); got != "requested, approved, sent at radarr" {
			t.Errorf("Bloom loads %d itself, and its trail is %q", film, got)
		}
	}
	shows(t, "the owner", s.page(ctx, t, s.api, retriedFilm), "Sent to radarr", "Release chosen", "Sent to sabnzbd", "In progress at sabnzbd", "Last seen")
	shows(t, "the owner", s.page(ctx, t, s.api, waitingAtClientFilm), "Waits to be sent", "qbittorrent: It did not answer.")
}

// endJobs lets the client end the jobs of a release.
func (s *titleSite) endJobs(kind string, film int, end func(*standin.ClientJob)) {
	name := fmt.Sprint("Release ", film%100)
	s.downloadClients.Change(func(job *standin.ClientJob) bool {
		if job.Client == kind && (job.Name == name || strings.HasPrefix(job.Name, name+" ")) && job.Failure == "" {
			end(job)
		}
		return true
	})
}

func (s *titleSite) untilJob(ctx context.Context, t *testing.T, id, state string) {
	t.Helper()
	s.wait(ctx, t, shortPass, id+" is "+state, func(ctx context.Context) error {
		s.later(ctx, t)
		now, err := s.inPhase(ctx, id, "following")
		if err == nil && now.Job.State != state {
			err = fmt.Errorf("it is %+v", now)
		}
		return err
	})
}

// checkFailedDownload: two clients fail at the same time, and each movie names its own. A retry
// is one chain with the first attempt.
func checkFailedDownload(ctx context.Context, t *testing.T, s *titleSite) {
	t.Helper()
	fail := func(job *standin.ClientJob) { job.Failure = "Aborted, cannot be completed" }
	for film, kind := range map[int]string{retriedFilm: "sabnzbd", otherClientFilm: "nzbget"} {
		s.until(ctx, t, kind+" has it", s.sent[film].ID, "following")
		s.endJobs(kind, film, fail)
		s.untilJob(ctx, t, s.sent[film].ID, "failed")
	}
	failed, other := s.page(ctx, t, s.api, retriedFilm), s.page(ctx, t, s.api, otherClientFilm)
	shows(t, "the owner", failed, "Release chosen", "Sent to sabnzbd", "Failed at sabnzbd")
	shows(t, "the owner", other, "Release chosen", "Sent to nzbget", "Failed at nzbget")
	hides(t, "the page of the other movie", failed, other, "nzbget")
	hides(t, "the page of the other movie", other, failed, "sabnzbd")

	s.untilRetry(ctx, t, "sabnzbd", s.sent[retriedFilm].ID, "possible")
	var next download
	s.do(ctx, t, http.StatusCreated, "title-retry", http.MethodPost, downloadsPath+"/"+s.sent[retriedFilm].ID+"/retry", nil, &next)
	s.retry = next.ID
	s.until(ctx, t, "SABnzbd has the retry", s.retry, "following")
	s.endJobs("sabnzbd", retriedFilm, func(job *standin.ClientJob) { job.Finished = true })
	s.untilJob(ctx, t, s.retry, "finished")
	shows(t, "the owner", s.page(ctx, t, s.api, retriedFilm), retriedSteps...)
	if chains := s.downloadsOf(ctx, t, s.api, retriedFilm); len(chains) != 1 {
		t.Errorf("the retry is not one chain with the first attempt: %+v", chains)
	}
}

// retriedSteps are on the page of retriedFilm for who knows the clients.
var retriedSteps = []string{
	"Release chosen", "Sent to sabnzbd", "Failed at sabnzbd", "Sent once more", "Release chosen", "Sent to sabnzbd", "Finished at sabnzbd",
}

type titleDownload struct{ ID, Release, Folder string }

func (s *titleSite) downloadsOf(ctx context.Context, t *testing.T, person *harness.Client, film int) []titleDownload {
	t.Helper()
	var answer struct{ Downloads []titleDownload }
	if err := json.Unmarshal([]byte(s.rawTrail(ctx, t, person, film, http.StatusOK)), &answer); err != nil {
		t.Fatal(err)
	}
	return answer.Downloads
}

func (s *titleSite) rawTrail(ctx context.Context, t *testing.T, person *harness.Client, film, want int) string {
	t.Helper()
	status, body, err := person.Send(ctx, http.MethodGet, fmt.Sprintf("/titles/movie/tmdb/%d/trail", film), nil)
	if err != nil || status != want {
		t.Fatalf("the trail of %d answered %d (%v), want %d", film, status, err, want)
	}
	return string(body)
}

// checkWhoSeesDownloads is OP-2: each name is in the answer for the owner, and is searched for in
// the whole answer and the whole page of the others.
func checkWhoSeesDownloads(ctx context.Context, t *testing.T, s *titleSite) {
	t.Helper()
	owner := s.rawTrail(ctx, t, s.api, retriedFilm, http.StatusOK)
	chain := s.downloadsOf(ctx, t, s.api, retriedFilm)[0]
	if chain.ID != s.retry || chain.Release == "" || chain.Folder == "" {
		t.Fatalf("the owner gets %+v, want the ID, the release and the folder", chain)
	}
	ofDownload := []string{chain.ID, chain.Release, chain.Folder}
	ofPeopleAndClients := []string{"sabnzbd", s.clients["sabnzbd"], "radarr", `"member"`}
	hides(t, "an approver", s.rawTrail(ctx, t, s.approver, retriedFilm, http.StatusOK), owner, ofDownload...)
	hides(t, "a member", s.rawTrail(ctx, t, s.member, retriedFilm, http.StatusOK), owner, slices.Concat(ofDownload, ofPeopleAndClients)...)
	hides(t, "another member", s.rawTrail(ctx, t, s.stranger, retriedFilm, http.StatusNotFound), owner, slices.Concat(ofDownload, ofPeopleAndClients)...)

	ownerPage := s.page(ctx, t, s.api, retriedFilm)
	approverPage, memberPage := s.page(ctx, t, s.approver, retriedFilm), s.page(ctx, t, s.member, retriedFilm)
	shows(t, "an approver", approverPage, retriedSteps...)
	hides(t, "an approver", approverPage, ownerPage, chain.Release, chain.Folder, "Open Downloads")
	shows(t, "a member", memberPage, "Release chosen", "Sent to the download client", "Failed at the download client", "Sent once more", "Finished at the download client")
	hides(t, "a member", memberPage, ownerPage, chain.Release, chain.Folder, "Open Downloads", "sabnzbd", "radarr")
	hides(t, "another member", s.page(ctx, t, s.stranger, retriedFilm), ownerPage, chain.Release, chain.Folder, "sabnzbd", "Release chosen")
	s.screenshots(ctx, t, "title-downloads", fmt.Sprintf("/requests/movies/%d/steps", retriedFilm), s.api)
}

// checkDeletedFiles: a person removes a torrent with its files. The folder is empty then, so the
// page does not name it any more.
func checkDeletedFiles(ctx context.Context, t *testing.T, s *titleSite) {
	t.Helper()
	sent := s.sent[waitingAtClientFilm]
	s.downloadClients.Away("qbittorrent", false)
	s.later(ctx, t)
	s.until(ctx, t, "qBittorrent has it", sent.ID, "following")
	s.downloadClients.Change(func(job *standin.ClientJob) bool {
		job.Finished = job.Finished || job.Client == "qbittorrent"
		return true
	})
	s.untilJob(ctx, t, sent.ID, "finished")
	folder := s.downloadsOf(ctx, t, s.api, waitingAtClientFilm)[0].Folder
	if folder == "" {
		t.Fatal("the finished torrent has no folder, so its absence proves nothing")
	}
	before := s.page(ctx, t, s.api, waitingAtClientFilm)
	s.do(ctx, t, http.StatusOK, "title-deletion", http.MethodPost, removal(sent), s.deletion(ctx, t, sent), nil)
	page := s.page(ctx, t, s.api, waitingAtClientFilm)
	shows(t, "the owner", page, "Finished at qbittorrent", "Removed from qbittorrent with its files")
	hides(t, "the owner", page, before, folder)
	if strings.Contains(page, "Handled") {
		t.Errorf("the removal is there twice: %q", page)
	}
	if got := s.rawTrail(ctx, t, s.member, waitingAtClientFilm, http.StatusOK); !strings.Contains(got, `"download_removed"`) || strings.Contains(got, "with_files") {
		t.Errorf("a member gets %s", got)
	}
}

// checkDownloadsLater: OP-1. 31 days later each step still has its time.
func checkDownloadsLater(ctx context.Context, t *testing.T, s *titleSite) {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	s.monthEarlier(ctx, t, map[string][]string{
		"requests": {"created_at", "decided_at", "updated_at"}, "trail_steps": {"occurred_at", "last_seen_at"},
		"downloads": {"created_at", "intent_at", "looked_at", "updated_at", "ended_at", "handled_at"},
	})
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	page := s.page(ctx, t, s.api, retriedFilm)
	shows(t, "the owner a month later", page, retriedSteps...)
	day := time.Now().AddDate(0, 0, -31).Format("Jan 2, 2006")
	// The request above can get another step when Bloom looks for the movie meanwhile.
	_, steps, _ := strings.Cut(page, "\nDownload\n")
	if dated := strings.Count(steps, "\n"+day); dated != len(retriedSteps) {
		t.Errorf("%d steps of the download are from %s, want all %d: %q", dated, day, len(retriedSteps), page)
	}
}

// checkDownloadsWithoutClient: the page says what it knows after somebody removed the client, and
// while the module is off.
func checkDownloadsWithoutClient(ctx context.Context, t *testing.T, s *titleSite) {
	t.Helper()
	s.do(ctx, t, http.StatusNoContent, "title-client-removed", http.MethodDelete, clientsPath+"/"+s.clients["sabnzbd"], nil, nil)
	shows(t, "the owner without the client", s.page(ctx, t, s.api, retriedFilm), retriedSteps...)
	// Bloom learns nothing more about a job whose client is gone, so Radarr counts again.
	if got := s.trail(ctx, t, s.api, abandonedFilm); got != "requested, approved, sent at radarr" {
		t.Errorf("while NZBGet has the movie, its trail is %q", got)
	}
	s.do(ctx, t, http.StatusNoContent, "title-running-client-removed", http.MethodDelete, clientsPath+"/"+s.clients["nzbget"], nil, nil)
	// Bloom asks Radarr about one movie once an hour. A new start forgets when that was.
	if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	s.wait(ctx, t, 2*minutePass, "the movie of the removed client has no download", func(ctx context.Context) error {
		if got := s.trail(ctx, t, s.api, abandonedFilm); !strings.Contains(got, "no_download at radarr") {
			return errors.New(got)
		}
		return nil
	})
	shows(t, "the owner without the client", s.page(ctx, t, s.api, abandonedFilm), "No download at radarr", "Sent to nzbget")
	s.switchModule(ctx, t, "downloaders", false)
	shows(t, "the owner without the module", s.page(ctx, t, s.api, retriedFilm), retriedSteps...)
	shows(t, "the owner without the module", s.page(ctx, t, s.api, otherClientFilm), "Sent to nzbget", "Failed at nzbget")
}
