package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/alert"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/connection"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/indexer"
	notifyapp "github.com/BonzTM/bloom/internal/notify"
	"github.com/BonzTM/bloom/internal/testutil"
)

// These tests run the real monitor, alert worker, notification worker and database in
// virtual time. Only the service and the far end of each channel are fakes.

const (
	alertService = "00000000-0000-4000-8000-0000000000a1"
	alertWants   = "00000000-0000-4000-8000-0000000000c1"
	alertSilent  = "00000000-0000-4000-8000-0000000000c2"
	alertLate    = "00000000-0000-4000-8000-0000000000c3"
)

// migratedDatabase has no record. The tests copy it, and then have no migration left to run.
var migratedDatabase = testutil.NewFileTemplate(func(path string) error {
	pool, err := db.Open(context.Background(), config.DatabaseConfig{Driver: config.DriverSQLite, DSN: "file:" + path, MaxOpenConns: 1, MaxIdleConns: 1}, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	return errors.Join(db.Migrate(context.Background(), pool, config.DriverSQLite), pool.Close())
})

func TestOP6AlertsSQLite(t *testing.T) {
	runAlertSuite(t, func(t *testing.T) config.DatabaseConfig {
		t.Helper()
		t.Parallel()
		path := filepath.Join(t.TempDir(), "alerts.db")
		migratedDatabase.Copy(t, path)
		// With more connections, SQLite waits for a lock, and virtual time is over at once.
		return config.DatabaseConfig{
			Driver: config.DriverSQLite, DSN: "file:" + path + "?_pragma=synchronous(off)&_pragma=journal_mode(memory)", MaxOpenConns: 1, MaxIdleConns: 1,
			ConnMaxLifetime: 1000 * time.Hour, ConnMaxIdleTime: 1000 * time.Hour,
		}
	})
}

// runAlertSuite runs every scenario on a new database.
func runAlertSuite(t *testing.T, database func(*testing.T) config.DatabaseConfig) {
	t.Helper()
	for _, scenario := range []struct {
		name string
		run  func(*alertRig)
	}{
		{"flaps", alertFlaps},
		{"short failures open nothing", alertShortFailures},
		{"restarts", alertRestarts},
		{"two processes", alertTwoProcesses},
		{"clock moves", alertClockMoves},
		{"clock moves under two processes", alertClockMovesUnderTwo},
		{"killed process", alertKilled},
		{"deleted service", alertDeletedService},
		{"module off", alertModuleOff},
		{"unknown is not an answer", alertUnknown},
		{"channels change", alertChannelsChange},
		{"unclear answer", alertUnclearAnswer},
		{"channel away while the service recovers", alertChannelAway},
		{"channel away until Bloom gives up", alertChannelGone},
		{"alerts off and on during a slow send", alertOffAndOnDuringSend},
		{"quiet hours", alertQuietHours},
		{"restart right after an answer", alertRestartAfterAnswer},
		{"stop while a channel does not answer", alertStopWithADeadChannel},
		{"database busy right after an answer", alertDatabaseBusy},
		{"no indexer answers", alertNoIndexer},
		{"indexers ask for a day", alertIndexersAskForADay},
		{"one indexer works", alertOneIndexerWorks},
		{"all indexers fail for a day, then one works", alertIndexersRecover},
		{"indexers off", alertIndexersOff},
		{"indexers fail while Bloom is stopped", alertIndexersStopped},
		{"an indexer works once in between", alertIndexerWorksOnce},
		{"database away after a failure", alertDatabaseAwayAfterFailure},
		{"database away after the indexers recovered", alertDatabaseAwayWhileQuiet},
		{"client refuses releases", alertClientRefuses},
		{"send is uncertain, and then its job shows", alertSendUncertain},
		{"send is uncertain, and a person decides", alertPersonDecides},
		{"client goes away while a send is uncertain", alertClientAwayWhileUncertain},
		{"short uncertain sends", alertShortUncertainSends},
		{"sends flap under two processes and a clock that moves", alertSendsFlap},
		{"sends are stuck over restarts", alertSendsOverRestarts},
		{"sends after a restore", alertSendsAfterRestore},
		{"client takes a release after the clock went back", alertRefusedBeforeClockBack},
		{"clock was ahead while a client refused", alertRefusedWhileClockAhead},
		{"client away between two uncertain sends", alertAwayBetweenUncertain},
		{"clock goes back between two uncertain sends", alertClockBackBetweenUncertain},
		{"client works and takes nothing", alertClientTakesNothing},
		{"one release waits for an old category", alertOneOldCategory},
		{"what waits is blocked or given up", alertWaitingIsDealtWith},
		{"the queue of the client is paused", alertQueueIsPaused},
		{"sends that wait or fail for another reason", alertOtherSends},
		{"downloaders off, and client deleted", alertSendsModuleOff},
		{"backup fails", alertBackupFails},
		{"backup fails, with two processes and a clock that moves", alertBackupUnderTwo},
		{"backups off", alertBackupsOff},
		{"backup after a long stop", alertBackupAfterLongStop},
		{"backup is too old", alertBackupTooOld},
		{"backup was cut off", alertBackupCutOff},
		{"backup fails, and then a restore", alertBackupRestored},
		{"restore, and a slow first backup", alertBackupRestoredSlowly},
		{"first backup", alertFirstBackup},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			cfg := database(t)
			pool := openAlertPool(t, cfg)
			if err := db.Migrate(t.Context(), pool, cfg.Driver); err != nil {
				t.Fatal(err)
			}
			if err := pool.Close(); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) { scenario.run(newAlertRig(t, cfg)) })
		})
	}
}

