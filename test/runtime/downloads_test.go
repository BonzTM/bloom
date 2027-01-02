//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

const downloadsPath = "/downloaders/downloads"

// clientKinds are all three. Each check of a lost answer runs for each of them, because each
// one answers in its own way.
var clientKinds = []string{"sabnzbd", "nzbget", "qbittorrent"}

type downloadCheck struct {
	name string
	run  func(context.Context, *testing.T, *downloadSite)
}

// downloadChecks has one installation for each list, and its checks run one after the other
// (spec 0005, number 3). The lists run side by side, because their checks mostly wait for a clock.
var downloadChecks = map[string][]downloadCheck{
	"send": {
		{"send-and-double-click", checkSendOnce},
		{"killed-before-the-intent", checkKilledBeforeIntent},
		{"killed-before-the-call", checkKilledBeforeCall},
		{"killed-after-the-client-accepted", checkKilledAfterAccept},
		{"the-answer-is-lost", checkLostAnswers},
		{"two-processes", checkTwoSenders},
		{"stop-during-a-send", checkStopDuringDownload},
		{"send-again-and-give-up", checkSendAgain},
		{"retry", checkRetry},
		{"block", checkBlock},
		{"jobs-of-others", checkJobsOfOthers},
		{"client-away", checkSendsWhileAway},
		{"module-off", checkDownloadsModuleOff},
		{"used-id", checkUsedID},
	},
	"follow": {
		{"stalled-and-missing", checkStalledAndMissing},
		{"left-and-handled", checkLeftAndHandled},
		{"removed-once", checkRemovedOnce},
		{"removal-unclear", checkRemovalWithoutAnswer},
		{"only-searching", checkOnlySearching},
		{"secret-of-a-torrent", checkTrackerSecret},
		{"largest-file", checkLargestFile}, // Last, because in CI most other checks have ended by then.
	},
}

// lastDownloadCheck ends each list: it counts every job that the checks before it have sent.
var lastDownloadCheck = downloadCheck{"never-sent-twice", checkNothingSentTwice}

// downloadSite has the three clients, and results of a search for each kind.
type downloadSite struct {
	*site

	collector *standin.Collector // of the traces

	clients  map[string]string   // the ID of each kind
	releases map[string][]string // the IDs of results, by protocol
	// wanted is how many jobs each release must have at the end, by kind and name.
	wanted map[string]int
}

func TestDownloads(t *testing.T) {
	t.Parallel()
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	count := 0
	for _, list := range downloadChecks {
		count += len(list) + 1
	}
	databases := strings.Split(*engines, ",")
	ctx := expect(t, count*len(databases), 20*time.Minute)
	for _, engine := range databases {
		for name, list := range downloadChecks {
			t.Run(engine+"-"+name, func(t *testing.T) {
				t.Parallel()
				s := newDownloadSite(ctx, t, engine, "downloads-"+name)
				s.runChecks(ctx, t, append(slices.Clone(list), lastDownloadCheck))
			})
		}
	}
}

func (s *downloadSite) runChecks(ctx context.Context, t *testing.T, checks []downloadCheck) {
	t.Helper()
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			t.Cleanup(func() { record(t, s.evidence) })
			if !s.bloom.Runs() { // The check before ended in the middle.
				if err := s.bloom.Start(ctx, *binary); err != nil {
					t.Fatal(err)
				}
			}
			check.run(ctx, t, s)
		})
	}
}

func newDownloadSite(ctx context.Context, t *testing.T, engine, name string) *downloadSite {
	t.Helper()
	collector, err := standin.NewCollector(ctx, *address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, collector.Close) })
	traces := []string{"BLOOM_OTLP_ENDPOINT=" + strings.TrimPrefix(collector.URL, "http://"), "BLOOM_OTLP_INSECURE=true", "BLOOM_TRACE_SAMPLE_RATIO=1", "BLOOM_LOG_LEVEL=debug"}
	s := &downloadSite{site: newSite(ctx, t, engine, engine+"-"+name, *binary, traces...), collector: collector, clients: map[string]string{}, releases: map[string][]string{}, wanted: map[string]int{}}
	s.switchModule(ctx, t, "indexers", true)
	s.switchModule(ctx, t, "downloaders", true)
	for name, protocol := range map[string]string{"many-nzb": "newznab", "many-torrents": "torznab"} {
		s.do(ctx, t, http.StatusCreated, "download-site-"+name, http.MethodPost, "/indexers/sites", s.newIndexer(name, protocol, "/"+name+"/api", standin.IndexerKey), nil)
	}
	for _, kind := range clientKinds {
		user, credential := standin.ClientUser, standin.ClientPassword
		if kind == "sabnzbd" {
			user, credential = "", standin.ClientKey
		}
		var saved downloadClient
		s.do(ctx, t, http.StatusCreated, "download-client-"+kind, http.MethodPost, clientsPath, s.newClient(kind, kind, user, credential), &saved)
		s.clients[kind] = saved.ID
	}
	s.findReleases(ctx, t, 2*standin.ManyReleases)
	return s
}

type foundRelease struct {
	ID, Title, Protocol string
	SiteName            string `json:"site_name"`
	Blocked             bool
}

// findReleases searches once. Each check takes results that no other one used.
func (s *downloadSite) findReleases(ctx context.Context, t *testing.T, want int) {
	t.Helper()
	found := 0
	s.eachResult(ctx, t, anyRelease, func(one foundRelease) {
		found++
		if strings.HasPrefix(one.Title, "Release ") { // Other sites have releases with one title.
			s.releases[one.Protocol] = append(s.releases[one.Protocol], one.Title+"|"+one.ID)
		}
	})
	if found < want {
		t.Fatalf("the search found %d releases, want %d", found, want)
	}
}

var anyRelease = object{"kind": "text", "text": "release"}

