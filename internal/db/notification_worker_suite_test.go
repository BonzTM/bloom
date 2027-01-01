package db_test

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/notify"
	"github.com/BonzTM/bloom/internal/testutil"
)

// sentMessage is what one channel got from a worker.
type sentMessage struct {
	channelID string
	message   core.RenderedNotification
}

// workerChannels resolves channels from the store and records what is sent.
// onResolve runs after the worker claimed a message, and before it sends it.
type workerChannels struct {
	reader    core.NotificationChannelReader
	onResolve func(channelID string)
	sent      []sentMessage
}

type workerChannel struct {
	id       string
	kind     core.NotificationKind
	channels *workerChannels
}

func (c workerChannel) Kind() core.NotificationKind { return c.kind }
func (workerChannel) Probe(context.Context) error   { return nil }
func (c workerChannel) Send(_ context.Context, message core.RenderedNotification) error {
	c.channels.sent = append(c.channels.sent, sentMessage{channelID: c.id, message: message})
	return nil
}

func (c *workerChannels) Channel(ctx context.Context, id string) (core.NotificationRegistration, core.NotificationChannel, error) {
	record, err := c.reader.GetNotificationChannel(ctx, id)
	if c.onResolve != nil {
		c.onResolve(id)
	}
	return record.NotificationRegistration, workerChannel{id: id, kind: record.Kind, channels: c}, err
}

// to lists who got an own message through one channel.
func (c *workerChannels) to(channelID string) []string {
	var people []string
	for _, sent := range c.sent {
		if sent.channelID == channelID && sent.message.Recipient != "" {
			people = append(people, sent.message.Recipient)
		}
	}
	return people
}

type workerMetrics struct{}

func (workerMetrics) ObserveNotificationDelivery(string, string) {}
func (workerMetrics) SetNotificationOutboxDepth(int64)           {}