func openAlertPool(t *testing.T, cfg config.DatabaseConfig) *sql.DB {
	t.Helper()
	pool, err := db.Open(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

// alertRig is one installation with one service, and is also that service and all channels.
type alertRig struct {
	*testing.T
	pool   *sql.DB
	driver config.Driver
	// labels are the names of what fails. Each message has one.
	labels []string
	// indexers adds the module with its real site worker. down has the sites that fail.
	indexers *indexer.Service
	down     map[string]*core.IndexerError
	useSites bool

	sends   *sendRig   // a download client, for the scenarios about it
	backups *backupRig // the daily backup, for the scenarios about it

	mu       sync.Mutex
	on       bool
	fails    error
	deleted  bool
	sent     []sentAlert
	refuse   int           // how many more messages arrive without a clear answer
	away     time.Duration // the channel is overloaded and asks to come back after this time
	sending  func()        // what happens while a slow channel has the next message, before it fails
	answered func()        // what happens when the channel has just taken the next message
	hangs    bool          // the channel takes the message and never answers
	cancel   func()        // tells the last started process to stop
}

type sentAlert struct {
	channel, delivery string
	event             core.RequestEventType
	text              string
}

func newAlertRig(t *testing.T, cfg config.DatabaseConfig) *alertRig {
	t.Helper()
	rig := &alertRig{T: t, pool: openAlertPool(t, cfg), driver: cfg.Driver, on: true, labels: []string{"Films"}}
	t.Cleanup(func() { _ = rig.pool.Close() })
	rig.addChannel(alertWants, true)
	rig.addChannel(alertSilent, false)
	return rig
}

func (r *alertRig) ModuleState(context.Context, string) (core.ModuleState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return core.ModuleState{On: r.on}, nil
}

func (r *alertRig) Connections(context.Context) ([]core.Connection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deleted {
		return nil, nil
	}
	return []core.Connection{{Kind: core.ConnectionDownloadManager, ID: alertService, Name: "Films"}}, nil
}

func (r *alertRig) CheckConnection(context.Context, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fails
}

func (r *alertRig) set(change func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change()
}

func (r *alertRig) breaks() {
	r.set(func() {
		r.fails = &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable, Err: errors.New("dial http://key:secret@10.9.8.7:7878")}
	})
}

func (r *alertRig) works() { r.set(func() { r.fails = nil }) }

func (r *alertRig) Channel(ctx context.Context, id string) (core.NotificationRegistration, core.NotificationChannel, error) {
	record, err := r.channels().reader.GetNotificationChannel(ctx, id)
	return record.NotificationRegistration, alertChannelEnd{r, id}, err
}

type alertChannelEnd struct {
	rig *alertRig
	id  string
}

func (alertChannelEnd) Kind() core.NotificationKind { return core.NotificationKindWebhook }
func (alertChannelEnd) Probe(context.Context) error { return nil }
func (c alertChannelEnd) Send(ctx context.Context, message core.RenderedNotification) error {
	c.rig.mu.Lock()
	sending, away, hangs := c.rig.sending, c.rig.away, c.rig.hangs
	c.rig.sending = nil
	c.rig.mu.Unlock()
	if sending != nil {
		sending()
	}
	if hangs {
		<-ctx.Done()
		return &core.NotificationError{Kind: core.NotificationUnavailable, Operation: "send", Retryable: true, Err: ctx.Err()}
	}
	if sending != nil || away > 0 {
		return &core.NotificationError{Kind: core.NotificationUnavailable, Operation: "send", Retryable: true, RetryAfter: away}
	}
	c.rig.mu.Lock()
	defer c.rig.mu.Unlock()
	if c.rig.answered != nil {
		c.rig.answered()
		c.rig.answered = nil
	}
	c.rig.sent = append(c.rig.sent, sentAlert{
		c.id, message.Payload.DeliveryID, message.Payload.EventType,
		fmt.Sprintf("%s %s %+v", message.Subject, message.PlainBody, message.Payload),
	})
	if c.rig.refuse > 0 {
		c.rig.refuse--
		return &core.NotificationError{Kind: core.NotificationUnavailable, Operation: "send", Retryable: true}
	}
	return nil
}

type alertChannelStores struct {
	reader core.NotificationChannelReader
	writer core.NotificationChannelWriter
}

func (r *alertRig) channels() alertChannelStores {
	reader, writer, _, _, _, _, err := db.NewNotificationStores(r.pool, r.driver)
	if err != nil {
		r.Fatal(err)
	}
	return alertChannelStores{reader, writer}
}

func (r *alertRig) addChannel(id string, wants bool) {
	r.Helper()
	now := core.NormalizeTime(time.Now())
	err := r.channels().writer.CreateNotificationChannel(r.Context(), core.NotificationRecord{
		ID: id, Kind: core.NotificationKindWebhook, Name: "channel " + id, Enabled: true, HealthAlerts: wants,
		Subscriptions: []core.RequestEventType{core.RequestEventCreated}, CreatedAt: now, UpdatedAt: now,
		SecretCiphertext: []byte("secret"), KeyID: "key",
	})
	if err != nil {
		r.Fatal(err)
	}
}

func (r *alertRig) changeChannel(id string, change func(*core.NotificationRecord)) {
	r.Helper()
	record, err := r.channels().reader.GetNotificationChannel(r.Context(), id)
	if err == nil {
		change(&record)
		err = r.channels().writer.UpdateNotificationChannel(r.Context(), record)
	}
	if err != nil {
		r.Error(err)
	}
}

// movedClock is a wall clock that somebody can set. It has no second, steady clock in
// it, so that a test sees what two stored times would give.
type movedClock struct {
	mu   sync.Mutex
	move time.Duration
}

func (c *movedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.move).Round(0)
}