// eachResult searches, and reads every page of the results.
func (s *downloadSite) eachResult(ctx context.Context, t *testing.T, query object, use func(foundRelease)) {
	t.Helper()
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "download-search", http.MethodPost, "/indexers/searches", query, &search)
	s.wait(ctx, t, shortPass, "the search", func(ctx context.Context) error {
		if err := s.api.Expect(ctx, http.StatusOK, "download-search", http.MethodGet, "/indexers/searches/"+search.ID, nil, &search); err != nil || search.Finished {
			return err
		}
		return fmt.Errorf("the search is %+v", search)
	})
	for cursor := ""; ; {
		var page struct {
			Items      []foundRelease
			NextCursor string `json:"next_cursor"`
		}
		s.do(ctx, t, http.StatusOK, "download-results", http.MethodGet, "/indexers/searches/"+search.ID+"/results?page_size=100"+cursor, nil, &page)
		for _, one := range page.Items {
			use(one)
		}
		if page.NextCursor == "" {
			return
		}
		cursor = "&cursor=" + page.NextCursor
	}
}

type download struct {
	ID, Phase, Reason, Replaces string
	Retry                       string
	Blocked                     bool
	Release                     struct{ Name string }
	Job                         struct{ State, Problem string }
	Stalled                     bool
	MissingSince                *time.Time `json:"missing_since"`
	RemovedAt                   *time.Time `json:"removed_at"`
	HandledHow                  string     `json:"handled_how"`
	FilesUnclear                bool       `json:"files_unclear"`
	Removal                     struct{ State string }
}

// next takes a result that nobody used. It returns its ID and its name.
func (s *downloadSite) next(t *testing.T, kind string) (id, name string) {
	t.Helper()
	protocol := "newznab"
	if kind == "qbittorrent" {
		protocol = "torznab"
	}
	if len(s.releases[protocol]) == 0 {
		t.Fatal("the checks need more releases")
	}
	name, id, _ = strings.Cut(s.releases[protocol][0], "|")
	s.releases[protocol] = s.releases[protocol][1:]
	return id, name
}

// send sends a fresh release, which must have this many jobs at the end.
func (s *downloadSite) send(ctx context.Context, t *testing.T, kind string, jobs int) download {
	t.Helper()
	id, name := s.next(t, kind)
	s.wanted[kind+" "+name] = jobs
	var sent download
	s.do(ctx, t, http.StatusCreated, "download-send", http.MethodPost, downloadsPath, object{"release_id": id, "client_id": s.clients[kind]}, &sent)
	return sent
}

func (s *downloadSite) until(ctx context.Context, t *testing.T, when, id, phase string) download {
	t.Helper()
	var now download
	s.wait(ctx, t, shortPass, when, func(ctx context.Context) (err error) {
		now, err = s.inPhase(ctx, id, phase)
		return err
	})
	return now
}

func (s *downloadSite) inPhase(ctx context.Context, id, phase string) (now download, err error) {
	err = s.api.Expect(ctx, http.StatusOK, "download", http.MethodGet, downloadsPath+"/"+id, nil, &now)
	if err == nil && now.Phase != phase {
		err = fmt.Errorf("%s is %s (%s), want %s", now.Release.Name, now.Phase, now.Reason, phase)
	}
	return now, err
}

// phase reads the database, so that a check can look while Bloom waits for a stand-in.
func (s *downloadSite) phase(ctx context.Context, t *testing.T, id string) string {
	t.Helper()
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	var phase string
	if err := pool.QueryRowContext(ctx, "SELECT phase FROM downloads WHERE id = '"+id+"'").Scan(&phase); err != nil {
		t.Error(err)
	}
	return phase
}

// later moves the clock: every turn is over, and every next try is due.
func (s *downloadSite) later(ctx context.Context, t *testing.T) {
	t.Helper()
	for _, statement := range []string{
		"UPDATE downloads SET claim_until = '2027-01-01T00:00:00.000000Z', next_try_at = '2027-01-01T00:00:00.000000Z' WHERE phase IN ('waiting', 'sending')",
		"UPDATE download_clients SET next_look_at = '2027-01-01T00:00:00.000000Z'",
		"UPDATE indexer_sites SET free_at = '2027-01-01T00:00:00.000000Z'", // A killed process can have had its turn.
	} {
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil {
			t.Fatal(err)
		}
	}
}

// jobs counts the jobs of one release at a client.
func (s *downloadSite) jobs(kind, name string) int {
	count := 0
	for _, job := range s.downloadClients.Jobs(kind) {
		title, _, _ := strings.Cut(job.Name, " [bloom-")
		if title == name && job.Mark() != "" {
			count++
		}
	}
	return count
}

func (s *downloadSite) assertJobs(t *testing.T, when, kind, name string, want int) {
	t.Helper()
	if got := s.jobs(kind, name); got != want {
		t.Errorf("%s: %s has %d jobs of %s, want %d", when, kind, got, name, want)
	}
}

// killed returns what a stand-in runs to end Bloom at once, and a wait for the new start.
func (s *downloadSite) killed(ctx context.Context, t *testing.T) (kill, started func()) {
	t.Helper()
	dead := make(chan error, 1)
	kill = func() { dead <- s.bloom.Kill() }
	return kill, func() {
		t.Helper()
		select {
		case err := <-dead:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(shortPass):
			t.Fatal("Bloom never came to the moment of the kill")
		}
		// It can have died during a login to a client, which then stays claimed for 70 seconds. No
		// other process runs, so nobody else has that claim.
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE download_clients SET login_free_at = '2027-01-01T00:00:00.000000Z'"); err != nil {
			t.Fatal(err)
		}
		if err := s.bloom.Start(ctx, *binary); err != nil {
			t.Fatal(err)
		}
	}
}

