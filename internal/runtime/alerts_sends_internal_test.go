package runtime

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/downloader/queue"
)

// These scenarios of OP-6 use the real queue and the real database. Only the download client
// and the site are fake.

// sendRig is one download client at the other end, and the site of its releases.
type sendRig struct {
	// clock is the one of the computer, which the worker and the person share.
	clock  *movedClock
	store  db.DownloadStore
	desk   *queue.Desk
	client core.DownloadClientRecord

	mu     sync.Mutex
	sent   int
	answer core.DownloadDelivery // of Add, or empty when the client takes the release
	hidden map[core.DownloadMark]bool
	jobs   []core.DownloadJob
	away   bool
	stops  core.DownloadClientReason // a setting of the client that stops every release
	paused bool                      // somebody paused the whole queue there
	site   error
}

// useSends starts with a client that works, in place of the download manager.
func (r *alertRig) useSends() *sendRig {
	r.Helper()
	r.deleted, r.labels = true, []string{"SAB"}
	store, err := db.NewDownloadStore(r.pool, r.driver)
	r.must(err)
	clients, err := db.NewDownloadClientStore(r.pool, r.driver)
	r.must(err)
	id, err := core.NewID()
	r.must(err)
	now := core.NormalizeTime(time.Now())
	s := &sendRig{clock: &movedClock{}, store: store, client: core.DownloadClientRecord{RegisteredDownloadClient: core.RegisteredDownloadClient{
		ID: id, Kind: core.DownloadClientSABnzbd, Name: "SAB", Address: "http://10.9.8.7:7878", Revision: 1, CreatedAt: now, UpdatedAt: now, StalledAfter: core.DefaultDownloadStalledAfter,
	}}}
	r.must(clients.CreateDownloadClient(r.Context(), s.client))
	s.desk, err = queue.NewDesk(store, s, clients, s.clock)
	r.must(err)
	r.sends = s
	return s
}

// join adds the queue and its alerts to the module of a process.
func (s *sendRig) join(r *alertRig, trial *module, health queue.Health, clock core.Clock, logger *slog.Logger) {
	r.Helper()
	if s == nil {
		return
	}
	sender, err := queue.NewService(queue.Dependencies{Store: s.store, Clients: s, Files: s, Clock: clock, Logger: logger})
	r.must(err)
	alerts, err := queue.NewAlerts(s.store, health)
	r.must(err)
	trial.workers = []worker{{name: "downloads", run: sender.Run}}
	trial.connections = append(trial.connections, s)
	trial.alerts = []core.AlertSource{alerts}
}

func (s *sendRig) failure(operation string, reason core.DownloadClientReason, delivery core.DownloadDelivery) error {
	return &core.DownloadClientError{Kind: s.client.Kind, Operation: operation, Reason: reason, Delivery: delivery}
}

func (s *sendRig) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *sendRig) Connections(ctx context.Context) ([]core.Connection, error) {
	clients, err := s.store.ClientSends(ctx)
	connections := make([]core.Connection, 0, len(clients))
	for _, client := range clients {
		connections = append(connections, core.Connection{Kind: core.ConnectionDownloadClient, ID: client.ClientID, Name: client.ClientName})
	}
	return connections, err
}

func (s *sendRig) CheckConnection(context.Context, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.away {
		return &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable}
	}
	return nil
}

func (s *sendRig) Use(context.Context, string) (queue.Client, core.RegisteredDownloadClient, error) {
	return s, s.client.RegisteredDownloadClient, nil
}

func (s *sendRig) Test(_ context.Context, category string) (core.DownloadClientInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.away {
		return core.DownloadClientInfo{}, s.failure("test", core.DownloadClientUnreachable, "")
	}
	if category == goneCategory {
		return core.DownloadClientInfo{}, s.failure("test", core.DownloadClientUnknownCategory, "")
	}
	return core.DownloadClientInfo{Version: "5", Refuses: s.stops}, nil
}

func (*sendRig) PlanRemoval(context.Context, core.DownloadJobRef) (core.DownloadRemovalPlan, error) {
	return core.DownloadRemovalPlan{}, nil
}