func (c *movedClock) set(move time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.move = move
}

type noAlertMetrics struct{}

func (noAlertMetrics) ObserveNotificationDelivery(string, string) {}
func (noAlertMetrics) SetNotificationOutboxDepth(int64)           {}

// start runs one process, and returns how to stop it.
func (r *alertRig) start(clock core.Clock) (stop func()) {
	r.Helper()
	ctx, cancel := context.WithCancel(r.Context())
	r.set(func() { r.cancel = cancel })
	var running sync.WaitGroup
	// The workers and the scenario take turns: none of them wakes at the same moment as
	// another. Their order would else depend on how fast the machine is.
	for _, run := range r.process(clock) {
		running.Go(func() {
			if err := run(ctx); err != nil {
				r.Errorf("a worker ended: %v", err)
			}
		})
		time.Sleep(time.Second)
	}
	return func() {
		cancel()
		running.Wait()
	}
}

func (r *alertRig) process(clock core.Clock) []func(context.Context) error {
	r.Helper()
	must := func(err error) {
		r.Helper()
		if err != nil {
			r.Fatal(err)
		}
	}
	logger := slog.New(slog.NewTextHandler(r.Output(), &slog.HandlerOptions{Level: slog.LevelError}))
	health, err := db.NewConnectionHealthStore(r.pool, r.driver)
	must(err)
	monitor, err := connection.NewMonitor(health, clock, logger)
	must(err)
	trial := module{name: "trial", gate: trialGate(r), connections: []core.ConnectionChecker{r}}
	if r.useSites {
		r.addIndexers(&trial, clock, logger)
	}
	r.sends.join(r, &trial, monitor, clock, logger)
	platform := module{name: "platform", alerts: []core.AlertSource{monitor}}
	more := r.backups.join(r, &platform, clock)
	modules := []module{platform, trial}
	monitor.Watch(moduleConnections(modules))
	store, err := db.NewAlertStore(r.pool, r.driver)
	must(err)
	alerts, err := alert.NewWorker(store, clock, logger)
	must(err)
	alerts.Watch(moduleAlerts(modules))
	_, _, events, deliveries, reader, maintenance, err := db.NewNotificationStores(r.pool, r.driver)
	must(err)
	audience, err := db.NewNotificationAudienceReader(r.pool, r.driver)
	must(err)
	accounts, _, err := db.NewAccountStores(r.pool, r.driver)
	must(err)
	messages, err := notifyapp.NewWorker(notifyapp.WorkerConfig{Interval: 15 * time.Second, Retention: 720 * time.Hour}, notifyapp.WorkerDependencies{
		Events: events, Store: deliveries, Reader: reader, Audience: audience, Reporters: audience, Maintenance: maintenance,
		Channels: r, Accounts: accounts, Clock: clock, Metrics: noAlertMetrics{}, Logger: logger,
	})
	must(err)
	return append(more, monitor.Run, alerts.Run, messages.Run, superviseModule(trial, logger).run)
}