// checkSendOnce: DL-4. A person clicks twice, and the state shows within 15 seconds.
func checkSendOnce(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for _, kind := range clientKinds {
		id, name := s.next(t, kind)
		s.wanted[kind+" "+name] = 1
		body := object{"release_id": id, "client_id": s.clients[kind]}
		began := time.Now()
		var first, second download
		s.do(ctx, t, http.StatusCreated, "download-send", http.MethodPost, downloadsPath, body, &first)
		s.do(ctx, t, http.StatusOK, "download-send-twice", http.MethodPost, downloadsPath, body, &second)
		if first.ID != second.ID {
			t.Errorf("%s: two clicks made %s and %s", kind, first.ID, second.ID)
		}
		s.wait(ctx, t, shortPass, kind+" shows the state", func(ctx context.Context) error {
			var now download
			err := s.api.Expect(ctx, http.StatusOK, "download", http.MethodGet, downloadsPath+"/"+first.ID, nil, &now)
			if err == nil && now.Job.State != "downloading" {
				err = fmt.Errorf("it is %+v", now)
			}
			return err
		})
		if took := time.Since(began); took > 15*time.Second {
			t.Errorf("%s: the state showed after %s, want 15 seconds", kind, took)
		}
		s.assertJobs(t, "after two clicks", kind, name, 1)
		for _, job := range s.downloadClients.Jobs(kind) {
			if file, err := job.Content(); job.Category != standin.ClientCategory || job.Mark() == "" || len(file) == 0 || err != nil {
				t.Errorf("%s got the job %q in %q with %d bytes, %v", kind, job.Name, job.Category, len(file), err)
			}
		}
	}
	wrong, _ := s.next(t, "qbittorrent")
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, downloadsPath, object{"release_id": wrong, "client_id": s.clients["sabnzbd"]}); status != http.StatusUnprocessableEntity || refused.Code != "validation_failed" {
		t.Errorf("a torrent for SABnzbd: %d %+v", status, refused)
	}
}

// checkLargestFile: the limit of IX-9 in spec 0004 on the way to a client. SABnzbd gets the file
// as it is, and NZBGet inside a longer call.
func checkLargestFile(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	s.do(ctx, t, http.StatusCreated, "download-site-sizes", http.MethodPost, "/indexers/sites", s.newIndexer("Sizes", "newznab", "/files/api", standin.IndexerKey), nil)
	found := map[string]string{}
	s.eachResult(ctx, t, anyRelease, func(one foundRelease) {
		if one.SiteName == "Sizes" {
			found[one.Title] = one.ID
		}
	})
	send := func(kind, title string) string {
		var sent download
		s.do(ctx, t, http.StatusCreated, "download-send", http.MethodPost, downloadsPath, object{"release_id": found[title], "client_id": s.clients[kind]}, &sent)
		return sent.ID
	}
	for _, kind := range []string{"sabnzbd", "nzbget"} {
		s.wanted[kind+" largest"], s.wanted[kind+" large"] = 1, 0
		s.until(ctx, t, kind+" has the largest file", send(kind, "largest"), "following")
		s.assertJobs(t, "after the largest file", kind, "largest", 1)
		for _, job := range s.downloadClients.Jobs(kind) {
			if !strings.HasPrefix(job.Name, "largest ") {
				continue // of a check before this one
			}
			if file, err := job.Content(); err != nil || !bytes.Equal(file, standin.LargestNZB()) {
				t.Errorf("%s got %d bytes of %s, and not the whole file: %v", kind, len(file), job.Name, err)
			}
		}
		if refused := s.until(ctx, t, "a larger file is refused", send(kind, "large"), "failed"); refused.Reason != "site_too_large" {
			t.Errorf("one byte more for %s: %+v", kind, refused)
		}
	}
}

// checkKilledBeforeIntent: DL-5. Bloom has asked for the file, and nothing is stored yet.
func checkKilledBeforeIntent(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for _, kind := range clientKinds {
		kill, started := s.killed(ctx, t)
		s.indexer.Fetched(kill)
		sent := s.send(ctx, t, kind, 1)
		started()
		s.assertJobs(t, "before the end of the turn", kind, sent.Release.Name, 0)
		s.later(ctx, t)
		s.until(ctx, t, kind+" after the restart", sent.ID, "following")
		s.assertJobs(t, "after the restart", kind, sent.Release.Name, 1)
	}
}

// checkKilledBeforeCall: DL-5. The intent is stored, and the client has no job.
func checkKilledBeforeCall(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for _, kind := range clientKinds {
		kill, started := s.killed(ctx, t)
		sending := make(chan string, 1)
		var id string
		s.downloadClients.BeforeAdd(kind, func() bool {
			if id == "" {
				select {
				case id = <-sending:
				default:
					return false
				}
			}
			if s.phase(ctx, t, id) != "sending" {
				return false
			}
			kill()
			return true
		})
		sent := s.send(ctx, t, kind, 0)
		sending <- sent.ID
		started()
		s.later(ctx, t)
		if got := s.until(ctx, t, kind+" after the restart", sent.ID, "uncertain"); got.Reason != "interrupted" {
			t.Errorf("%s: the reason is %q", kind, got.Reason)
		}
		s.assertJobs(t, "after the restart", kind, sent.Release.Name, 0)
	}
}

// checkKilledAfterAccept: DL-5. The client has the job, and Bloom never saw the answer.
func checkKilledAfterAccept(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for _, kind := range clientKinds {
		kill, started := s.killed(ctx, t)
		s.downloadClients.Taken(kind, kill)
		sent := s.send(ctx, t, kind, 1)
		started()
		s.later(ctx, t)
		s.until(ctx, t, kind+" after the restart", sent.ID, "following")
		s.assertJobs(t, "after the restart", kind, sent.Release.Name, 1)
	}
}