func (s *sendRig) Jobs(context.Context) (core.DownloadJobs, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.away {
		return core.DownloadJobs{}, s.failure("jobs", core.DownloadClientUnreachable, "")
	}
	var seen []core.DownloadJob
	for _, job := range s.jobs {
		if s.paused {
			job.State, job.QueuePaused = core.DownloadPaused, true
		}
		if !s.hidden[job.Mark] {
			seen = append(seen, job)
		}
	}
	return core.DownloadJobs{Jobs: seen}, nil
}

func (s *sendRig) Add(_ context.Context, addition core.DownloadAddition) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job := core.DownloadJob{ID: string(addition.Mark), Mark: addition.Mark, State: core.DownloadDownloading}
	switch s.answer {
	case core.DownloadNotSent:
		return "", s.failure("add", core.DownloadClientUnreachable, core.DownloadNotSent)
	case core.DownloadRefused:
		return "", s.failure("add", core.DownloadClientRejected, core.DownloadRefused)
	case core.DownloadUncertain: // It took the release, and its answer got lost.
		if s.hidden == nil {
			s.hidden = map[core.DownloadMark]bool{}
		}
		s.hidden[job.Mark] = true
		s.jobs = append(s.jobs, job)
		return "", s.failure("add", core.DownloadClientTimeout, core.DownloadUncertain)
	}
	s.jobs = append(s.jobs, job)
	return job.ID, nil
}

func (*sendRig) Remove(context.Context, core.DownloadJobRef) error { return nil }

func (s *sendRig) FetchRelease(context.Context, core.ReleaseRef) (core.IndexerFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return core.IndexerFile{Data: []byte("<nzb/>")}, s.site
}

func (s *sendRig) FindRelease(context.Context, string, string) (core.FoundRelease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent++
	number := strconv.Itoa(s.sent)
	return core.FoundRelease{
		SiteID: "site", SiteName: "Site", Protocol: core.IndexerNewznab, Fingerprint: number, Title: "Private.Release." + number,
		Ref: core.ReleaseRef{SiteID: "site", Sealed: core.NewSecretText("sealed")},
	}, nil
}

// send is a person who sends one release. It returns its ID when the client or the site had
// time to answer 3 times.
func (r *alertRig) send(answer core.DownloadDelivery) string {
	r.Helper()
	r.sends.set(func() { r.sends.answer = answer })
	download, created, err := r.sends.desk.Send(r.Context(), "", "release", r.sends.client.ID)
	if err != nil || !created {
		r.Fatalf("send: %t, %v", created, err)
	}
	time.Sleep(4 * time.Minute)
	return download.ID
}

func (r *alertRig) phase(id string, want core.DownloadPhase) {
	r.Helper()
	download, err := r.sends.store.GetDownload(r.Context(), id)
	if err != nil || download.Phase != want {
		r.Fatalf("the send is %s (%s), %v, want %s", download.Phase, download.Reason, err, want)
	}
}

const takes core.DownloadDelivery = ""

// goneCategory is one that the client had before.
const goneCategory = "before"

func alertClientRefuses(r *alertRig) {
	r.useSends()
	defer r.start(&movedClock{})()
	r.phase(r.send(core.DownloadRefused), core.DownloadNotAccepted)
	r.send(core.DownloadRefused)
	r.phase(r.send(takes), core.DownloadFollowing)
	r.send(core.DownloadRefused)
	r.send(core.DownloadRefused)
	r.want("never 3 refusals in a row")
	last := r.send(core.DownloadRefused)
	r.want("3 refusals in a row", "wants opened")
	time.Sleep(24 * time.Hour)
	r.send(core.DownloadRefused)
	r.want("a day and a fourth refusal later", "wants opened")
	r.phase(last, core.DownloadNotAccepted)
	r.send(takes)
	time.Sleep(10 * time.Minute)
	r.want("14 minutes after the client took one", "wants opened")
	time.Sleep(3 * time.Minute)
	r.want("17 minutes after the client took one", "wants opened", "wants ended")
	r.wantOpen(0)
}

func alertSendUncertain(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	id := r.send(core.DownloadUncertain)
	r.phase(id, core.DownloadUnclear)
	r.send(core.DownloadUncertain) // One client is one problem.
	time.Sleep(time.Minute)
	r.want("9 minutes without knowing")
	time.Sleep(3 * time.Minute)
	r.want("12 minutes without knowing", "wants opened")
	r.wantOpen(1)
	s.set(func() { s.hidden = nil })
	time.Sleep(14 * time.Minute)
	r.phase(id, core.DownloadFollowing)
	r.want("14 minutes after the jobs showed", "wants opened")
	time.Sleep(3 * time.Minute)
	r.want("17 minutes after the jobs showed", "wants opened", "wants ended")
}

