package runtime_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/downloader/queue"
	"github.com/BonzTM/bloom/internal/testutil"
)

var queueStart = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

// program is a download client at the other end. jobs are the ones that it accepted.
type program struct {
	mu   sync.Mutex
	kind core.DownloadClientKind
	// notReady is why Test fails, and refuses why it takes no releases.
	notReady error
	refuses  core.DownloadClientReason
	// answer is the error of Add. accepts says whether the job exists all the same.
	answer  error
	accepts bool
	jobs    []core.DownloadJob
	skipped []core.SkippedDownloadJob
	added   []core.DownloadAddition
	asked   int
	checks  int
	// during runs in the middle of a check, and atAdd while the client takes a file.
	during, atAdd func()
	// plan is what the removal of a job means here, and removed what it was asked for.
	plan    core.DownloadRemovalPlan
	removed []string
	// deletion is what would be gone with the files.
	deletion core.DownloadDeletionPlan
}

func (p *program) Test(context.Context, string) (core.DownloadClientInfo, error) {
	if p.during != nil {
		p.during()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.checks++
	return core.DownloadClientInfo{Version: "1", Refuses: p.refuses}, p.notReady
}

func (p *program) Jobs(context.Context) (core.DownloadJobs, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked++
	if p.notReady != nil {
		return core.DownloadJobs{}, p.notReady
	}
	return core.DownloadJobs{Jobs: slices.Clone(p.jobs), Skipped: p.skipped}, nil
}

func (p *program) Add(_ context.Context, addition core.DownloadAddition) (string, error) {
	if p.atAdd != nil {
		p.atAdd()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.added = append(p.added, addition)
	if p.accepts || p.answer == nil {
		p.jobs = append(p.jobs, core.DownloadJob{ID: "job", Mark: addition.Mark, State: core.DownloadDownloading})
	}
	if p.answer != nil {
		return "", p.answer
	}
	return "job", nil
}

func (p *program) PlanRemoval(context.Context, core.DownloadJobRef) (core.DownloadRemovalPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.plan, p.notReady
}

func (p *program) Remove(_ context.Context, job core.DownloadJobRef) error {
	return p.change("remove "+job.ID+" "+string(job.Mark), func() {
		p.jobs = slices.DeleteFunc(p.jobs, func(one core.DownloadJob) bool { return one.Mark == job.Mark })
	})
}

func (p *program) PlanDeletion(context.Context, core.DownloadJobRef) (core.DownloadDeletionPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.deletion, p.notReady
}

func (p *program) RemoveWithFiles(_ context.Context, job core.DownloadJobRef, fingerprint string) (trash bool, err error) {
	if fingerprint != p.deletion.Fingerprint {
		return false, core.ErrDownloadFilesChanged
	}
	return p.deletion.Trash, p.change("delete "+job.ID+" "+string(job.Mark), func() { p.jobs = nil })
}

func (p *program) Pause(_ context.Context, job core.DownloadJobRef) error {
	return p.change("pause "+job.ID+" "+string(job.Mark), func() { p.jobs[0].State = core.DownloadPaused })
}

func (p *program) change(call string, does func()) error {
	if p.atAdd != nil {
		p.atAdd()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.removed = append(p.removed, call)
	if p.accepts || p.answer == nil {
		does()
	}
	return p.answer
}

func (p *program) set(change func(*program)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(p)
}

func (p *program) questions() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked
}

func (p *program) accepted() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.jobs)
}

// site is the other module: it gives the file of a release.
type releaseSite struct {
	mu      sync.Mutex
	err     error
	file    core.IndexerFile
	fetches int
	// fetched runs when a file comes.
	fetched func()
}

func (r *releaseSite) FetchRelease(_ context.Context, ref core.ReleaseRef) (core.IndexerFile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ref.SiteID != "site" || ref.Sealed.Reveal() != "sealed" {
		return core.IndexerFile{}, errors.New("another reference")
	}
	r.fetches++
	if r.fetched != nil {
		r.fetched()
	}
	return r.file, r.err
}

type queueHarness struct {
	store    db.DownloadStore
	clients  db.DownloadClientStore
	programs map[string]*program
	site     *releaseSite
	clock    *testutil.FakeClock
	queue    *queue.Service
	restored func(at time.Time)
	account  func(t *testing.T, id string)
}

// Use opens the program of a client, as the registry does.
func (h *queueHarness) Use(ctx context.Context, id string) (queue.Client, core.RegisteredDownloadClient, error) {
	stored, err := h.clients.GetDownloadClient(ctx, id)
	return h.programs[id], stored.RegisteredDownloadClient, err
}

// emptyDatabase is a migrated database.
var emptyDatabase = testutil.NewFileTemplate(func(path string) error {
	pool, err := openQueueDatabase(context.Background(), path)
	if err != nil {
		return err
	}
	return errors.Join(db.Migrate(context.Background(), pool, config.DriverSQLite), pool.Close())
})

func openQueueDatabase(ctx context.Context, path string) (*sql.DB, error) {
	return db.Open(ctx, config.DatabaseConfig{
		Driver: config.DriverSQLite, DSN: "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", MaxOpenConns: 4, MaxIdleConns: 4,
	}, slog.New(slog.DiscardHandler))
}

func newQueueHarness(t *testing.T) *queueHarness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bloom.db")
	emptyDatabase.Copy(t, path)
	pool, err := openQueueDatabase(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	store, storeErr := db.NewDownloadStore(pool, config.DriverSQLite)
	clients, clientsErr := db.NewDownloadClientStore(pool, config.DriverSQLite)
	if err := errors.Join(storeErr, clientsErr); err != nil {
		t.Fatal(err)
	}
	h := &queueHarness{
		store: store, clients: clients, programs: map[string]*program{}, clock: testutil.NewFakeClock(queueStart),
		site: &releaseSite{file: core.IndexerFile{Data: []byte("<nzb/>")}},
		restored: func(at time.Time) {
			text := at.Format("2006-01-02T15:04:05.000000Z")
			if _, err := pool.ExecContext(t.Context(), "INSERT INTO restores (id, backup_created_at, restored_at) VALUES ('"+newID(t)+"', ?, ?)", text, text); err != nil {
				t.Fatal(err)
			}
		},
	}
	h.account = func(t *testing.T, id string) {
		t.Helper()
		if _, err := pool.ExecContext(t.Context(), "INSERT INTO accounts (id, username, username_key, created_at) VALUES (?, ?, ?, '2026-03-04T05:06:07.000000Z')", id, id, id); err != nil {
			t.Fatal(err)
		}
	}
	h.queue = h.process(t)
	return h
}