// checkLostAnswers: DL-5, with what a network, a proxy, and a client really do.
func checkLostAnswers(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for _, fault := range []struct {
		fault       standin.AddFault
		phase       string
		jobs, after int // after is the number of jobs when the fault is over
	}{
		{standin.AddCut, "following", 1, 1},
		{standin.AddProxyAccepted, "following", 1, 1},
		{standin.AddHiddenAccepted, "uncertain", 1, 1},
		{standin.AddProxyRefused, "uncertain", 0, 0},
		{standin.AddOtherText, "uncertain", 0, 0},
		{standin.AddRefused, "waiting", 0, 1},
		{standin.AddLoginEnded, "waiting", 0, 1},
	} {
		sent := map[string]download{}
		for _, kind := range clientKinds {
			s.downloadClients.Fault(kind, fault.fault)
			sent[kind] = s.send(ctx, t, kind, fault.after)
		}
		for _, kind := range clientKinds {
			what := kind + ": " + string(fault.fault)
			s.wait(ctx, t, shortPass, what, func(context.Context) error {
				for _, call := range s.downloadClients.Calls(http.MethodPost, addPaths[kind]) {
					if strings.Contains(call.Body, sent[kind].Release.Name+" [bloom-") || kind == "qbittorrent" && strings.Contains(call.Body, sent[kind].Release.Name+"\r\n") {
						return nil
					}
				}
				return errors.New("the client got no call")
			})
			s.until(ctx, t, what, sent[kind].ID, fault.phase)
			s.assertJobs(t, what, kind, sent[kind].Release.Name, fault.jobs)
			s.downloadClients.Fault(kind, "")
		}
		s.downloadClients.Change(func(job *standin.ClientJob) bool { job.Hidden = false; return true })
		s.repaired(ctx, t)
		s.later(ctx, t)
		for _, kind := range clientKinds {
			what := kind + " after: " + string(fault.fault)
			if fault.phase == "uncertain" && fault.jobs == 0 {
				s.until(ctx, t, what, sent[kind].ID, "uncertain")
				continue
			}
			s.until(ctx, t, what, sent[kind].ID, "following")
			s.assertJobs(t, what, kind, sent[kind].Release.Name, fault.after)
		}
	}
}

// addPaths are where each client takes a job.
var addPaths = map[string]string{"sabnzbd": "/sabnzbd/api", "nzbget": "/nzbget/jsonrpc", "qbittorrent": "/qbittorrent/api/v2/torrents/add"}

// repaired tests each client, as an operator does after a refused login.
func (s *downloadSite) repaired(ctx context.Context, t *testing.T) {
	t.Helper()
	for _, kind := range clientKinds {
		s.do(ctx, t, http.StatusOK, "download-client-test", http.MethodPost, clientsPath+"/"+s.clients[kind]+"/test", nil, nil)
	}
}

// checkTwoSenders: DL-5. Both look for work at the same time.
func checkTwoSenders(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	second, err := s.bloom.Beside(ctx, s.database)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	defer func() { closeIt(t, second.Stop) }()
	sent := make([]download, 0, 3*len(clientKinds))
	for range 3 {
		for _, kind := range clientKinds {
			sent = append(sent, s.send(ctx, t, kind, 1))
		}
	}
	for _, one := range sent {
		s.until(ctx, t, "two processes", one.ID, "following")
	}
}

// checkStopDuringDownload: an operator restarts Bloom while a client takes its time. An answer
// within some seconds is stored. A later one is lost, and the job is found by its mark. So is
// each one of qBittorrent, because Bloom asks there once more which ID the torrent got, and no
// new call starts after a stop.
func checkStopDuringDownload(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for answers, phase := range map[time.Duration]string{2 * time.Second: "following", 9 * time.Second: "uncertain"} {
		for _, kind := range clientKinds {
			stopped := make(chan error, 1)
			s.downloadClients.Taken(kind, func() {
				go func() {
					began := time.Now()
					err := s.bloom.Stop()
					if took := time.Since(began); took > 10*time.Second {
						err = errors.Join(err, fmt.Errorf("the stop took %s", took))
					}
					stopped <- err
				}()
				time.Sleep(answers)
			})
			sent := s.send(ctx, t, kind, 1)
			select {
			case err := <-stopped:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(shortPass):
				t.Fatal("Bloom did not stop")
			}
			want := phase
			if kind == "qbittorrent" {
				want = "uncertain"
			}
			if got := s.phase(ctx, t, sent.ID); got != want {
				t.Errorf("%s answers after %s: the download is %s after the stop, want %s", kind, answers, got, want)
			}
			if err := s.bloom.Start(ctx, *binary); err != nil {
				t.Fatal(err)
			}
			s.later(ctx, t)
			s.until(ctx, t, kind+" after the stop", sent.ID, "following")
			s.assertJobs(t, "after the stop", kind, sent.Release.Name, 1)
		}
	}
}

// checkSendAgain: DL-6. Somebody cleared the history, so the job of an uncertain download is
// gone. Only a person makes a second one.
func checkSendAgain(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for _, kind := range clientKinds {
		s.downloadClients.Fault(kind, standin.AddHiddenAccepted)
		sent := s.send(ctx, t, kind, 1)
		s.until(ctx, t, kind+" has no answer", sent.ID, "uncertain")
		s.downloadClients.Fault(kind, "")
		s.downloadClients.Change(func(job *standin.ClientJob) bool { return !job.Hidden })
		if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary)); err != nil {
			t.Fatal(err)
		}
		s.later(ctx, t)
		time.Sleep(5 * time.Second) // Two passes, and a look.
		s.until(ctx, t, kind+" after a restart", sent.ID, "uncertain")
		s.assertJobs(t, "nobody asked for a second one", kind, sent.Release.Name, 0)
		var again download
		s.do(ctx, t, http.StatusCreated, "download-again", http.MethodPost, downloadsPath+"/"+sent.ID+"/send-again", nil, &again)
		s.until(ctx, t, kind+" is sent again", again.ID, "following")
		if before := s.until(ctx, t, kind+" before", sent.ID, "given_up"); again.Replaces != before.ID {
			t.Errorf("%s: the new one replaces %q", kind, again.Replaces)
		}
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, downloadsPath+"/"+again.ID+"/give-up", nil); status != http.StatusConflict || refused.Code != "download_in_other_phase" {
			t.Errorf("Give up of a job that runs: %d %+v", status, refused)
		}
	}
}