// alertPersonDecides: one click ends the cause. What Send again makes is a send of its own.
func alertPersonDecides(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	for _, decide := range []func(id string) error{
		func(id string) error { _, err := s.desk.GiveUp(r.Context(), id); return err },
		func(id string) error {
			s.set(func() { s.answer = takes })
			_, err := s.desk.SendAgain(r.Context(), "", id)
			return err
		},
	} {
		r.sent = nil
		early := r.send(core.DownloadUncertain)
		r.must(decide(early))
		time.Sleep(time.Hour)
		r.want("a person decided after 4 minutes")
		r.phase(early, core.DownloadGivenUp)
		late := r.send(core.DownloadUncertain)
		time.Sleep(8 * time.Minute)
		r.want("12 minutes without knowing", "wants opened")
		r.must(decide(late))
		time.Sleep(17 * time.Minute)
		r.want("17 minutes after the click", "wants opened", "wants ended")
	}
	// The second one is uncertain again, and counts from its own start.
	r.sent = nil
	id := r.send(core.DownloadUncertain)
	time.Sleep(4 * time.Minute)
	_, err := s.desk.SendAgain(r.Context(), "", id)
	r.must(err)
	time.Sleep(9 * time.Minute)
	r.want("8 minutes, and then 9 for the new send")
	time.Sleep(3 * time.Minute)
	r.want("12 minutes for the new send", "wants opened")
}

// alertClientAwayWhileUncertain: the alert about the connection is the only one.
func alertClientAwayWhileUncertain(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	r.send(core.DownloadUncertain)
	s.set(func() { s.away = true })
	time.Sleep(3 * time.Hour)
	r.want("the client is away", "wants opened")
	r.wantOpen(1)
	s.set(func() { s.away, s.hidden = false, nil })
	time.Sleep(20 * time.Minute)
	r.want("the client is back, and has the job", "wants opened", "wants ended")
	r.wantOpen(0)
}

func alertShortUncertainSends(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	first := r.send(core.DownloadUncertain)
	r.send(core.DownloadUncertain)
	_, err := s.desk.GiveUp(r.Context(), first)
	r.must(err)
	time.Sleep(5 * time.Minute)
	r.want("the first one was given up after 8 minutes, and the second one is uncertain for 9")
	time.Sleep(3 * time.Minute)
	r.want("the second one for 12 minutes", "wants opened")
}

func alertSendsFlap(r *alertRig) {
	s := r.useSends()
	clock := s.clock
	defer r.start(clock)()
	defer r.start(clock)()
	id := r.send(core.DownloadUncertain)
	clock.set(2 * time.Hour)
	time.Sleep(time.Minute)
	clock.set(0)
	time.Sleep(time.Minute)
	r.want("the clock moved in the first 6 minutes")
	time.Sleep(8 * time.Minute)
	r.want("14 minutes without knowing", "wants opened")
	r.phase(id, core.DownloadUnclear)
	for range 10 { // The client is up and down, so the job shows, and the next send is unclear.
		s.set(func() { s.hidden = nil })
		time.Sleep(2 * time.Minute)
		r.send(core.DownloadUncertain)
	}
	clock.set(-2 * time.Hour)
	time.Sleep(time.Minute)
	clock.set(0)
	r.want("10 flaps in an hour", "wants opened")
	s.set(func() { s.hidden = nil })
	time.Sleep(18 * time.Minute)
	r.want("18 quiet minutes", "wants opened", "wants ended")
}

func alertSendsOverRestarts(r *alertRig) {
	s := r.useSends()
	stop := r.start(&movedClock{})
	r.send(core.DownloadUncertain)
	for range 3 {
		stop()
		time.Sleep(20 * time.Second)
		stop = r.start(&movedClock{})
		time.Sleep(3 * time.Minute)
	}
	r.want("13 minutes over 3 restarts", "wants opened")
	s.set(func() { s.hidden = nil })
	time.Sleep(8 * time.Minute)
	stop()
	stop = r.start(&movedClock{})
	time.Sleep(9 * time.Minute)
	r.want("the end", "wants opened", "wants ended")
	stop()
}

