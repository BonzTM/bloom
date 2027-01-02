package runtime_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
	// during runs in the middle of a check.
	during func()
}

func (p *program) Test(context.Context, string) (core.DownloadClientInfo, error) {
	if p.during != nil {
		p.during()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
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

func (*program) Remove(context.Context, core.DownloadJobRef) error { return errors.New("not here") }

func (p *program) set(change func(*program)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(p)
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
}

func (r *releaseSite) FetchRelease(_ context.Context, ref core.ReleaseRef) (core.IndexerFile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ref.SiteID != "site" || ref.Sealed.Reveal() != "sealed" {
		return core.IndexerFile{}, errors.New("another reference")
	}
	r.fetches++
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
}

// Use opens the program of a client, as the registry does.
func (h *queueHarness) Use(ctx context.Context, id string) (queue.Client, core.RegisteredDownloadClient, error) {
	stored, err := h.clients.GetDownloadClient(ctx, id)
	return h.programs[id], stored.RegisteredDownloadClient, err
}

// emptyDatabase is a migrated database. Each test copies it, because the migrations take most
// of the time.
var emptyDatabase = sync.OnceValues(func() ([]byte, error) {
	folder, err := os.MkdirTemp("", "bloom-queue")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(folder)
	path := filepath.Join(folder, "empty.db")
	pool, err := openQueueDatabase(context.Background(), path)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(db.Migrate(context.Background(), pool, config.DriverSQLite), pool.Close()); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

func openQueueDatabase(ctx context.Context, path string) (*sql.DB, error) {
	return db.Open(ctx, config.DatabaseConfig{
		Driver: config.DriverSQLite, DSN: "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", MaxOpenConns: 4, MaxIdleConns: 4,
	}, slog.New(slog.DiscardHandler))
}

func newQueueHarness(t *testing.T) *queueHarness {
	t.Helper()
	empty, err := emptyDatabase()
	path := filepath.Join(t.TempDir(), "bloom.db")
	if err = errors.Join(err, os.WriteFile(path, empty, 0o600)); err != nil {
		t.Fatal(err)
	}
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
		ID: id, Kind: kind, Name: name, Address: "http://10.0.0.5", Revision: 1, CreatedAt: queueStart,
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
		Release: core.DownloadRelease{SiteID: "site", SiteName: "Site", Protocol: protocol, Fingerprint: release, Name: release, SealedRef: core.NewSecretText("sealed")},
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
		if claimed, err := h.store.ClaimDownload(t.Context(), core.DownloadClaim{ID: download.ID, At: queueStart, Until: queueStart.Add(100 * time.Second)}); err != nil || !claimed {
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
		claimed, claimErr := h.store.ClaimDownload(t.Context(), claim)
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
		"wrong login":            {program: func(p *program) { p.notReady = clientFailure(core.DownloadClientWrongLogin, "") }, phase: core.DownloadWaiting, reason: "wrong_login", keepsRef: true},
		"no such category":       {program: func(p *program) { p.notReady = clientFailure(core.DownloadClientUnknownCategory, "") }, phase: core.DownloadWaiting, reason: "unknown_category", keepsRef: true},
		"merges trackers":        {program: func(p *program) { p.refuses = core.DownloadClientMergesTrackers }, phase: core.DownloadWaiting, reason: "merges_trackers", keepsRef: true},
		"another kind of client": {program: func(p *program) { p.kind = core.DownloadClientQBittorrent }, phase: core.DownloadNotAccepted, reason: "unusable_file", keepsRef: true, fetches: 1},
		"already there":          {program: func(p *program) { p.answer = clientFailure(core.DownloadClientAlreadyThere, core.DownloadRefused) }, phase: core.DownloadNotAccepted, reason: "already_there", keepsRef: true, fetches: 1, calls: 1},
		"refused each time":      {program: func(p *program) { p.answer = clientFailure(core.DownloadClientRejected, core.DownloadRefused) }, phase: core.DownloadNotAccepted, reason: "rejected", keepsRef: true, fetches: 3, calls: 3},
		"an unknown error":       {program: func(p *program) { p.answer = errors.New("what is this") }, phase: core.DownloadUnclear, reason: "internal", keepsRef: true, fetches: 1, calls: 1},
		"no name that fits":      {program: func(p *program) { p.answer = core.ErrInvalidArgument }, phase: core.DownloadNotAccepted, reason: "unusable_file", keepsRef: true, fetches: 1, calls: 1},
		"daily limit":            {site: &core.IndexerPauseError{Pause: core.IndexerPauseLimit, Until: queueStart.Add(20 * time.Hour)}, phase: core.DownloadWaiting, reason: "site_daily_limit", keepsRef: true, fetches: 1},
		"the site is off":        {site: core.ErrIndexerSiteOff, phase: core.DownloadWaiting, reason: "site_off", keepsRef: true, fetches: 5},
		"the site was removed":   {site: core.ErrNotFound, phase: core.DownloadNotAccepted, reason: "site_removed", fetches: 1},
		"the site moved":         {site: core.ErrReleaseMoved, phase: core.DownloadNotAccepted, reason: "site_moved", fetches: 1},
		"the release is gone":    {site: site(core.IndexerGone), phase: core.DownloadNotAccepted, reason: "site_gone", fetches: 1},
		"a page in place of it":  {site: site(core.IndexerMalformed), phase: core.DownloadNotAccepted, reason: "site_malformed", keepsRef: true, fetches: 3},
		"a wrong parameter":      {site: site(core.IndexerRejected), phase: core.DownloadNotAccepted, reason: "site_rejected", keepsRef: true, fetches: 3},
		"too large":              {site: site(core.IndexerTooLarge), phase: core.DownloadNotAccepted, reason: "site_too_large", keepsRef: true, fetches: 1},
		"a host not allowed":     {site: site(core.IndexerBlocked), phase: core.DownloadNotAccepted, reason: "site_blocked", keepsRef: true, fetches: 1},
		"the site is away":       {site: site(core.IndexerUnavailable), phase: core.DownloadWaiting, reason: "site_unavailable", keepsRef: true, fetches: 5},
		"the site is slow":       {site: context.DeadlineExceeded, phase: core.DownloadWaiting, reason: "site_timeout", keepsRef: true, fetches: 5},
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