var randomID = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

// secretIn finds a part of the address or of the login of a service. A random ID can have
// the digits of the port by chance, so the IDs do not count.
func secretIn(text string) string {
	text = randomID.ReplaceAllString(text, "")
	for _, secret := range []string{"10.9.8.7", "7878", "secret", "http", "Private.Release"} {
		if strings.Contains(text, secret) {
			return secret
		}
	}
	return ""
}

func TestSecretInAMessage(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"AlertID:1f636756-4d10-48a1-bb54-349edde78784 DeliveryID:78787878-2743-4e5f-b11b-010e28787865": "",
		"AlertID:1f636756-4d10-48a1-bb54-349edde78784 on port 7878":                                    "7878",
		"AlertID:http://films":   "http",
		"dial 10.9.8.7: refused": "10.9.8.7",
	} {
		if got := secretIn(text); got != want {
			t.Errorf("%s: found %q, want %q", text, got, want)
		}
	}
}

// want compares everything that any channel got.
func (r *alertRig) want(when string, events ...string) {
	r.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	names := map[string]string{alertWants: "wants", alertSilent: "silent", alertLate: "late"}
	got := make([]string, 0, len(r.sent))
	for _, message := range r.sent {
		got = append(got, names[message.channel]+" "+strings.TrimPrefix(string(message.event), "alert."))
		if secret := secretIn(message.text); secret != "" {
			r.Errorf("a message has %q: %s", secret, message.text)
		}
		if !slices.ContainsFunc(r.labels, func(label string) bool { return strings.Contains(message.text, label) }) { // The control for the search above.
			r.Errorf("a message does not name the service: %s", message.text)
		}
	}
	slices.Sort(got)
	slices.Sort(events)
	if !slices.Equal(got, events) {
		r.Fatalf("%s: messages = %q, want %q", when, got, events)
	}
}

func (r *alertRig) flap() {
	for range 10 {
		r.works()
		time.Sleep(3 * time.Minute)
		r.breaks()
		time.Sleep(3 * time.Minute)
	}
}