// process is another Bloom with the same database, or the same one after a restart.
func (h *queueHarness) process(t *testing.T) *queue.Service {
	t.Helper()
	service, err := queue.NewService(queue.Dependencies{Store: h.store, Clients: h, Files: h.site, Clock: h.clock, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func newID(t *testing.T) string {
	t.Helper()
	id, err := core.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (h *queueHarness) client(t *testing.T, name string, kind core.DownloadClientKind) *program {
	t.Helper()
	id := newID(t)
	if err := h.clients.CreateDownloadClient(t.Context(), core.DownloadClientRecord{
		ID: id, Kind: kind, Name: name, Address: "http://10.0.0.5", Revision: 1, CreatedAt: queueStart, StalledAfter: time.Hour,
	}); err != nil {
		t.Fatal(err)
	}
	h.programs[id] = &program{kind: kind}
	return h.programs[id]
}

func (h *queueHarness) idOf(t *testing.T, one *program) string {
	t.Helper()
	for id, other := range h.programs {
		if other == one {
			return id
		}
	}
	t.Fatal("no such client")
	return ""
}

// send is a click on Send for a release of Usenet.
func (h *queueHarness) send(t *testing.T, to *program, release string) core.Download {
	t.Helper()
	protocol := core.IndexerNewznab
	if to.kind == core.DownloadClientQBittorrent {
		protocol = core.IndexerTorznab
	}
	mark, err := core.NewDownloadMark()
	if err != nil {
		t.Fatal(err)
	}
	stored, _, err := h.store.CreateDownload(t.Context(), core.Download{
		ID: newID(t), ClientID: h.idOf(t, to), ClientKind: to.kind, Category: "tv", Mark: mark, CreatedAt: h.clock.Now(),
		Release: core.DownloadRelease{SiteID: "site", SiteName: "Site", Protocol: protocol, Fingerprint: release, Name: release, SealedRef: core.NewSecretText("sealed"), Seeding: core.Seeding{Percent: 110}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

// pass lets some time go by and waits for all that Bloom does then.
func (h *queueHarness) pass(t *testing.T, after time.Duration) {
	t.Helper()
	h.clock.Advance(after)
	if err := h.queue.Pass(t.Context()); err != nil {
		t.Fatalf("Pass: %v", err)
	}
	h.queue.Wait()
}

func (h *queueHarness) assert(t *testing.T, when string, download core.Download, phase core.DownloadPhase, reason string) core.Download {
	t.Helper()
	got, err := h.store.GetDownload(t.Context(), download.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Phase != phase || got.Reason != reason {
		t.Errorf("%s: %s is %s (%q), want %s (%q)", when, got.Release.Name, got.Phase, got.Reason, phase, reason)
	}
	return got
}

func clientFailure(reason core.DownloadClientReason, delivery core.DownloadDelivery) error {
	return downloader.WithDelivery(downloader.Failure(core.DownloadClientSABnzbd, "add", reason), delivery)
}

// DL-4: one job, in the chosen category and with the mark, and its state soon after.
func TestQueueSendsAndFollows(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	download := h.send(t, client, "A.Release")
	h.pass(t, 0)
	if want := []core.DownloadAddition{{Name: "A.Release", Mark: download.Mark, Category: "tv", File: []byte("<nzb/>")}}; !reflect.DeepEqual(client.added, want) {
		t.Fatalf("the client got %+v, want %+v", client.added, want)
	}
	h.pass(t, 10*time.Second)
	got := h.assert(t, "after 10 seconds", download, core.DownloadFollowing, "")
	if got.JobID != "job" || got.Look.State != core.DownloadDownloading || client.accepted() != 1 || h.site.fetches != 1 {
		t.Errorf("the download is %+v, with %d jobs and %d fetches", got, client.accepted(), h.site.fetches)
	}
	asked := client.asked
	h.pass(t, 3*time.Second)
	if client.asked != asked {
		t.Error("Bloom asked the client again after 3 seconds")
	}
	client.set(func(p *program) { p.jobs[0].State, p.jobs[0].EndedAt = core.DownloadFinished, h.clock.Now() })
	h.pass(t, 10*time.Second)
	if got := h.assert(t, "finished", download, core.DownloadFollowing, ""); got.Look.State != core.DownloadFinished || got.Look.EndedAt == nil {
		t.Errorf("the finished job is %+v", got.Look)
	}
	h.pass(t, 10*time.Second)
	asked = client.asked
	for range 10 {
		h.pass(t, 20*time.Second)
	}
	if client.asked != asked {
		t.Errorf("Bloom asked %d times in 200 seconds about a finished job", client.asked-asked)
	}
}

// DL-9: three sends wait for a client that is away for 10 minutes, and another one works.
func TestQueueWaitsForAClientThatIsAway(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	away, works := h.client(t, "Away", core.DownloadClientSABnzbd), h.client(t, "Works", core.DownloadClientNZBGet)
	running := h.send(t, away, "running")
	h.pass(t, 0)
	h.pass(t, 10*time.Second)
	away.set(func(p *program) { p.notReady = clientFailure(core.DownloadClientUnreachable, "") })
	waiting := []core.Download{h.send(t, away, "1"), h.send(t, away, "2"), h.send(t, away, "3")}
	other := h.send(t, works, "other")
	fetched := h.site.fetches
	for range 60 {
		h.pass(t, 10*time.Second)
	}
	h.assert(t, "the client that works", other, core.DownloadFollowing, "")
	if got := h.assert(t, "its running job", running, core.DownloadFollowing, ""); got.Look.State != core.DownloadDownloading || !got.Look.At.Equal(queueStart.Add(10*time.Second)) {
		t.Errorf("the job at the client that is away has %+v", got.Look)
	}
	for _, download := range waiting {
		h.assert(t, "after 10 minutes", download, core.DownloadWaiting, "unreachable")
	}
	if h.site.fetches != fetched+1 || works.accepted() != 1 {
		t.Errorf("%d files were fetched for the other client, and it has %d jobs", h.site.fetches-fetched, works.accepted())
	}
	away.set(func(p *program) { p.notReady = nil })
	for range 70 {
		h.pass(t, 10*time.Second)
	}
	if away.accepted() != 4 || h.site.fetches != fetched+4 {
		t.Errorf("after it came back, the client has %d jobs of 4, and %d files were fetched", away.accepted(), h.site.fetches-fetched)
	}
}

// DL-5: two processes run, and the answers of the client get lost. Or Bloom is killed.
func TestQueueNeverSendsTwice(t *testing.T) {
	t.Parallel()
	lost := clientFailure(core.DownloadClientTimeout, core.DownloadUncertain)
	day := 24 * time.Hour
	t.Run("two processes", func(t *testing.T) {
		t.Parallel()
		h := newQueueHarness(t)
		client, second := h.client(t, "SABnzbd", core.DownloadClientSABnzbd), h.process(t)
		for _, name := range []string{"1", "2", "3", "4", "5"} {
			h.send(t, client, name)
		}
		var both sync.WaitGroup
		for _, process := range []*queue.Service{h.queue, second} {
			both.Go(func() {
				if err := process.Pass(t.Context()); err != nil {
					t.Error(err)
				}
				process.Wait()
			})
		}
		both.Wait()
		h.pass(t, 2*time.Minute)
		if client.accepted() != 5 {
			t.Errorf("five downloads made %d jobs", client.accepted())
		}
	})
	t.Run("the answer is lost and the job is there", func(t *testing.T) {
		t.Parallel()
		h := newQueueHarness(t)
		client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
		client.answer, client.accepts = lost, true
		download := h.send(t, client, "A")
		if err := h.queue.Pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		h.queue.Wait()
		h.pass(t, 10*time.Second)
		h.assert(t, "after the look", download, core.DownloadFollowing, "")
		h.pass(t, day)
		if client.accepted() != 1 {
			t.Errorf("%d jobs", client.accepted())
		}
	})
	t.Run("the job shows after 3 minutes", func(t *testing.T) {
		t.Parallel()
		h := newQueueHarness(t)
		client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
		client.answer = lost
		download := h.send(t, client, "A")
		for range 18 {
			h.pass(t, 10*time.Second)
		}
		h.assert(t, "before", download, core.DownloadUnclear, "timeout")
		client.set(func(p *program) {
			p.jobs = []core.DownloadJob{{ID: "late", Mark: download.Mark, State: core.DownloadQueued}}
		})
		h.pass(t, 10*time.Second)
		h.assert(t, "after", download, core.DownloadFollowing, "")
		if len(client.added) != 1 {
			t.Errorf("%d calls", len(client.added))
		}
	})
	t.Run("killed before the intent", func(t *testing.T) {
		t.Parallel()
		h := newQueueHarness(t)
		client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
		download := h.send(t, client, "A")
		if _, claimed, err := h.store.ClaimDownload(t.Context(), core.DownloadClaim{ID: download.ID, At: queueStart, Until: queueStart.Add(100 * time.Second)}); err != nil || !claimed {
			t.Fatal(claimed, err)
		}
		h.queue = h.process(t)
		h.pass(t, 99*time.Second)
		h.pass(t, time.Second)
		h.assert(t, "after the restart", download, core.DownloadFollowing, "")
		if client.accepted() != 1 {
			t.Errorf("%d jobs", client.accepted())
		}
	})
	t.Run("killed between the intent and the call", func(t *testing.T) {
		t.Parallel()
		h := newQueueHarness(t)
		client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
		download := h.send(t, client, "A")
		claim := core.DownloadClaim{ID: download.ID, At: queueStart, Until: queueStart.Add(100 * time.Second)}
		_, claimed, claimErr := h.store.ClaimDownload(t.Context(), claim)
		started, startErr := h.store.StartDownload(t.Context(), claim, core.DownloadIntent{ID: download.ID, At: queueStart.Add(time.Second), Until: queueStart.Add(time.Minute)})
		if err := errors.Join(claimErr, startErr); err != nil || !claimed || !started {
			t.Fatal(claimed, started, err)
		}
		h.queue = h.process(t)
		h.pass(t, time.Minute)
		h.pass(t, day)
		h.assert(t, "a day after the restart", download, core.DownloadUnclear, core.DownloadReasonInterrupted)
		if client.accepted() != 0 || len(client.added) != 0 || h.site.fetches != 0 {
			t.Errorf("%d jobs, %d calls, and %d fetches", client.accepted(), len(client.added), h.site.fetches)
		}
	})
}

// DL-6: a backup from before the intent is restored after the client accepted. The clock of
// the new host is a day behind.
func TestQueueAfterARestore(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	there, cleared := h.send(t, client, "there"), h.send(t, client, "cleared")
	client.jobs = []core.DownloadJob{{ID: "old", Mark: there.Mark, State: core.DownloadDownloading}}
	h.clock.Set(queueStart.Add(-24 * time.Hour))
	h.restored(h.clock.Now())
	h.clock.Advance(time.Second)
	later := h.send(t, client, "later")
	second := h.process(t)
	for range 3 {
		h.pass(t, 10*time.Second)
		if err := second.Pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		second.Wait()
	}
	h.assert(t, "its job is there", there, core.DownloadFollowing, "")
	h.assert(t, "the history was cleared", cleared, core.DownloadUnclear, core.DownloadReasonRestored)
	h.assert(t, "sent after the restore", later, core.DownloadFollowing, "")
	if len(client.added) != 1 || client.added[0].Mark != later.Mark {
		t.Errorf("the client got %+v", client.added)
	}
}

// Somebody gives up an uncertain download, and its job shows up hours later.
func TestQueueFindsAJobAfterGiveUp(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	client.answer = clientFailure(core.DownloadClientTimeout, core.DownloadUncertain)
	download := h.send(t, client, "A")
	h.pass(t, 0)
	h.assert(t, "no answer", download, core.DownloadUnclear, "timeout")
	if err := h.store.GiveUpDownload(t.Context(), download.ID, h.clock.Now()); err != nil {
		t.Fatal(err)
	}
	h.pass(t, 5*time.Hour)
	client.set(func(p *program) {
		p.jobs = []core.DownloadJob{{ID: "late", Mark: download.Mark, State: core.DownloadQueued}}
	})
	h.pass(t, 5*time.Minute)
	h.assert(t, "its job is there", download, core.DownloadFollowing, "")
}

// Each refusal has its own end, and costs no more files of the site than it must.
func TestQueueOutcomes(t *testing.T) {
	t.Parallel()
	site := func(kind core.IndexerErrorKind) error { return &core.IndexerError{Kind: kind, Operation: "fetch"} }
	for name, test := range map[string]struct {
		program        func(*program)
		site           error
		phase          core.DownloadPhase
		reason         string
		keepsRef       bool
		fetches, calls int
	}{
		"wrong login":               {program: func(p *program) { p.notReady = clientFailure(core.DownloadClientWrongLogin, "") }, phase: core.DownloadWaiting, reason: "wrong_login", keepsRef: true},
		"no such category":          {program: func(p *program) { p.notReady = clientFailure(core.DownloadClientUnknownCategory, "") }, phase: core.DownloadWaiting, reason: "unknown_category", keepsRef: true},
		"merges trackers":           {program: func(p *program) { p.refuses = core.DownloadClientMergesTrackers }, phase: core.DownloadWaiting, reason: "merges_trackers", keepsRef: true},
		"another kind of client":    {program: func(p *program) { p.kind = core.DownloadClientQBittorrent }, phase: core.DownloadNotAccepted, reason: "unusable_file", keepsRef: true, fetches: 1},
		"already there":             {program: func(p *program) { p.answer = clientFailure(core.DownloadClientAlreadyThere, core.DownloadRefused) }, phase: core.DownloadNotAccepted, reason: "already_there", keepsRef: true, fetches: 1, calls: 1},
		"refused each time":         {program: func(p *program) { p.answer = clientFailure(core.DownloadClientRejected, core.DownloadRefused) }, phase: core.DownloadNotAccepted, reason: "rejected", keepsRef: true, fetches: 3, calls: 3},
		"an unknown error":          {program: func(p *program) { p.answer = errors.New("what is this") }, phase: core.DownloadUnclear, reason: "internal", keepsRef: true, fetches: 1, calls: 1},
		"no name that fits":         {program: func(p *program) { p.answer = core.ErrInvalidArgument }, phase: core.DownloadNotAccepted, reason: "unusable_file", keepsRef: true, fetches: 1, calls: 1},
		"daily limit":               {site: &core.IndexerPauseError{Pause: core.IndexerPauseLimit, Until: queueStart.Add(20 * time.Hour)}, phase: core.DownloadWaiting, reason: "site_daily_limit", keepsRef: true, fetches: 1},
		"the site is off":           {site: core.ErrIndexerSiteOff, phase: core.DownloadWaiting, reason: "site_off", keepsRef: true, fetches: 5},
		"the site was removed":      {site: core.ErrNotFound, phase: core.DownloadNotAccepted, reason: "site_removed", fetches: 1},
		"the site moved":            {site: core.ErrReleaseMoved, phase: core.DownloadNotAccepted, reason: "site_moved", fetches: 1},
		"the release is gone":       {site: site(core.IndexerGone), phase: core.DownloadNotAccepted, reason: "site_gone", fetches: 1},
		"a page in place of it":     {site: site(core.IndexerMalformed), phase: core.DownloadNotAccepted, reason: "site_malformed", keepsRef: true, fetches: 3},
		"a page that takes long":    {site: &core.IndexerError{Kind: core.IndexerTimeout, Reason: core.IndexerSlowPage, Operation: "fetch"}, phase: core.DownloadNotAccepted, reason: "site_timeout", keepsRef: true, fetches: 3},
		"a wrong parameter":         {site: site(core.IndexerRejected), phase: core.DownloadNotAccepted, reason: "site_rejected", keepsRef: true, fetches: 3},
		"too large":                 {site: site(core.IndexerTooLarge), phase: core.DownloadNotAccepted, reason: "site_too_large", keepsRef: true, fetches: 1},
		"a host not allowed":        {site: site(core.IndexerBlocked), phase: core.DownloadNotAccepted, reason: "site_blocked", keepsRef: true, fetches: 1},
		"the site is away":          {site: site(core.IndexerUnavailable), phase: core.DownloadWaiting, reason: "site_unavailable", keepsRef: true, fetches: 5},
		"somebody changed the site": {site: core.ErrIndexerSiteChanged, phase: core.DownloadWaiting, reason: "site_changed", keepsRef: true, fetches: 5},
		"the site is slow":          {site: context.DeadlineExceeded, phase: core.DownloadWaiting, reason: "site_timeout", keepsRef: true, fetches: 5},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newQueueHarness(t)
			client := h.client(t, "Client", core.DownloadClientSABnzbd)
			if test.program != nil {
				test.program(client)
			}
			if client.kind == core.DownloadClientQBittorrent { // It gets an NZB for a torrent.
				client = h.client(t, "Torrents", core.DownloadClientQBittorrent)
			}
			h.site.err = test.site
			download := h.send(t, client, "A")
			// Without a count, the wait doubles: after 10, 40, 80, 160, and 320 seconds.
			for range 60 {
				h.pass(t, 10*time.Second)
			}
			got := h.assert(t, "after 10 minutes", download, test.phase, test.reason)
			if (got.Release.SealedRef != core.SecretText{}) != test.keepsRef || len(client.added) != test.calls {
				t.Errorf("it keeps the reference: %t, want %t, after %d calls, want %d", !test.keepsRef, test.keepsRef, len(client.added), test.calls)
			}
			if h.site.fetches != test.fetches {
				t.Errorf("%d files were asked for, want %d", h.site.fetches, test.fetches)
			}
		})
	}
}

// DL-14: the module goes off in the middle. Nothing is lost, and nothing counts as failed.
func TestQueueWhileTheModuleGoesOff(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	download := h.send(t, client, "A")
	off := &core.DownloadClientError{Kind: client.kind, Operation: "add", Reason: core.DownloadClientUnreachable, Delivery: core.DownloadNotSent, Err: core.ErrModuleOff}
	for when, change := range map[string]func(*program){
		"during the check":    func(p *program) { p.notReady = off },
		"before the addition": func(p *program) { p.notReady, p.answer = nil, off },
	} {
		client.set(change)
		h.pass(t, time.Second)
		if got := h.assert(t, when, download, core.DownloadWaiting, ""); got.Tries != 0 || !got.IntentAt.IsZero() {
			t.Errorf("%s: %+v", when, got)
		}
	}
	client.set(func(p *program) { p.notReady, p.answer = nil, nil })
	h.pass(t, time.Hour)
	h.assert(t, "an hour later", download, core.DownloadFollowing, "")
	if client.accepted() != 1 {
		t.Errorf("%d jobs", client.accepted())
	}
}

// Run ends with the module, and waits for the call that it started.
// DL-10, with two processes that look at once, and a restart in between.
func TestQueueNoticesWhatStalls(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	silent, paused, queued, late := h.send(t, client, "silent"), h.send(t, client, "paused"), h.send(t, client, "queued"), h.send(t, client, "late")
	h.pass(t, 0)
	other := h.process(t)
	both := func(after time.Duration) {
		t.Helper()
		h.clock.Advance(after)
		if err := errors.Join(h.queue.Pass(t.Context()), other.Pass(t.Context())); err != nil {
			t.Fatal(err)
		}
		h.queue.Wait()
		other.Wait()
	}
	client.set(func(p *program) {
		for index := range p.jobs {
			p.jobs[index].ID, p.jobs[index].Size, p.jobs[index].Left = strconv.Itoa(index), 9, 9
			switch p.jobs[index].Mark {
			case paused.Mark:
				p.jobs[index].State = core.DownloadPaused
			case queued.Mark:
				p.jobs[index].State = core.DownloadQueued
			}
		}
	})
	stalled := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, one := range []core.Download{silent, paused, queued, late} {
			if now := h.assert(t, when, one, core.DownloadFollowing, ""); now.Stalled() {
				got = append(got, now.Release.Name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s, these are stalled: %q, want %q", when, got, want)
		}
	}
	both(10 * time.Second) // Each has its own ID from now on, so the time begins.
	began := h.clock.Now()
	for h.clock.Now().Sub(began) < 59*time.Minute {
		both(10 * time.Second)
	}
	stalled("after 59 minutes")
	client.set(func(p *program) {
		for index := range p.jobs {
			if p.jobs[index].Mark == late.Mark {
				p.jobs[index].Left = 8
			}
		}
	})
	// Bloom ends, and comes back two hours later. Nobody knows what happened meanwhile.
	both(2 * time.Hour)
	h.queue, other = h.process(t), h.process(t)
	stalled("after two hours without Bloom")
	for range 6 {
		both(10 * time.Second)
	}
	stalled("after 61 minutes that count", "silent")
	if got := h.assert(t, "silent", silent, core.DownloadFollowing, ""); got.Idle > 61*time.Minute || !got.ByteAt.IsZero() {
		t.Errorf("%s count, and the last byte came at %s", got.Idle, got.ByteAt)
	}
}

// DL-13: 20 downloads finish, fail, go missing, or are taken out of the history, two of them by Bloom. After 30 days,
// each is still there with its folder, until somebody says Handled.
func TestQueueLosesNoDownload(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	desk, deskErr := queue.NewDesk(h.store, foundReleases{}, h.clients, h.clock)
	if deskErr != nil {
		t.Fatal(deskErr)
	}
	sent := make([]core.Download, 20)
	for index := range sent {
		sent[index] = h.send(t, client, strconv.Itoa(index))
	}
	for range 3 {
		h.pass(t, 10*time.Second)
	}
	kindOf := func(mark core.DownloadMark) int {
		return slices.IndexFunc(sent, func(one core.Download) bool { return one.Mark == mark }) % 4
	}
	client.set(func(p *program) {
		for index := range p.jobs {
			job := &p.jobs[index]
			job.ID, job.Location = "job "+strconv.Itoa(index), "/data/"+string(job.Mark)
			job.State = []core.DownloadState{core.DownloadFinished, core.DownloadFailed, core.DownloadDownloading, core.DownloadFinished}[kindOf(job.Mark)]
		}
	})
	h.pass(t, 10*time.Second)
	client.set(func(p *program) { // Somebody removes half of them at the client.
		p.jobs = slices.DeleteFunc(p.jobs, func(job core.DownloadJob) bool { return kindOf(job.Mark) >= 2 })
	})
	count := func(view core.DownloadView) int {
		t.Helper()
		found, err := desk.List(t.Context(), core.DownloadFilter{View: view, PageSize: 100})
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	inViews := func(when string, attention, running, ended int) {
		t.Helper()
		got := [3]int{count(core.DownloadViewAttention), count(core.DownloadViewRunning), count(core.DownloadViewEnded)}
		if got != [3]int{attention, running, ended} {
			t.Errorf("%s: need somebody, run, ended = %v, want %d, %d, %d", when, got, attention, running, ended)
		}
	}
	for range 40 {
		h.pass(t, 10*time.Second)
	}
	inViews("after some minutes", 10, 0, 10)
	client.plan = core.DownloadRemovalPlan{Way: core.DownloadRemovalKeepsFiles}
	for _, one := range sent[:2] { // One finished, and one failed.
		if _, err := h.remover(t).Remove(t.Context(), one.ID, core.DownloadRemovalKeepsFiles, ""); err != nil {
			t.Fatal(err)
		}
	}
	inViews("two are removed, and their files are left", 11, 0, 9)
	for range 30 {
		h.pass(t, 24*time.Hour)
	}
	inViews("after 30 days", 20, 0, 0)
	for index, one := range sent {
		got := h.assert(t, "after 30 days", one, core.DownloadFollowing, "")
		if got.Look.Location != "/data/"+string(one.Mark) || got.Missing != (index%4 >= 2) {
			t.Errorf("%d: it is in %q, and missing: %t", index, got.Look.Location, got.Missing)
		}
		if _, err := desk.Handle(t.Context(), one.ID); err != nil {
			t.Errorf("%d: %v", index, err)
		}
		if index == 7 {
			inViews("8 are handled", 12, 0, 8)
		}
	}
	inViews("all are handled", 0, 0, 20)
	// Nothing is left to look for, one day later.
	h.pass(t, 25*time.Hour)
	asked := client.asked
	h.pass(t, time.Hour)
	if client.asked != asked {
		t.Error("Bloom still asks about downloads that are handled")
	}
}

// A job can leave its client while nobody looks. Only whole lists tell that it is missing, and
// it is found again when it comes back.
func TestQueueMissesAJobThatIsGone(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	download := h.send(t, client, "A.Release")
	h.pass(t, 0)
	h.pass(t, 10*time.Second)
	jobs := slices.Clone(client.jobs)
	missing := func(when string, want bool) {
		t.Helper()
		if got := h.assert(t, when, download, core.DownloadFollowing, ""); got.Missing != want || got.Look.State != core.DownloadDownloading {
			t.Errorf("%s: missing %t since %s, and it was %q", when, got.Missing, got.AbsentSince, got.Look.State)
		}
	}
	client.set(func(p *program) { p.jobs, p.notReady = nil, clientFailure(core.DownloadClientMalformed, "") })
	for range 60 {
		h.pass(t, 10*time.Second)
	}
	missing("10 minutes of lists that break", false)
	client.set(func(p *program) { p.notReady = nil })
	h.pass(t, 10*time.Second)
	missing("one list without it", false)
	for range 29 {
		h.pass(t, 10*time.Second)
	}
	missing("after 290 seconds", false)
	h.pass(t, 10*time.Second)
	missing("after 5 minutes", true)
	// Nothing else runs there, so Bloom looks less often, but it still looks.
	asked := client.asked
	for range 60 {
		h.pass(t, 10*time.Second)
	}
	if more := client.asked - asked; more != 2 {
		t.Errorf("Bloom asked %d times in 10 minutes, want 2", more)
	}
	client.set(func(p *program) {
		p.skipped = []core.SkippedDownloadJob{{Mark: download.Mark, Reason: core.DownloadSkipSize}}
	})
	h.pass(t, 5*time.Minute)
	missing("it is there, and cannot be read", false)
	client.set(func(p *program) { p.skipped = nil })
	for range 70 { // The first look comes after 5 minutes, because nothing else ran.
		h.pass(t, 10*time.Second)
	}
	missing("gone again", true)
	client.set(func(p *program) { p.jobs = jobs })
	h.pass(t, 5*time.Minute)
	missing("it came back", false)
}

func TestQueueRunEndsWithItsCalls(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	checking, answer := make(chan struct{}), make(chan struct{})
	client.during = sync.OnceFunc(func() {
		close(checking)
		<-answer
	})
	download := h.send(t, client, "A")
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- h.queue.Run(ctx) }()
	<-checking
	stop()
	select {
	case err := <-ended:
		t.Errorf("Run ended during a call: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	client.set(func(p *program) { p.notReady = context.Canceled })
	close(answer)
	if err := <-ended; err != nil {
		t.Errorf("Run: %v", err)
	}
	h.assert(t, "after the end", download, core.DownloadWaiting, "")
	if client.accepted() != 0 {
		t.Errorf("%d jobs", client.accepted())
	}
}

// One client takes long to answer. The other one gets its download meanwhile.
func TestQueueSlowClientHoldsNoOther(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	slow, fast := h.client(t, "Slow", core.DownloadClientSABnzbd), h.client(t, "Fast", core.DownloadClientSABnzbd)
	asked, answer := make(chan struct{}), make(chan struct{})
	slow.during = func() {
		close(asked)
		<-answer
	}
	h.send(t, slow, "A")
	if err := h.queue.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-asked
	quick := h.send(t, fast, "B")
	if err := h.queue.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); fast.accepted() == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if fast.accepted() != 1 || slow.accepted() != 0 {
		t.Errorf("the fast client has %d jobs, and the slow one %d", fast.accepted(), slow.accepted())
	}
	close(answer)
	h.queue.Wait()
	h.assert(t, "the fast one", quick, core.DownloadFollowing, "")
	if slow.accepted() != 1 {
		t.Errorf("the slow client has %d jobs", slow.accepted())
	}
}

// A computer sleeps during a check, and another process takes the turn. The first one wakes
// up after that, and must not send too.
func TestQueueSlowProcessDoesNotSend(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client, second := h.client(t, "SABnzbd", core.DownloadClientSABnzbd), h.process(t)
	download := h.send(t, client, "A")
	var asleep atomic.Bool
	client.during = func() {
		if !asleep.CompareAndSwap(false, true) {
			return
		}
		h.clock.Advance(5 * time.Minute)
		if err := second.Pass(t.Context()); err != nil {
			t.Error(err)
		}
		second.Wait()
	}
	h.pass(t, 0)
	h.assert(t, "after both", download, core.DownloadFollowing, "")
	if len(client.added) != 1 {
		t.Errorf("the client got %d calls", len(client.added))
	}
}

// DL-8: one broken record, and a failed job that somebody started again at the client.
func TestQueueReadsTheJobsOfAClient(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "NZBGet", core.DownloadClientNZBGet)
	broken, again := h.send(t, client, "broken"), h.send(t, client, "again")
	h.pass(t, 0)
	h.pass(t, 10*time.Second)
	job := func(id string, state core.DownloadState, ended time.Time) core.DownloadJob {
		return core.DownloadJob{ID: id, Mark: again.Mark, State: state, EndedAt: ended, Location: "/data/" + id}
	}
	client.set(func(p *program) {
		p.skipped = []core.SkippedDownloadJob{{Mark: broken.Mark, Reason: core.DownloadSkipSize}}
		p.jobs = []core.DownloadJob{job("1", core.DownloadFailed, queueStart), job("3", core.DownloadDownloading, time.Time{}), job("2", core.DownloadFailed, queueStart.Add(time.Second))}
	})
	h.pass(t, 10*time.Second)
	if got := h.assert(t, "a broken record", broken, core.DownloadFollowing, ""); got.Look.Skipped != core.DownloadSkipSize || got.Look.State != core.DownloadDownloading {
		t.Errorf("the broken record gave %+v", got.Look)
	}
	if got := h.assert(t, "started again", again, core.DownloadFollowing, ""); got.JobID != "3" || got.Look.Location != "/data/3" {
		t.Errorf("Bloom follows the job %s %+v", got.JobID, got.Look)
	}
	client.set(func(p *program) { p.jobs = []core.DownloadJob{p.jobs[0], p.jobs[2]} })
	h.pass(t, 10*time.Second)
	if got := h.assert(t, "both failed", again, core.DownloadFollowing, ""); got.JobID != "2" || got.Look.State != core.DownloadFailed {
		t.Errorf("Bloom follows the job %s %+v", got.JobID, got.Look)
	}
}

// Process 1 has two downloads on its list. While it is busy with the first one, process 2
// sends the second one and gets a refusal. Process 1 must not forget that.
func TestQueueCountsTheTriesOfAllProcesses(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client, second := h.client(t, "SABnzbd", core.DownloadClientSABnzbd), h.process(t)
	client.answer = clientFailure(core.DownloadClientRejected, core.DownloadRefused)
	h.send(t, client, "A")
	other := h.send(t, client, "B")
	var once atomic.Bool
	client.during = func() {
		if !once.CompareAndSwap(false, true) {
			return
		}
		if err := second.Pass(t.Context()); err != nil {
			t.Error(err)
		}
		second.Wait()
		h.clock.Advance(70 * time.Second)
	}
	h.pass(t, 0)
	for range 30 {
		h.pass(t, 30*time.Second)
	}
	calls := 0
	for _, addition := range client.added {
		if addition.Mark == other.Mark {
			calls++
		}
	}
	if got := h.assert(t, "at the end", other, core.DownloadNotAccepted, "rejected"); calls != 3 || got.Tries != 3 {
		t.Errorf("the client got it %d times, and %d tries are stored, want 3", calls, got.Tries)
	}
}

// Many downloads wait for a client that answers slowly. Another client gets its one at once.
func TestQueueManyForOneClientHoldNoOther(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	slow, fast := h.client(t, "Slow", core.DownloadClientSABnzbd), h.client(t, "Fast", core.DownloadClientSABnzbd)
	answer := make(chan struct{})
	slow.during = func() { <-answer }
	for index := range 120 {
		h.send(t, slow, "A "+strconv.Itoa(index))
	}
	h.clock.Advance(time.Second)
	quick := h.send(t, fast, "B")
	if err := h.queue.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); fast.accepted() == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if fast.accepted() != 1 {
		t.Errorf("the fast client has %d jobs while the slow one has 120 to get", fast.accepted())
	}
	slow.set(func(p *program) { p.notReady = clientFailure(core.DownloadClientUnreachable, "") })
	close(answer)
	h.queue.Wait()
	h.assert(t, "the fast one", quick, core.DownloadFollowing, "")
	if slow.checks != 1 {
		t.Errorf("a client that is away was asked %d times in one pass", slow.checks)
	}
}

// DL-4: only finished downloads are left, so Bloom looks every 5 minutes. A new one shows
// its state soon all the same.
func TestQueueLooksSoonAfterASend(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	h.send(t, client, "old")
	h.pass(t, 0)
	client.set(func(p *program) { p.jobs[0].State = core.DownloadFinished })
	h.pass(t, 10*time.Second)
	h.pass(t, 10*time.Second) // The next look is in 5 minutes now.
	added := h.send(t, client, "new")
	h.pass(t, 2*time.Second)
	h.pass(t, 2*time.Second)
	if got := h.assert(t, "4 seconds after the click", added, core.DownloadFollowing, ""); got.Look.State != core.DownloadDownloading {
		t.Errorf("the state is %q", got.Look.State)
	}
}

// busyStore is a database that other work keeps busy, from the first look on.
type busyStore struct {
	db.DownloadStore

	writing chan struct{}
	writes  atomic.Int32
}

func (b *busyStore) RecordDownloadJob(ctx context.Context, _ string, _ core.DownloadMark, _ string, _ core.DownloadLook) error {
	if b.writes.Add(1) == 1 {
		close(b.writing)
	}
	<-ctx.Done()
	return ctx.Err()
}

// Somebody stops Bloom during a look at a large history, while the database is busy. The
// looks end at once: the next start reads them again.
func TestQueueStopsDuringALook(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	h.send(t, client, "A")
	h.pass(t, 0)
	client.set(func(p *program) {
		for range 200 {
			mark, err := core.NewDownloadMark()
			if err != nil {
				t.Error(err)
			}
			p.jobs = append(p.jobs, core.DownloadJob{ID: "other", Mark: mark, State: core.DownloadFinished})
		}
	})
	h.clock.Advance(time.Minute)
	var logs lockedBuffer
	busy := &busyStore{DownloadStore: h.store, writing: make(chan struct{})}
	service, err := queue.NewService(queue.Dependencies{Store: busy, Clients: h, Files: h.site, Clock: h.clock, Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	if err := service.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	<-busy.writing
	stop()
	service.Wait()
	if writes := busy.writes.Load(); writes != 1 {
		t.Errorf("Bloom began %d writes, want no other one after the stop", writes)
	}
	if text := logs.String(); strings.Contains(text, "download_id") {
		t.Errorf("the log calls something else a download: %s", text)
	}
}

// A file can have 100 MiB. So Bloom has one at a time, from before the fetch until the client
// has answered, also with three clients. The looks at other clients do not wait for it.
func TestQueueHasOneFileAtATime(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	watched := h.client(t, "Watched", core.DownloadClientSABnzbd)
	h.send(t, watched, "running")
	h.pass(t, 0)
	h.clock.Advance(time.Minute)
	var files, most atomic.Int32
	h.site.fetched = func() { most.Store(max(most.Load(), files.Add(1))) }
	adding, answer := make(chan struct{}, 3), make(chan struct{})
	clients := make([]*program, 3)
	for index := range clients {
		clients[index] = h.client(t, "Client "+strconv.Itoa(index), core.DownloadClientSABnzbd)
		clients[index].atAdd = func() {
			adding <- struct{}{}
			<-answer
			files.Add(-1)
		}
		h.send(t, clients[index], "A")
	}
	before := watched.questions()
	if err := h.queue.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-adding
	for deadline := time.Now().Add(20 * time.Second); watched.questions() == before && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if watched.questions() == before {
		t.Error("a look waits for the file of another client")
	}
	close(answer)
	h.queue.Wait()
	for range 3 {
		h.pass(t, 30*time.Second)
	}
	for _, client := range clients {
		if client.accepted() != 1 {
			t.Errorf("a client has %d jobs", client.accepted())
		}
	}
	if most.Load() != 1 {
		t.Errorf("%d files were in memory at once", most.Load())
	}
}

// foundReleases has the results of searches. The key is the ID of a result.
type foundReleases map[string]core.FoundRelease

func (f foundReleases) FindRelease(_ context.Context, accountID, id string) (core.FoundRelease, error) {
	release, ok := f[id]
	switch {
	case !ok:
		return core.FoundRelease{}, core.ErrReleaseExpired
	case release.AccountID != accountID:
		return core.FoundRelease{}, core.ErrNotFound
	default:
		return release, nil
	}
}

func TestDeskSendsWhatTheAccountFound(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	sabnzbd, qbittorrent := h.client(t, "SABnzbd", core.DownloadClientSABnzbd), h.client(t, "qBittorrent", core.DownloadClientQBittorrent)
	season := 2
	release := core.FoundRelease{
		AccountID: "one", SiteID: "site", SiteName: "Site", Protocol: core.IndexerNewznab, Title: "A.Release", Size: 7, Fingerprint: "print",
		Wanted: core.WantedTitle{Kind: core.MediaKindSeries, TMDBID: 5, Name: "Zoë", Season: &season}, Ref: core.ReleaseRef{SiteID: "site", Sealed: core.NewSecretText("sealed")},
		Seeding: core.Seeding{Time: 72 * time.Hour, Percent: 110},
	}
	again := release // A second search finds it with another ID.
	desk, deskErr := queue.NewDesk(h.store, foundReleases{"first": release, "second": again}, h.clients, h.clock)
	if deskErr != nil {
		t.Fatal(deskErr)
	}
	for name, test := range map[string]struct {
		account, release string
		client           *program
		want             error
	}{
		"somebody else found it":    {"two", "first", sabnzbd, core.ErrNotFound},
		"the result is a day old":   {"one", "old", sabnzbd, core.ErrReleaseExpired},
		"the client takes torrents": {"one", "first", qbittorrent, queue.ErrOtherProtocol},
	} {
		if _, _, err := desk.Send(t.Context(), test.account, test.release, h.idOf(t, test.client)); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
	if _, _, err := desk.Send(t.Context(), "one", "first", newID(t)); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a client that is gone: %v", err)
	}
	h.account(t, "one")
	first, created, sendErr := desk.Send(t.Context(), "one", "first", h.idOf(t, sabnzbd))
	if sendErr != nil || !created || first.Release.Title.Name != "Zoë" || *first.Release.Title.Season != 2 || first.Release.Name != "A.Release" || first.AccountName != "one" || first.Release.Seeding != release.Seeding {
		t.Fatalf("Send = %+v, %t, %v", first, created, sendErr)
	}
	if second, more, err := desk.Send(t.Context(), "one", "second", h.idOf(t, sabnzbd)); err != nil || more || second.ID != first.ID {
		t.Errorf("the same release after a second search = %s, %t, %v, want %s", second.ID, more, err, first.ID)
	}
	if _, err := desk.SendAgain(t.Context(), "one", first.ID); !errors.Is(err, core.ErrDownloadPhase) {
		t.Errorf("Send again of one that waits: %v", err)
	}
	sabnzbd.answer = clientFailure(core.DownloadClientTimeout, core.DownloadUncertain)
	h.pass(t, 0)
	sabnzbd.set(func(p *program) { p.answer = nil })
	next, againErr := desk.SendAgain(t.Context(), "one", first.ID)
	if againErr != nil || next.Replaces != first.ID || next.Mark == first.Mark || next.Release.Title.Name != "Zoë" || next.Release.Seeding != release.Seeding {
		t.Fatalf("SendAgain = %+v, %v", next, againErr)
	}
	h.pass(t, 0)
	h.assert(t, "sent again", next, core.DownloadFollowing, "")
	if given, err := desk.Get(t.Context(), first.ID); err != nil || given.Phase != core.DownloadGivenUp {
		t.Errorf("the first one is %s, %v", given.Phase, err)
	}
	if _, err := desk.GiveUp(t.Context(), next.ID); !errors.Is(err, core.ErrDownloadPhase) {
		t.Errorf("Give up of a job that runs: %v", err)
	}
	if list, err := desk.List(t.Context(), core.DownloadFilter{PageSize: 5}); err != nil || len(list) != 2 {
		t.Errorf("the list has %d, %v", len(list), err)
	}
}

// DL-11: a retry makes one new job for the same title, whoever clicks how often.
func TestDeskRetriesAFailedDownload(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	season := 2
	desk, err := queue.NewDesk(h.store, foundReleases{"first": {
		AccountID: "one", SiteID: "site", SiteName: "Site", Protocol: core.IndexerNewznab, Title: "A.Release", Size: 7, Fingerprint: "print",
		Wanted: core.WantedTitle{Kind: core.MediaKindSeries, TMDBID: 5, Name: "Zoë", Season: &season}, Ref: core.ReleaseRef{SiteID: "site", Sealed: core.NewSecretText("sealed")},
		Seeding: core.Seeding{Time: 72 * time.Hour, Percent: 110},
	}}, h.clients, h.clock)
	if err != nil {
		t.Fatal(err)
	}
	h.account(t, "one")
	h.account(t, "two")
	first, _, err := desk.Send(t.Context(), "one", "first", h.idOf(t, client))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desk.Retry(t.Context(), "two", first.ID); !errors.Is(err, core.ErrDownloadPhase) {
		t.Errorf("a retry of one that waits: %v", err)
	}
	h.pass(t, 0)
	client.set(func(p *program) { p.jobs[0].State, p.jobs[0].Failure = core.DownloadFailed, "Duplicate NZB" })
	h.pass(t, 48*time.Hour) // The result of the search is gone since yesterday.
	if got := h.assert(t, "failed there", first, core.DownloadFollowing, ""); got.Retry() != core.DownloadRetryPossible || got.Look.Failure != "Duplicate NZB" {
		t.Fatalf("it is %+v, retry %q", got.Look, got.Retry())
	}
	var clicks sync.WaitGroup
	var mu sync.Mutex
	var made []core.Download
	for range 5 {
		clicks.Go(func() {
			next, err := desk.Retry(t.Context(), "two", first.ID)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				made = append(made, next)
			} else if !errors.Is(err, core.ErrDownloadPhase) {
				t.Errorf("a click: %v", err)
			}
		})
	}
	clicks.Wait()
	if len(made) != 1 {
		t.Fatalf("5 clicks made %d downloads", len(made))
	}
	if want := (core.Seeding{Time: 72 * time.Hour, Percent: 110}); made[0].Release.Seeding != want {
		t.Errorf("the site asked for %+v, and the new one has %+v", want, made[0].Release.Seeding)
	}
	next := made[0]
	if next.Replaces != first.ID || next.Mark == first.Mark || next.Release.Title.Name != "Zoë" || *next.Release.Title.Season != 2 || next.Release.Name != "A.Release" || next.AccountName != "two" {
		t.Errorf("the new one is %+v", next)
	}
	h.pass(t, 0)
	h.assert(t, "sent once more", next, core.DownloadFollowing, "")
	h.pass(t, 24*time.Hour)
	if client.accepted() != 2 {
		t.Errorf("%d jobs, want the failed one and one more", client.accepted())
	}
	// The failed job is still in the history there, and each look reads it again.
	if old := h.assert(t, "the old one, a day later", first, core.DownloadFollowing, ""); old.HandledHow != core.DownloadHandledByRetry || old.HandledAt.IsZero() || old.Retry() != "" {
		t.Errorf("the old one is handled %q at %s, retry %q", old.HandledHow, old.HandledAt, old.Retry())
	}
	if fresh := h.assert(t, "the new one, a day later", next, core.DownloadFollowing, ""); fresh.HandledHow != "" || !fresh.HandledAt.IsZero() || !fresh.EndedAt.IsZero() || fresh.Look.State != core.DownloadDownloading {
		t.Errorf("the new one is %+v", fresh)
	}
}

// What a retry meets when something is gone. Nothing is sent in any case.
func TestDeskRefusesARetryThatCannotWork(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	usenet, torrents := h.client(t, "SABnzbd", core.DownloadClientSABnzbd), h.client(t, "qBittorrent", core.DownloadClientQBittorrent)
	desk, err := queue.NewDesk(h.store, foundReleases{}, h.clients, h.clock)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(when string, download core.Download, want core.DownloadRetry) {
		t.Helper()
		if got, getErr := h.store.GetDownload(t.Context(), download.ID); getErr != nil || got.Retry() != want {
			t.Errorf("%s: retry is %q, %v, want %q", when, got.Retry(), getErr, want)
		}
		if _, retryErr := desk.Retry(t.Context(), "", download.ID); !errors.Is(retryErr, core.ErrDownloadRetry) {
			t.Errorf("%s: %v", when, retryErr)
		}
	}
	h.site.err = core.ErrNotFound
	gone := h.send(t, usenet, "gone")
	h.pass(t, 0)
	h.assert(t, "its site was removed", gone, core.DownloadNotAccepted, "site_removed")
	refused("its site was removed", gone, core.DownloadRetryReleaseGone)
	h.site.err = nil

	h.site.file = core.IndexerFile{Data: []byte("d4:infod6:lengthi1e4:name1:a12:piece lengthi16384e6:pieces20:xxxxxxxxxxxxxxxxxxxxee")}
	torrent := h.send(t, torrents, "torrent")
	h.pass(t, 0)
	torrents.set(func(p *program) { p.jobs[0].State = core.DownloadFailed })
	h.pass(t, 10*time.Second)
	refused("the failed torrent is still there", torrent, core.DownloadRetryStillAtClient)
	torrents.set(func(p *program) { p.jobs = nil })
	h.pass(t, 5*time.Minute)
	next, err := desk.Retry(t.Context(), "", torrent.ID)
	if err != nil {
		t.Fatalf("after somebody removed it there: %v", err)
	}
	h.pass(t, 0)
	h.assert(t, "the torrent once more", next, core.DownloadFollowing, "")

	usenet.answer = clientFailure(core.DownloadClientAlreadyThere, core.DownloadRefused)
	left := h.send(t, usenet, "left")
	h.pass(t, 0)
	h.assert(t, "not sent", left, core.DownloadNotAccepted, "already_there")
	if err := h.clients.DeleteDownloadClient(t.Context(), h.idOf(t, usenet)); err != nil {
		t.Fatal(err)
	}
	refused("its client was removed", left, core.DownloadRetryClientRemoved)
}

// DL-11: what somebody blocks gets to no client, also when its file is on the way, and the same
// torrent from another site does not either.
func TestQueueSendsNothingThatIsBlocked(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "qBittorrent", core.DownloadClientQBittorrent)
	h.site.file = core.IndexerFile{Data: []byte("d4:infod6:lengthi1e4:name1:a12:piece lengthi16384e6:pieces20:xxxxxxxxxxxxxxxxxxxxee")}
	desk, err := queue.NewDesk(h.store, foundReleases{"bad": {
		AccountID: "one", SiteID: "site", SiteName: "Site", Protocol: core.IndexerTorznab, Title: "Bad", Fingerprint: "Bad", Ref: core.ReleaseRef{SiteID: "site", Sealed: core.NewSecretText("sealed")},
	}}, h.clients, h.clock)
	if err != nil {
		t.Fatal(err)
	}
	h.account(t, "one")
	first := h.send(t, client, "First")
	h.site.fetched = func() {
		h.site.fetched = nil
		if _, isNew, blockErr := desk.BlockDownload(t.Context(), "one", first.ID); blockErr != nil || !isNew {
			t.Errorf("a block during the fetch: %t, %v", isNew, blockErr)
		}
	}
	h.pass(t, 0)
	if got := h.assert(t, "blocked during the fetch", first, core.DownloadGivenUp, ""); got.HandledHow != core.DownloadHandledByBlock {
		t.Errorf("handled %q", got.HandledHow)
	}
	// The block came before the file, and the file tells it the hash.
	elsewhere := h.send(t, client, "The same torrent at another site")
	h.pass(t, 0)
	if got := h.assert(t, "the same torrent", elsewhere, core.DownloadNotAccepted, core.DownloadReasonBlocked); got.Retry() != core.DownloadRetryBlocked {
		t.Errorf("its retry is %q", got.Retry())
	}
	if _, retryErr := desk.Retry(t.Context(), "one", elsewhere.ID); !errors.Is(retryErr, core.ErrReleaseBlocked) {
		t.Errorf("a retry: %v", retryErr)
	}
	if len(client.added) != 0 {
		t.Fatalf("the client got %d calls", len(client.added))
	}

	if _, _, foundErr := desk.BlockFound(t.Context(), "two", "bad"); !errors.Is(foundErr, core.ErrNotFound) {
		t.Errorf("a result of somebody else: %v", foundErr)
	}
	if bad, isNew, foundErr := desk.BlockFound(t.Context(), "one", "bad"); foundErr != nil || !isNew || bad.Name != "Bad" || bad.AccountName != "one" {
		t.Errorf("a block from a search = %+v, %t, %v", bad, isNew, foundErr)
	}
	if _, _, sendErr := desk.Send(t.Context(), "one", "bad", h.idOf(t, client)); !errors.Is(sendErr, core.ErrReleaseBlocked) {
		t.Errorf("Send: %v", sendErr)
	}

	blocked, err := desk.ListBlocked(t.Context(), nil, 10)
	if err != nil || len(blocked) != 2 {
		t.Fatalf("%d are blocked, %v", len(blocked), err)
	}
	for _, one := range blocked {
		if unblockErr := desk.Unblock(t.Context(), one.ID); unblockErr != nil {
			t.Fatal(unblockErr)
		}
	}
	retried, err := desk.Retry(t.Context(), "one", elsewhere.ID)
	if err != nil {
		t.Fatalf("a retry after Unblock: %v", err)
	}
	h.pass(t, 0)
	h.assert(t, "after Unblock", retried, core.DownloadFollowing, "")
	if client.accepted() != 1 {
		t.Errorf("%d jobs, want 1", client.accepted())
	}
}

// Somebody blocks a result of a search that Bloom has sent before. Then the same torrent from another
// site does not pass either.
func TestQueueKnowsATorrentThatItSentBeforeTheBlock(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "qBittorrent", core.DownloadClientQBittorrent)
	h.site.file = core.IndexerFile{Data: []byte("d4:infod6:lengthi1e4:name1:a12:piece lengthi16384e6:pieces20:xxxxxxxxxxxxxxxxxxxxee")}
	desk, err := queue.NewDesk(h.store, foundReleases{"bad": {
		AccountID: "one", SiteID: "site", SiteName: "Site", Protocol: core.IndexerTorznab, Title: "Bad", Fingerprint: "Bad", Ref: core.ReleaseRef{SiteID: "site", Sealed: core.NewSecretText("sealed")},
	}}, h.clients, h.clock)
	if err != nil {
		t.Fatal(err)
	}
	h.account(t, "one")
	before := h.send(t, client, "Bad")
	h.pass(t, 0)
	h.assert(t, "sent before", before, core.DownloadFollowing, "")
	if _, isNew, blockErr := desk.BlockFound(t.Context(), "one", "bad"); blockErr != nil || !isNew {
		t.Fatalf("a block from a search: %t, %v", isNew, blockErr)
	}
	elsewhere := h.send(t, client, "The same torrent at another site")
	h.pass(t, 0)
	h.assert(t, "the same torrent", elsewhere, core.DownloadNotAccepted, core.DownloadReasonBlocked)
	if len(client.added) != 1 {
		t.Errorf("the client got %d calls, want the one before the block", len(client.added))
	}
}

// A blocked release ends at once, also while its client is away and its next try is later. Nobody
// asks the client or the site about it.
func TestQueueEndsABlockedDownloadWhoseClientIsAway(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client := h.client(t, "SABnzbd", core.DownloadClientSABnzbd)
	client.notReady = clientFailure(core.DownloadClientUnreachable, "")
	blocked, other := h.send(t, client, "Blocked"), h.send(t, client, "Other")
	h.pass(t, 0)
	h.assert(t, "its client is away", blocked, core.DownloadWaiting, "unreachable")
	// From a search, so the person who sent it may not know of the block.
	block := func(download core.Download) {
		t.Helper()
		release := core.BlockedRelease{
			ID: newID(t), BlockedAt: h.clock.Now(), Fingerprint: download.Release.Fingerprint, Name: download.Release.Name, SiteName: "Site", Protocol: download.Release.Protocol,
		}
		if _, _, err := h.store.BlockRelease(t.Context(), release); err != nil {
			t.Fatal(err)
		}
	}
	block(blocked)
	h.pass(t, time.Second) // Long before its next try.
	h.assert(t, "blocked", blocked, core.DownloadNotAccepted, core.DownloadReasonBlocked)
	h.assert(t, "the other one", other, core.DownloadWaiting, "unreachable")
	checks := client.checks
	late := h.send(t, client, "Late")
	block(late)
	h.pass(t, 0)
	h.assert(t, "blocked before its first turn", late, core.DownloadNotAccepted, core.DownloadReasonBlocked)
	if client.checks != checks || h.site.fetches != 0 {
		t.Errorf("Bloom asked the client %d times and the site %d times about a blocked one", client.checks-checks, h.site.fetches)
	}
}