// checkRetry: DL-11. The job fails at each client, and two people retry it at once.
func checkRetry(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	for _, kind := range clientKinds {
		jobs := 2 // the failed one, and the retry
		if kind == "qbittorrent" {
			jobs = 1 // Somebody removes the failed one.
		}
		sent := s.send(ctx, t, kind, jobs)
		s.until(ctx, t, kind+" has it", sent.ID, "following")
		isIt := func(job standin.ClientJob) bool {
			return job.Client == kind && (job.Name == sent.Release.Name || strings.HasPrefix(job.Name, sent.Release.Name+" "))
		}
		s.downloadClients.Change(func(job *standin.ClientJob) bool {
			if isIt(*job) {
				job.Failure = "Duplicate NZB"
			}
			return true
		})
		path := downloadsPath + "/" + sent.ID
		if kind == "qbittorrent" {
			s.untilRetry(ctx, t, kind, sent.ID, "still_at_client")
			if status, refused := s.answer(ctx, t, s.api, http.MethodPost, path+"/retry", nil); status != http.StatusConflict || refused.Code != "download_cannot_be_retried" {
				t.Errorf("a retry while the torrent is there: %d %+v", status, refused)
			}
			s.downloadClients.Change(func(job *standin.ClientJob) bool { return !isIt(*job) })
		}
		s.untilRetry(ctx, t, kind, sent.ID, "possible")
		answers := make(chan int, 2)
		for range cap(answers) {
			go func() {
				status, _, err := s.api.Send(ctx, http.MethodPost, path+"/retry", nil)
				if err != nil {
					t.Error(err)
				}
				answers <- status
			}()
		}
		if one, two := <-answers, <-answers; one+two != http.StatusCreated+http.StatusConflict {
			t.Errorf("%s: two retries at once got %d and %d", kind, one, two)
		}
		var page struct{ Items []download }
		s.do(ctx, t, http.StatusOK, "retried", http.MethodGet, downloadsPath+"?page_size=100", nil, &page)
		next := slices.IndexFunc(page.Items, func(one download) bool { return one.Replaces == sent.ID })
		if next < 0 || page.Items[next].Release.Name != sent.Release.Name {
			t.Fatalf("%s: no new download of %s", kind, sent.Release.Name)
		}
		s.until(ctx, t, kind+" has the retry", page.Items[next].ID, "following")
		if old := s.until(ctx, t, kind+", the old one", sent.ID, "following"); old.HandledHow != "retried" || old.Retry != "" {
			t.Errorf("%s: the old one is %+v", kind, old)
		}
		s.assertJobs(t, "after the retry", kind, sent.Release.Name, jobs)
	}
}

func (s *downloadSite) untilRetry(ctx context.Context, t *testing.T, kind, id, want string) {
	t.Helper()
	s.wait(ctx, t, shortPass, kind+": retry is "+want, func(ctx context.Context) error {
		s.later(ctx, t)
		var now download
		err := s.api.Expect(ctx, http.StatusOK, "download", http.MethodGet, downloadsPath+"/"+id, nil, &now)
		if err == nil && now.Retry != want {
			err = fmt.Errorf("it is %+v", now)
		}
		return err
	})
}

const blockedPath = "/downloaders/blocked"

type blockedRelease struct{ ID, Name string }

// leaveBlocked blocks the release of a download, for the upgrade.
func (s *site) leaveBlocked(ctx context.Context, t *testing.T) {
	t.Helper()
	var page struct{ Items []download }
	s.do(ctx, t, http.StatusOK, "left-downloads", http.MethodGet, downloadsPath, nil, &page)
	if len(page.Items) == 0 {
		t.Fatal("there is no download whose release can be blocked")
	}
	s.do(ctx, t, http.StatusCreated, "left-blocked", http.MethodPost, downloadsPath+"/"+page.Items[0].ID+"/block", nil, nil)
}

// found searches again, and returns the result of one site with this title.
func (s *downloadSite) found(ctx context.Context, t *testing.T, site, title string) foundRelease {
	t.Helper()
	return s.foundFor(ctx, t, anyRelease, site, title)
}

func (s *downloadSite) foundFor(ctx context.Context, t *testing.T, query object, site, title string) foundRelease {
	t.Helper()
	var match foundRelease
	s.eachResult(ctx, t, query, func(one foundRelease) {
		if one.SiteName == site && one.Title == title {
			match = one
		}
	})
	if match.ID == "" {
		t.Fatalf("no result %s of %s", title, site)
	}
	return match
}

// checkBlock: DL-11. The job of one release fails at each client, and somebody blocks it.
func checkBlock(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	// The same torrents, at another site.
	s.do(ctx, t, http.StatusCreated, "other-torrents", http.MethodPost, "/indexers/sites", s.newIndexer("other-torrents", "torznab", "/many-torrents/api", standin.IndexerKey), nil)
	for _, kind := range clientKinds {
		site := "many-nzb"
		if kind == "qbittorrent" {
			site = "many-torrents"
		}
		sent := s.send(ctx, t, kind, 2) // the failed job, and the one after Unblock
		name := sent.Release.Name
		s.until(ctx, t, kind+" has it", sent.ID, "following")
		isIt := func(job standin.ClientJob) bool {
			return job.Client == kind && (job.Name == name || strings.HasPrefix(job.Name, name+" "))
		}
		s.downloadClients.Change(func(job *standin.ClientJob) bool {
			if isIt(*job) {
				job.Failure = "It is fake"
			}
			return true
		})
		want := "possible"
		if kind == "qbittorrent" {
			want = "still_at_client"
		}
		s.untilRetry(ctx, t, kind, sent.ID, want)
		var blocked blockedRelease
		s.do(ctx, t, http.StatusCreated, "block", http.MethodPost, downloadsPath+"/"+sent.ID+"/block", nil, &blocked)
		if now := s.until(ctx, t, kind+", blocked", sent.ID, "following"); now.HandledHow != "blocked" || !now.Blocked {
			t.Errorf("%s: the failed one is %+v", kind, now)
		}
		result := s.found(ctx, t, site, name)
		if !result.Blocked {
			t.Errorf("%s: a new search does not mark %s", kind, name)
		}
		refused := func(code, path string, input any) {
			t.Helper()
			if status, answer := s.answer(ctx, t, s.api, http.MethodPost, path, input); status != http.StatusConflict || answer.Code != code {
				t.Errorf("%s: %s = %d %+v, want %s", kind, path, status, answer, code)
			}
		}
		refused("release_blocked", downloadsPath, object{"release_id": result.ID, "client_id": s.clients[kind]})
		refused("download_in_other_phase", downloadsPath+"/"+sent.ID+"/retry", nil) // The block has handled it.
		if kind == "qbittorrent" {
			s.downloadClients.Change(func(job *standin.ClientJob) bool { return !isIt(*job) })
			s.wanted[kind+" "+name] = 1
			other := s.found(ctx, t, "other-torrents", name)
			if other.Blocked {
				t.Errorf("the torrent of the other site is marked before Bloom had its file")
			}
			var elsewhere download
			s.do(ctx, t, http.StatusCreated, "download-elsewhere", http.MethodPost, downloadsPath, object{"release_id": other.ID, "client_id": s.clients[kind]}, &elsewhere)
			if now := s.until(ctx, t, "the same torrent from another site", elsewhere.ID, "failed"); now.Reason != "release_blocked" || now.Retry != "blocked" {
				t.Errorf("the same torrent from another site is %+v", now)
			}
			s.assertJobs(t, "blocked at every site", kind, name, 0)
		} else {
			s.assertJobs(t, "blocked", kind, name, 1)
		}
		s.until(ctx, t, kind+" still takes another one", s.send(ctx, t, kind, 1).ID, "following")
		s.do(ctx, t, http.StatusNoContent, "unblock", http.MethodDelete, blockedPath+"/"+blocked.ID, nil, nil)
		var again download
		s.do(ctx, t, http.StatusCreated, "download-unblocked", http.MethodPost, downloadsPath, object{"release_id": result.ID, "client_id": s.clients[kind]}, &again)
		s.until(ctx, t, kind+" has it after Unblock", again.ID, "following")
	}
}