func alertFlaps(r *alertRig) {
	defer r.start(&movedClock{})()
	time.Sleep(time.Minute)
	r.breaks()
	time.Sleep(10*time.Minute - time.Second)
	r.want("before 10 minutes")
	time.Sleep(2 * time.Minute)
	r.want("after 12 minutes", "wants opened")
	r.flap()
	r.works()
	time.Sleep(15*time.Minute - time.Second)
	r.want("before 15 quiet minutes", "wants opened")
	time.Sleep(2 * time.Minute)
	r.want("after 17 quiet minutes", "wants opened", "wants ended")
	time.Sleep(3 * time.Hour)
	r.want("3 hours later", "wants opened", "wants ended")
	r.breaks()
	time.Sleep(12 * time.Minute)
	r.want("the next failure", "wants opened", "wants ended", "wants opened")
}

func alertShortFailures(r *alertRig) {
	defer r.start(&movedClock{})()
	for range 5 {
		r.breaks()
		time.Sleep(8 * time.Minute)
		r.works()
		time.Sleep(2 * time.Minute)
	}
	r.want("five failures of 8 minutes")
}

func alertRestarts(r *alertRig) {
	stop := r.start(&movedClock{})
	r.breaks()
	restart := func() {
		stop()
		time.Sleep(20 * time.Second)
		stop = r.start(&movedClock{})
	}
	for range 4 {
		time.Sleep(3 * time.Minute)
		restart()
	}
	time.Sleep(2 * time.Minute)
	r.want("a failure over 4 restarts", "wants opened")
	r.works()
	for range 5 {
		time.Sleep(3 * time.Minute)
		r.want("quiet time over restarts", "wants opened")
		restart()
	}
	time.Sleep(3 * time.Minute)
	r.want("the end", "wants opened", "wants ended")
	stop()
}

func alertTwoProcesses(r *alertRig) {
	first, second := r.start(&movedClock{}), r.start(&movedClock{})
	r.breaks()
	time.Sleep(10*time.Minute - time.Second)
	r.want("two processes do not count twice")
	time.Sleep(2 * time.Minute)
	r.want("after 12 minutes", "wants opened")
	first()
	r.flap()
	r.works()
	time.Sleep(15*time.Minute - time.Second)
	r.want("before 15 quiet minutes", "wants opened")
	time.Sleep(2 * time.Minute)
	r.want("after 17 quiet minutes", "wants opened", "wants ended")
	second()
}

func alertClockMoves(r *alertRig) {
	clock := &movedClock{}
	defer r.start(clock)()
	r.moveClock(clock)
}

func alertClockMovesUnderTwo(r *alertRig) {
	clock := &movedClock{}
	defer r.start(clock)()
	defer r.start(clock)()
	r.moveClock(clock)
}

// moveClock sets the clock at every stage, and each time back again.
func (r *alertRig) moveClock(clock *movedClock) {
	move := func(by time.Duration) {
		clock.set(by)
		time.Sleep(time.Minute)
		clock.set(0)
		time.Sleep(time.Minute)
	}
	r.breaks()
	time.Sleep(2 * time.Minute)
	move(2 * time.Hour)
	r.want("the clock went ahead during a failure of 4 minutes")
	move(-2 * time.Hour)
	time.Sleep(9 * time.Minute)
	r.want("a failure of 15 minutes", "wants opened")
	r.works()
	time.Sleep(2 * time.Minute)
	move(2 * time.Hour)
	r.want("the clock went ahead after 4 quiet minutes", "wants opened")
	r.flap()
	r.works()
	time.Sleep(2 * time.Minute)
	move(-2 * time.Hour)
	time.Sleep(15 * time.Minute)
	r.want("the end", "wants opened", "wants ended")
}

// alertKilled leaves a watch behind that nobody gave up.
func alertKilled(r *alertRig) {
	if _, err := r.pool.ExecContext(r.Context(), "UPDATE alert_watch SET holder = 'a killed process', beats = 7"); err != nil {
		r.Fatal(err)
	}
	defer r.start(&movedClock{})()
	r.breaks()
	time.Sleep(13 * time.Minute)
	r.want("after 13 minutes", "wants opened")
}

func alertDeletedService(r *alertRig) {
	defer r.start(&movedClock{})()
	r.breaks()
	time.Sleep(12 * time.Minute)
	r.set(func() { r.deleted = true })
	time.Sleep(time.Hour)
	r.want("an hour after the service was deleted", "wants opened")
	r.wantOpen(0)
}