// alertRefusedBeforeClockBack: the answers keep their order, also when the clock comes to the
// times of the old ones again.
func alertRefusedBeforeClockBack(r *alertRig) {
	clock := r.useSends().clock
	defer r.start(clock)()
	for range 3 {
		r.send(core.DownloadRefused)
	}
	r.want("3 refusals", "wants opened")
	clock.set(-2 * time.Hour)
	time.Sleep(5 * time.Minute)
	r.want("the refusals are still the newest answers", "wants opened")
	r.phase(r.send(takes), core.DownloadFollowing)
	time.Sleep(15 * time.Minute)
	r.want("the client took one after that", "wants opened", "wants ended")
	time.Sleep(4 * time.Hour)
	r.want("the clock passed the times of the refusals again", "wants opened", "wants ended")
	for range 3 {
		r.send(core.DownloadRefused)
	}
	r.want("3 new refusals", "wants opened", "wants ended", "wants opened")
}

func alertRefusedWhileClockAhead(r *alertRig) {
	clock := r.useSends().clock
	defer r.start(clock)()
	r.send(core.DownloadRefused)
	clock.set(2 * time.Hour)
	r.send(core.DownloadRefused)
	clock.set(0)
	r.phase(r.send(takes), core.DownloadFollowing)
	r.send(core.DownloadRefused)
	r.send(core.DownloadRefused)
	time.Sleep(4 * time.Hour)
	r.want("never 3 refusals in a row")
	r.send(core.DownloadRefused)
	r.want("the third one", "wants opened")
}

// alertAwayBetweenUncertain: the second send does not inherit the time of the first one.
func alertAwayBetweenUncertain(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	first := r.send(core.DownloadUncertain)
	r.send(core.DownloadUncertain)
	s.set(func() { s.away = true })
	time.Sleep(time.Hour)
	r.want("the client is away", "wants opened")
	_, err := s.desk.GiveUp(r.Context(), first)
	r.must(err)
	s.set(func() { s.away = false })
	time.Sleep(5 * time.Minute)
	r.want("the second one for 4 minutes, and for 5 after the client was back", "wants opened")
	time.Sleep(4 * time.Minute)
	r.want("the second one for 13 minutes with a client that works", "wants opened", "wants opened")
}

func alertClockBackBetweenUncertain(r *alertRig) {
	s := r.useSends()
	clock := s.clock
	defer r.start(clock)()
	first := r.send(core.DownloadUncertain)
	time.Sleep(time.Minute)
	clock.set(-2 * time.Hour)
	r.send(core.DownloadUncertain)
	_, err := s.desk.GiveUp(r.Context(), first)
	r.must(err)
	time.Sleep(5 * time.Minute)
	r.want("the second one for 9 minutes")
	time.Sleep(3 * time.Minute)
	r.want("the second one for 12 minutes", "wants opened")
}

// alertSendsAfterRestore: what had not been sent in the backup is uncertain, all at once.
func alertSendsAfterRestore(r *alertRig) {
	s := r.useSends()
	for range 3 {
		_, _, err := s.desk.Send(r.Context(), "", "release", s.client.ID)
		r.must(err)
	}
	now := databaseTime(time.Now())
	r.exec("INSERT INTO restores (id, backup_created_at, restored_at) VALUES ('00000000-0000-4000-8000-00000000b001', '" + now + "', '" + now + "')")
	defer r.start(&movedClock{})()
	time.Sleep(9 * time.Minute)
	r.want("9 minutes after the start")
	time.Sleep(3 * time.Minute)
	r.want("12 minutes after the start", "wants opened")
	r.wantOpen(1)
}

// alertClientTakesNothing: the connection is good, so no other alert says it.
func alertClientTakesNothing(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	s.set(func() { s.stops = core.DownloadClientMergesTrackers })
	id := r.send(takes)
	s.set(func() { s.stops = "" })
	time.Sleep(time.Hour)
	r.phase(id, core.DownloadFollowing)
	r.want("somebody changed the setting after 4 minutes")
	s.set(func() { s.stops = core.DownloadClientMergesTrackers })
	r.send(takes)
	id = r.send(takes)
	time.Sleep(time.Minute)
	r.want("9 minutes")
	time.Sleep(3 * time.Minute)
	r.want("12 minutes", "wants opened")
	s.set(func() { s.stops = "" })
	time.Sleep(30 * time.Minute)
	r.phase(id, core.DownloadFollowing)
	r.want("the setting was changed", "wants opened", "wants ended")
}