// checkJobsOfOthers: DL-7. Others use the same category. One of them has added a torrent just
// before Bloom. And qBittorrent can merge the trackers of both.
func checkJobsOfOthers(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	id, name := s.next(t, "qbittorrent")
	hashes, err := downloader.TorrentHashes(core.DownloadAddition{File: standin.TorrentOf(strings.TrimPrefix(name, "Release "))})
	if err != nil {
		t.Fatal(err)
	}
	others := []standin.ClientJob{
		{Client: "sabnzbd", ID: "other", Name: "Of somebody else", Category: standin.ClientCategory},
		{Client: "nzbget", ID: "1", Name: "Of somebody else", Category: standin.ClientCategory},
		{Client: "qbittorrent", ID: hashes.Two, Name: name, Tags: "private", Category: standin.ClientCategory},
	}
	for _, job := range others {
		s.downloadClients.Put(job)
	}
	var sent download
	s.do(ctx, t, http.StatusCreated, "download-send", http.MethodPost, downloadsPath, object{"release_id": id, "client_id": s.clients["qbittorrent"]}, &sent)
	if got := s.until(ctx, t, "the torrent is there", sent.ID, "failed"); got.Reason != "already_there" {
		t.Errorf("the reason is %q", got.Reason)
	}
	s.downloadClients.Merges(true)
	adds := len(s.downloadClients.Calls(http.MethodPost, addPaths["qbittorrent"]))
	merged := s.send(ctx, t, "qbittorrent", 1)
	s.wait(ctx, t, shortPass, "qBittorrent merges trackers", func(ctx context.Context) error {
		var now download
		err := s.api.Expect(ctx, http.StatusOK, "download", http.MethodGet, downloadsPath+"/"+merged.ID, nil, &now)
		if err == nil && now.Reason != "merges_trackers" {
			err = fmt.Errorf("it is %+v", now)
		}
		return err
	})
	if got := len(s.downloadClients.Calls(http.MethodPost, addPaths["qbittorrent"])); got != adds {
		t.Errorf("qBittorrent got %d additions while it merges trackers", got-adds)
	}
	s.downloadClients.Merges(false)
	s.later(ctx, t)
	s.until(ctx, t, "without merging", merged.ID, "following")
	for _, want := range others {
		if !slices.ContainsFunc(s.downloadClients.Jobs(want.Client), func(job standin.ClientJob) bool {
			return job.ID == want.ID && job.Name == want.Name && job.Tags == want.Tags
		}) {
			t.Errorf("%s: the job of somebody else changed", want.Client)
		}
	}
}

// checkSendsWhileAway: DL-9. The 10 minutes are in the tests of the queue, and the next try is
// moved here.
func checkSendsWhileAway(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	s.downloadClients.Away("sabnzbd", true)
	files := len(s.indexer.Calls(http.MethodGet, "/file/"))
	waiting := []download{s.send(ctx, t, "sabnzbd", 1), s.send(ctx, t, "sabnzbd", 1), s.send(ctx, t, "sabnzbd", 1)}
	other := s.send(ctx, t, "nzbget", 1)
	s.until(ctx, t, "the client that works", other.ID, "following")
	for range 3 {
		s.later(ctx, t)
		time.Sleep(3 * time.Second)
	}
	for _, one := range waiting {
		if got := s.until(ctx, t, "the client is away", one.ID, "waiting"); got.Reason == "" {
			t.Errorf("%s waits without a reason", one.Release.Name)
		}
	}
	if got := len(s.indexer.Calls(http.MethodGet, "/file/")) - files; got != 1 {
		t.Errorf("%d files were fetched, want the one for the other client", got)
	}
	s.downloadClients.Away("sabnzbd", false)
	s.later(ctx, t)
	for _, one := range waiting {
		s.until(ctx, t, "the client is back", one.ID, "following")
	}
}