func alertModuleOff(r *alertRig) {
	defer r.start(&movedClock{})()
	r.breaks()
	time.Sleep(12 * time.Minute)
	r.wantOpen(1)
	r.set(func() { r.on = false })
	time.Sleep(time.Minute)
	r.wantOpen(0)
	time.Sleep(time.Hour)
	r.want("an hour after the module went off", "wants opened")
	r.set(func() { r.on = true })
	time.Sleep(12 * time.Minute)
	r.want("on again, and it still fails", "wants opened", "wants opened")
}

func alertUnknown(r *alertRig) {
	defer r.start(&movedClock{})()
	local := errors.New("cannot read the stored key")
	r.set(func() { r.fails = local })
	time.Sleep(time.Hour)
	r.want("Bloom could not check")
	r.breaks()
	time.Sleep(12 * time.Minute)
	r.set(func() { r.fails = local })
	time.Sleep(time.Hour)
	r.want("Bloom cannot check any more", "wants opened")
	r.wantOpen(1)
}

func alertChannelsChange(r *alertRig) {
	defer r.start(&movedClock{})()
	r.breaks()
	time.Sleep(12 * time.Minute)
	r.addChannel(alertLate, true)
	r.changeChannel(alertSilent, func(c *core.NotificationRecord) { c.HealthAlerts = true })
	r.changeChannel(alertWants, func(c *core.NotificationRecord) { c.Name = "another name" })
	r.works()
	time.Sleep(17 * time.Minute)
	r.want("only the channel that heard of it hears the end", "wants opened", "wants ended")
	r.breaks()
	time.Sleep(12 * time.Minute)
	r.want("the next alert reaches all", "wants opened", "wants ended", "wants opened", "late opened", "silent opened")
	r.changeChannel(alertLate, func(c *core.NotificationRecord) { c.HealthAlerts = false })
	r.changeChannel(alertSilent, func(c *core.NotificationRecord) { c.Enabled = false })
	r.works()
	time.Sleep(17 * time.Minute)
	r.want("no end for a channel that wants none any more",
		"wants opened", "wants ended", "wants opened", "late opened", "silent opened", "wants ended")
}

func alertUnclearAnswer(r *alertRig) {
	defer r.start(&movedClock{})()
	r.set(func() { r.refuse = 1 })
	r.breaks()
	time.Sleep(13 * time.Minute)
	r.want("a second copy", "wants opened", "wants opened")
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sent[0].delivery == "" || r.sent[0].delivery != r.sent[1].delivery {
		r.Errorf("delivery IDs = %q and %q, want the same", r.sent[0].delivery, r.sent[1].delivery)
	}
}

// alertChannelAway: the network is down, so both the service and the channel fail. The
// service comes back first. The channel then hears both messages, in their order.
func alertChannelAway(r *alertRig) {
	defer r.start(&movedClock{})()
	r.set(func() { r.away = 40 * time.Minute })
	r.breaks()
	time.Sleep(12 * time.Minute)
	r.works()
	r.set(func() { r.away = 0 })
	time.Sleep(20 * time.Minute)
	r.want("the alert is over, and the channel asked for more time")
	time.Sleep(30 * time.Minute)
	r.want("the channel is back", "wants opened", "wants ended")
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sent[0].event != core.NotificationEventAlertOpened {
		r.Error("the end arrived before the opening")
	}
}

func alertChannelGone(r *alertRig) {
	defer r.start(&movedClock{})()
	r.set(func() { r.away = time.Minute })
	r.breaks()
	time.Sleep(25 * time.Minute)
	r.set(func() { r.away = 0 })
	r.works()
	time.Sleep(time.Hour)
	r.want("the first message was given up, so there is no end")
}

func alertOffAndOnDuringSend(r *alertRig) {
	defer r.start(&movedClock{})()
	r.set(func() {
		r.sending = func() {
			r.changeChannel(alertWants, func(c *core.NotificationRecord) { c.HealthAlerts = false })
			r.changeChannel(alertWants, func(c *core.NotificationRecord) { c.HealthAlerts = true })
		}
	})
	r.breaks()
	time.Sleep(15 * time.Minute)
	r.works()
	time.Sleep(time.Hour)
	r.want("the channel left this alert")
	if r.sending != nil {
		r.Error("nothing was sent, so nothing is proven")
	}
}