// alertOneOldCategory: somebody gave the client another category, and one release still waits with
// the old one. The client takes the others, so it is not true that it takes nothing.
func alertOneOldCategory(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	s.set(func() { s.stops = core.DownloadClientMergesTrackers })
	id := r.send(takes)
	r.exec("UPDATE downloads SET category = $1 WHERE id = $2", goneCategory, id)
	s.set(func() { s.stops = "" })
	for range 10 {
		r.phase(r.send(takes), core.DownloadFollowing)
	}
	r.phase(id, core.DownloadWaiting)
	r.want("the client took 10 others in 40 minutes")
	time.Sleep(9 * time.Minute)
	r.want("it took nothing for 13 minutes", "wants opened")
	r.send(takes)
	time.Sleep(time.Hour)
	r.want("the old one still waits", "wants opened")
	r.wantOpen(1)
	if err := s.store.GiveUpDownload(r.Context(), id, time.Now()); err != nil {
		r.Fatal(err)
	}
	time.Sleep(17 * time.Minute)
	r.want("somebody gave it up", "wants opened", "wants ended")
}

// alertWaitingIsDealtWith: a person blocks or gives up what waits before the 10 minutes are over.
func alertWaitingIsDealtWith(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	s.set(func() { s.stops = core.DownloadClientMergesTrackers })
	blocked := r.send(takes)
	block, err := core.NewID()
	r.must(err)
	_, _, err = s.store.BlockDownload(r.Context(), blocked, core.BlockedRelease{ID: block, BlockedAt: time.Now()})
	r.must(err)
	r.phase(blocked, core.DownloadGivenUp)
	given := r.send(takes)
	r.must(s.store.GiveUpDownload(r.Context(), given, time.Now()))
	time.Sleep(time.Hour)
	r.want("nothing waits any more")
	r.wantOpen(0)
}

// alertQueueIsPaused: a person paused the client. It takes each release and does nothing with it.
func alertQueueIsPaused(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	s.set(func() { s.paused = true })
	for range 3 {
		r.phase(r.send(takes), core.DownloadFollowing)
	}
	time.Sleep(3 * time.Hour)
	r.want("the queue is paused for three hours")
	r.wantOpen(0)
}

// alertOtherSends: a limit and a site that is away have their own alerts, or need none.
func alertOtherSends(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	for _, failure := range []error{
		&core.IndexerError{Kind: core.IndexerUnavailable}, &core.IndexerError{Kind: core.IndexerGone}, core.ErrIndexerSiteOff,
		&core.IndexerError{Kind: core.IndexerRejected}, &core.IndexerError{Kind: core.IndexerRejected}, &core.IndexerError{Kind: core.IndexerRejected},
	} {
		s.set(func() { s.site = failure })
		r.send(takes)
	}
	time.Sleep(2 * time.Hour)
	r.want("the site has the trouble, and not the client")
	s.set(func() { s.site = nil })
	r.send(core.DownloadRefused)
	r.send(core.DownloadRefused)
	r.send(core.DownloadRefused)
	r.want("the control: the client refuses", "wants opened")
}

func alertSendsModuleOff(r *alertRig) {
	s := r.useSends()
	defer r.start(&movedClock{})()
	id := r.send(core.DownloadUncertain)
	time.Sleep(8 * time.Minute)
	r.want("12 minutes without knowing", "wants opened")
	r.set(func() { r.on = false })
	time.Sleep(time.Hour)
	r.want("the module is off", "wants opened")
	r.wantOpen(0)
	r.set(func() { r.on = true })
	time.Sleep(12 * time.Minute)
	r.want("on again", "wants opened", "wants opened")
	_, err := s.desk.GiveUp(r.Context(), id)
	r.must(err)
	clients, err := db.NewDownloadClientStore(r.pool, r.driver)
	r.must(err)
	r.must(clients.DeleteDownloadClient(r.Context(), s.client.ID))
	time.Sleep(time.Hour)
	r.want("the client was deleted", "wants opened", "wants opened")
	r.wantOpen(0)
}