// checkDownloadsModuleOff: DL-14. One send waits, and the module goes off. Bloom restarts, and
// the module goes on again.
func checkDownloadsModuleOff(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	s.downloadClients.Away("sabnzbd", true)
	waits := s.send(ctx, t, "sabnzbd", 1)
	accepted := s.send(ctx, t, "nzbget", 1)
	s.until(ctx, t, "just accepted", accepted.ID, "following")
	s.switchModule(ctx, t, "downloaders", false)
	calls, files := len(s.downloadClients.Calls("", "")), len(s.indexer.Calls(http.MethodGet, "/file/"))
	s.downloadClients.Away("sabnzbd", false)
	s.later(ctx, t)
	if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Second)
	if got, fetched := len(s.downloadClients.Calls("", ""))-calls, len(s.indexer.Calls(http.MethodGet, "/file/"))-files; got != 0 || fetched != 0 {
		t.Errorf("while the module is off, the clients got %d calls, and %d files were fetched", got, fetched)
	}
	s.switchModule(ctx, t, "downloaders", true)
	s.until(ctx, t, "the module is on again", waits.ID, "following")
	s.until(ctx, t, "it runs all the time", accepted.ID, "following")
}

// checkStalledAndMissing is DL-10 for each client. The clock is moved to some seconds before the
// end of the hour, and of the 5 minutes without a job.
func checkStalledAndMissing(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	move := func(statement string) {
		t.Helper()
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil {
			t.Fatal(err)
		}
	}
	see := func(when, id string, want func(download) bool) {
		t.Helper()
		s.wait(ctx, t, shortPass, when, func(ctx context.Context) error {
			var now download
			err := s.api.Expect(ctx, http.StatusOK, "download", http.MethodGet, downloadsPath+"/"+id, nil, &now)
			if err == nil && !want(now) {
				err = fmt.Errorf("it is %+v", now)
			}
			return err
		})
	}
	// A torrent can have the name of an NZB file.
	isOf := func(kind string, one download) func(standin.ClientJob) bool {
		return func(job standin.ClientJob) bool {
			return job.Client == kind && (job.Name == one.Release.Name || strings.HasPrefix(job.Name, one.Release.Name+" "))
		}
	}
	for _, kind := range clientKinds {
		silent, paused, late := s.send(ctx, t, kind, 1), s.send(ctx, t, kind, 1), s.send(ctx, t, kind, 1)
		pausedJob, lateJob, silentJob := isOf(kind, paused), isOf(kind, late), isOf(kind, silent)
		s.downloadClients.Change(func(job *standin.ClientJob) bool { job.Paused = job.Paused || pausedJob(*job); return true })
		for _, one := range []download{silent, paused, late} {
			s.until(ctx, t, kind+" has it", one.ID, "following")
		}
		s.downloadClients.Change(func(job *standin.ClientJob) bool { job.Paused = job.Paused || pausedJob(*job); return true })
		see(kind+" pauses it", paused.ID, func(now download) bool { return now.Job.State == "paused" })
		see(kind+" downloads it", silent.ID, func(now download) bool { return now.Job.State == "downloading" || now.Job.State == "queued" })
		// SABnzbd says which job downloads by its place, so the other ones wait behind the silent one.
		s.downloadClients.Change(func(job *standin.ClientJob) bool {
			ours := silentJob(*job) || pausedJob(*job) || lateJob(*job)
			job.Finished = job.Finished || job.Client == kind && !ours
			return true
		})
		move("UPDATE downloads SET idle_ms = 3600000 - 15000 WHERE id IN ('" + silent.ID + "', '" + paused.ID + "', '" + late.ID + "')")
		s.downloadClients.Change(func(job *standin.ClientJob) bool {
			if lateJob(*job) {
				job.Got += 1 << 16
			}
			return true
		})
		see(kind+" gets nothing for an hour", silent.ID, func(now download) bool { return now.Stalled })
		for name, one := range map[string]download{"paused": paused, "late": late} {
			if now := s.until(ctx, t, name, one.ID, "following"); now.Stalled {
				t.Errorf("%s: the %s one is stalled too", kind, name)
			}
		}
		taken := s.downloadClients.Jobs(kind)
		s.downloadClients.Change(func(job *standin.ClientJob) bool { return !silentJob(*job) })
		time.Sleep(12 * time.Second) // One list without it, and so nothing to say yet.
		if now := s.until(ctx, t, "one list without it", silent.ID, "following"); now.MissingSince != nil {
			t.Errorf("%s: it is missing after 12 seconds", kind)
		}
		minutesAgo := time.Now().UTC().Add(-5 * time.Minute).Format("2006-01-02T15:04:05.000000Z")
		// Bloom asks every 10 seconds and some more, so the first list without it can still be to come.
		s.wait(ctx, t, shortPass, kind+" gives a list without it", func(ctx context.Context) error {
			moved, err := records.Exec(ctx, s.database.Driver, s.database.DSN,
				"UPDATE downloads SET absent_since = '"+minutesAgo+"' WHERE id = '"+silent.ID+"' AND absent_since IS NOT NULL")
			if err == nil && moved != 1 {
				err = errors.New("no look has missed it yet")
			}
			return err
		})
		see(kind+" has it no more", silent.ID, func(now download) bool { return now.MissingSince != nil })
		for _, job := range taken {
			if silentJob(job) {
				s.downloadClients.Put(job)
			}
		}
		s.later(ctx, t)
		see(kind+" has it again", silent.ID, func(now download) bool { return now.MissingSince == nil })
	}
}