// pass runs one pass of a real worker on the store of the suite.
func (f *audienceFixture) pass(t *testing.T, clock *testutil.FakeClock, channels *workerChannels) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	channels.reader = f.stores.reader
	worker, err := notify.NewWorker(notify.WorkerConfig{Interval: time.Second, Retention: 24 * time.Hour, BatchSize: 100}, notify.WorkerDependencies{
		Events: f.stores.events, Store: f.stores.deliveries, Reader: f.stores.recent, Audience: f.audience, Reporters: f.audience,
		Maintenance: f.stores.maintenance, Channels: channels, Accounts: f.accounts, Clock: clock,
		Metrics: workerMetrics{}, Logger: slog.New(slog.DiscardHandler),
		Wait: func(context.Context, time.Duration) error { cancel(); return context.Canceled },
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err = worker.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// waitingEmails stores the message of one title for two people: the requester and
// a follower. It returns the email channel.
func (f *audienceFixture) waitingEmails(t *testing.T, name, discordID string) string {
	t.Helper()
	f.pass(t, testutil.NewFakeClock(f.at), &workerChannels{})
	mail := f.channel(t, core.NotificationKindEmail, core.RequestEventAvailable)
	follower := requestTestAccount(t, f.accounts, f.at, "worker-"+name).ID
	f.reach(t, follower, name+"@example.com", discordID)
	f.available(t, follower)
	return mail
}

// testLostLease has a worker that stands still after its claim. Its lease ends, and
// another worker sends the message.
func (f *audienceFixture) testLostLease(t *testing.T) {
	mail := f.waitingEmails(t, "slow", "80351110224678961")
	clock := testutil.NewFakeClock(f.at)
	other, slow := &workerChannels{}, &workerChannels{}
	slow.onResolve = func(channelID string) {
		if channelID != mail || len(other.sent) > 0 {
			return
		}
		var leased int
		if err := f.pool.QueryRowContext(t.Context(),
			"SELECT COUNT(*) FROM notification_messages WHERE channel_id = $1 AND lease_token <> ''", mail).Scan(&leased); err != nil || leased == 0 {
			return // the worker holds the shared message of the channel.
		}
		clock.Advance(time.Hour)
		f.pass(t, clock, other)
	}
	f.pass(t, clock, slow)
	both := []string{"requester@example.com", "slow@example.com"}
	if got := sortedIDs(other.to(mail)...); !slices.Equal(got, both) {
		t.Fatalf("the other worker sent to %v, want %v", got, both)
	}
	if got := slow.to(mail); len(got) != 0 {
		t.Errorf("the slow worker sent again to %v", got)
	}
	assertRowCount(t, f.pool, "SELECT COUNT(*) FROM notification_messages WHERE channel_id = $1 AND status = 'sent'", mail, 2)
}

// testOlderCleanup does what the cleanup of an older version does: it deletes an
// event without deliveries in the outbox that it knows.
func (f *audienceFixture) testOlderCleanup(t *testing.T) {
	mail := f.waitingEmails(t, "patient", "80351110224678962")
	shared, _ := f.deliveries(t, mail)
	execTestSQL(t, f.pool, "DELETE FROM notification_outbox WHERE event_id = $1", shared[0].EventID)
	execTestSQL(t, f.pool, "DELETE FROM notification_events WHERE id = $1", shared[0].EventID)
	clock, channels := testutil.NewFakeClock(f.at.Add(time.Hour)), &workerChannels{}
	f.pass(t, clock, channels)
	if got := sortedIDs(channels.to(mail)...); !slices.Equal(got, []string{"patient@example.com", "requester@example.com"}) {
		t.Fatalf("own emails after the older cleanup go to %v", got)
	}
	for _, sent := range channels.sent {
		named := sent.message.Payload.RequesterUsername != "" || sent.message.Payload.ActorUsername != ""
		if sent.channelID == mail && named != (sent.message.Recipient == "requester@example.com") {
			t.Errorf("message to %s names the requester: %t", sent.message.Recipient, named)
		}
	}
	// The cleanup of this version still removes what is finished.
	clock.Advance(48 * time.Hour)
	f.pass(t, clock, channels)
	assertRowCount(t, f.pool, "SELECT COUNT(*) FROM notification_messages WHERE channel_id = $1", mail, 0)
}

// testDisabledChannelCleanup has two channels with waiting emails that are older than
// the retention time. An older version disabled one of them, and does not know them.
func (f *audienceFixture) testDisabledChannelCleanup(t *testing.T) {
	disabled := f.waitingEmails(t, "disabled-channel", "80351110224678965")
	execTestSQL(t, f.pool, "UPDATE notification_channels SET enabled = FALSE WHERE id = $1", disabled)
	enabled := f.channel(t, core.NotificationKindEmail, core.RequestEventAvailable)
	f.available(t)
	const waiting = "SELECT COUNT(*) FROM notification_messages WHERE status = 'pending' AND channel_id = $1"
	for _, step := range []struct {
		before   time.Time
		disabled int
	}{{f.at, 2}, {f.at.Add(time.Hour), 0}} {
		if _, err := f.stores.maintenance.PruneNotificationDeliveries(t.Context(), step.before, 100); err != nil {
			t.Fatalf("PruneNotificationDeliveries: %v", err)
		}
		assertRowCount(t, f.pool, waiting, disabled, step.disabled)
		assertRowCount(t, f.pool, waiting, enabled, 1)
	}
}

// testLaterFixedRecipient adds the address of a person to the channel while their
// own email waits. They get both messages then.
func (f *audienceFixture) testLaterFixedRecipient(t *testing.T) {
	mail := f.waitingEmails(t, "added", "80351110224678963")
	record, err := f.stores.reader.GetNotificationChannel(t.Context(), mail)
	if err != nil {
		t.Fatalf("GetNotificationChannel: %v", err)
	}
	record.Settings.Recipients = append(record.Settings.Recipients, "added@example.com")
	if err = f.stores.writer.UpdateNotificationChannel(t.Context(), record); err != nil {
		t.Fatalf("UpdateNotificationChannel: %v", err)
	}
	channels := &workerChannels{}
	f.pass(t, testutil.NewFakeClock(f.at), channels)
	if got := sortedIDs(channels.to(mail)...); !slices.Equal(got, []string{"added@example.com", "requester@example.com"}) {
		t.Fatalf("own emails go to %v", got)
	}
}

// testTurns has more shared messages than one worker sends in a while.
func (f *audienceFixture) testTurns(t *testing.T) {
	mail := f.waitingEmails(t, "turns", "80351110224678964")
	for range 3 {
		f.channel(t, core.NotificationKindDiscord, core.RequestEventAvailable)
	}
	f.available(t)
	for range 2 {
		own := 0
		for range 2 {
			delivery, err := f.stores.deliveries.ClaimNotificationDelivery(t.Context(), core.NotificationLease{Token: mustID(t), ExpiresAt: f.at.Add(time.Minute)}, f.at)
			if err != nil {
				t.Fatalf("ClaimNotificationDelivery: %v", err)
			}
			if delivery.Personal && delivery.ChannelID == mail {
				own++
			}
		}
		if own != 1 {
			t.Fatalf("own emails in two claims = %d, want 1", own)
		}
	}
}