// alertRestartAfterAnswer: the operator restarts Bloom when the channel has the message,
// and Bloom has not stored that yet.
func alertRestartAfterAnswer(r *alertRig) {
	stop := r.start(&movedClock{})
	r.set(func() { r.answered = r.cancel })
	r.breaks()
	time.Sleep(12 * time.Minute)
	stop()
	r.want("before the restart", "wants opened")
	defer r.start(&movedClock{})()
	time.Sleep(5 * time.Minute)
	r.want("no second copy after a clear answer", "wants opened")
}

// holdDatabase keeps every connection, so that no work of Bloom reaches the database.
func (r *alertRig) holdDatabase() (release func()) {
	r.Helper()
	connections := make([]*sql.Conn, 0, r.pool.Stats().MaxOpenConnections)
	for range cap(connections) {
		connection, err := r.pool.Conn(r.Context())
		if err != nil {
			r.Error(err)
			break
		}
		connections = append(connections, connection)
	}
	return func() {
		for _, connection := range connections {
			if err := connection.Close(); err != nil {
				r.Error(err)
			}
		}
	}
}

// databaseAway is an outage of the database while Bloom runs on.
func (r *alertRig) databaseAway(lasts time.Duration) {
	r.Helper()
	release := r.holdDatabase()
	time.Sleep(lasts)
	release()
}

// alertDatabaseBusy: other work keeps every connection to the database for 12 seconds, from
// the moment at which the channel has the message. Nobody restarts Bloom.
func alertDatabaseBusy(r *alertRig) {
	defer r.start(&movedClock{})()
	held := false
	r.set(func() {
		r.answered = func() {
			release := r.holdDatabase()
			held = true
			time.AfterFunc(12*time.Second, release)
		}
	})
	r.breaks()
	time.Sleep(14 * time.Minute)
	r.want("the channel answered once, and the database was busy", "wants opened")
	r.mu.Lock()
	defer r.mu.Unlock()
	if !held {
		r.Error("the database was never busy, so nothing is proven")
	}
}

// alertStopWithADeadChannel: Docker kills a container 10 seconds after it asked it to stop.
func alertStopWithADeadChannel(r *alertRig) {
	stop := r.start(&movedClock{})
	took := make(chan time.Duration, 1)
	r.set(func() {
		r.hangs = true
		r.sending = func() {
			began := time.Now()
			go func() { stop(); took <- time.Since(began) }()
		}
	})
	r.breaks()
	time.Sleep(12 * time.Minute)
	select {
	case took := <-took:
		if took < time.Second || took > 8*time.Second {
			r.Errorf("the workers took %s to end, want the wait for the channel and at most 8 seconds", took)
		}
	default:
		r.Error("the workers did not end")
	}
}

// alertQuietHours counts the writes: each one moves the watch.
func alertQuietHours(r *alertRig) {
	defer r.start(&movedClock{})()
	r.works()
	time.Sleep(time.Minute)
	r.wantFewWrites("without a failure")
	r.breaks()
	time.Sleep(12 * time.Minute)
	r.wantFewWrites("with an open alert")
}

// wantFewWrites watches for an hour. At most one write each 45 seconds is right.
func (r *alertRig) wantFewWrites(when string) {
	r.Helper()
	store, err := db.NewAlertStore(r.pool, r.driver)
	if err != nil {
		r.Fatal(err)
	}
	before, beforeErr := store.AlertWatch(r.Context())
	time.Sleep(time.Hour)
	after, afterErr := store.AlertWatch(r.Context())
	if err := errors.Join(beforeErr, afterErr); err != nil {
		r.Fatal(err)
	}
	if got := after.Beats - before.Beats; got > 81 {
		r.Errorf("%d writes in an hour %s, want at most 81", got, when)
	}
}

func (r *alertRig) wantOpen(count int) {
	r.Helper()
	store, err := db.NewAlertStore(r.pool, r.driver)
	if err != nil {
		r.Fatal(err)
	}
	open, err := store.ListOpenAlerts(r.Context())
	if err != nil || len(open) != count {
		r.Fatalf("open alerts = %+v, %v, want %d", open, err, count)
	}
}