// checkLeftAndHandled is DL-13 for each client: what finished 14 days ago needs somebody, until
// they say that they dealt with it.
func checkLeftAndHandled(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	isIn := func(when, view, id string) {
		t.Helper()
		for _, one := range []string{"attention", "running", "ended"} {
			var page struct{ Items []download }
			s.do(ctx, t, http.StatusOK, "view", http.MethodGet, downloadsPath+"?page_size=100&view="+one, nil, &page)
			if found := slices.ContainsFunc(page.Items, func(item download) bool { return item.ID == id }); found != (one == view) {
				t.Errorf("%s: it is in %s: %t, want it in %s", when, one, found, view)
			}
		}
	}
	for _, kind := range clientKinds {
		sent := s.send(ctx, t, kind, 1)
		s.until(ctx, t, kind+" has it", sent.ID, "following")
		s.do(ctx, t, http.StatusConflict, "handled-early", http.MethodPost, downloadsPath+"/"+sent.ID+"/handled", nil, nil)
		s.downloadClients.Change(func(job *standin.ClientJob) bool { job.Finished = true; return true })
		s.later(ctx, t)
		s.wait(ctx, t, shortPass, kind+" finished it", func(ctx context.Context) error {
			var now download
			err := s.api.Expect(ctx, http.StatusOK, "download", http.MethodGet, downloadsPath+"/"+sent.ID, nil, &now)
			if err == nil && now.Job.State != "finished" {
				err = fmt.Errorf("it is %+v", now)
			}
			return err
		})
		isIn(kind+", finished now", "ended", sent.ID)
		longAgo := time.Now().UTC().Add(-14*24*time.Hour - time.Second).Format("2006-01-02T15:04:05.000000Z")
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE downloads SET ended_at = '"+longAgo+"' WHERE id = '"+sent.ID+"'"); err != nil {
			t.Fatal(err)
		}
		isIn(kind+", finished 14 days ago", "attention", sent.ID)
		for range 2 {
			s.do(ctx, t, http.StatusOK, "handled", http.MethodPost, downloadsPath+"/"+sent.ID+"/handled", nil, nil)
		}
		isIn(kind+", handled", "ended", sent.ID)
		s.assertJobs(t, "handled", kind, sent.Release.Name, 1)
	}
}

// checkNothingSentTwice counts at the end, after every restart: each release has its jobs, and
// no download changed since.
func checkNothingSentTwice(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	s.later(ctx, t)
	time.Sleep(15 * time.Second)
	for release, want := range s.wanted {
		kind, name, _ := strings.Cut(release, " ")
		s.assertJobs(t, "at the end", kind, name, want)
	}
	s.assertNoSecret(ctx, t)
	t.Logf("%s releases have the jobs that they must have", strconv.Itoa(len(s.wanted)))
}

// leftDownloads are the ones of DL-17: one runs, one waits, and the answer to one got lost.
type leftDownloads struct {
	site *downloadSite
	all  []leftDownload
}

type leftDownload struct {
	download

	kind string
	jobs int // while the older version runs
}

// leaveFinished sends a release of the last search, and waits until Bloom knows that its
// job is finished. No worker changes such a download again, so an upgrade must keep it as it is.
func (s *site) leaveFinished(ctx context.Context, t *testing.T, client string) {
	t.Helper()
	var page struct{ Items []struct{ ID string } }
	s.do(ctx, t, http.StatusOK, "old-results", http.MethodGet, "/indexers/searches/"+s.leaveSearch(ctx, t).ID+"/results", nil, &page)
	if len(page.Items) == 0 {
		t.Fatal("the search found nothing to send")
	}
	d := &downloadSite{site: s}
	var sent download
	s.do(ctx, t, http.StatusCreated, "old-download", http.MethodPost, downloadsPath, object{"release_id": page.Items[0].ID, "client_id": client}, &sent)
	d.until(ctx, t, "the old download runs", sent.ID, "following")
	s.downloadClients.Change(func(job *standin.ClientJob) bool { job.Finished = true; return true })
	d.later(ctx, t)
	s.wait(ctx, t, shortPass, "the old download is finished", func(ctx context.Context) error {
		err := s.api.Expect(ctx, http.StatusOK, "old-download", http.MethodGet, downloadsPath+"/"+sent.ID, nil, &sent)
		if err == nil && sent.Job.State != "finished" {
			err = fmt.Errorf("its job is %q", sent.Job.State)
		}
		return err
	})
}

func (s *site) leaveDownloads(ctx context.Context, t *testing.T, state *rollback) {
	t.Helper()
	d := &downloadSite{site: s, clients: map[string]string{"sabnzbd": s.clientNamed(ctx, t, "New client").ID}, releases: map[string][]string{}, wanted: map[string]int{}}
	s.do(ctx, t, http.StatusCreated, "left-download-site", http.MethodPost, "/indexers/sites", s.newIndexer("Many", "newznab", "/many-nzb/api", standin.IndexerKey), nil)
	s.do(ctx, t, http.StatusCreated, "left-torrent-site", http.MethodPost, "/indexers/sites", s.newIndexer("Many torrents", "torznab", "/many-torrents/api", standin.IndexerKey), nil)
	for kind, name := range awayClients {
		var saved downloadClient
		s.do(ctx, t, http.StatusCreated, "left-download-client", http.MethodPost, clientsPath, s.newClient(name, kind, standin.ClientUser, standin.ClientPassword), &saved)
		d.clients[kind] = saved.ID
	}
	d.findReleases(ctx, t, 2*standin.ManyReleases)
	state.downloads = leftDownloads{site: d}
	leave := func(kind, phase string, jobs int) {
		t.Helper()
		one := d.send(ctx, t, kind, 1)
		if phase != "waiting" {
			d.until(ctx, t, "left at "+kind, one.ID, phase)
		}
		state.downloads.all = append(state.downloads.all, leftDownload{one, kind, jobs})
	}
	for _, kind := range []string{"sabnzbd", "qbittorrent"} {
		leave(kind, "following", 1)
		s.downloadClients.Fault(kind, standin.AddHiddenAccepted)
		leave(kind, "uncertain", 1)
		s.downloadClients.Fault(kind, "")
	}
	for kind := range awayClients {
		s.downloadClients.Away(kind, true)
		leave(kind, "waiting", 0)
	}
}

// checkDownloadsAfterReturn: the older version sent nothing, and the newer one goes on.
func checkDownloadsAfterReturn(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	left := state.downloads
	left.site.site = s
	for _, one := range left.all {
		left.site.assertJobs(t, "on the older version", one.kind, one.Release.Name, one.jobs)
	}
	for kind := range awayClients {
		s.downloadClients.Away(kind, false)
	}
	s.downloadClients.Change(func(job *standin.ClientJob) bool { job.Hidden = false; return true })
	left.site.later(ctx, t)
	for _, one := range left.all {
		left.site.until(ctx, t, "after the second upgrade, at "+one.kind, one.ID, "following")
	}
	time.Sleep(5 * time.Second)
	for _, one := range left.all {
		left.site.assertJobs(t, "after the second upgrade", one.kind, one.Release.Name, 1)
	}
}
