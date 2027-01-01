package db_test

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// olderClaim is the choice of the version before alerts, from its query file. It must
// find no message about an alert, and a message about a problem as its control.
const olderClaim = `SELECT COUNT(*) FROM notification_messages AS candidate
JOIN notification_channels AS channel ON channel.id = candidate.channel_id
WHERE candidate.status = 'pending' AND (candidate.event_id IS NOT NULL OR candidate.event_type IN ('problem.reported', 'problem.resolved'))
  AND channel.id = $1 AND channel.enabled = TRUE AND channel.deleted_at IS NULL`

type alertFixture struct {
	*testing.T
	pool   *sql.DB
	store  db.AlertStorage
	stores notificationStores
	at     time.Time
	holder string
}

func runAlertEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	store, err := db.NewAlertStore(pool, driver)
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, events, deliveries, recent, maintenance, err := db.NewNotificationStores(pool, driver)
	if err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func(alertFixture){
		"OP-6 only the process with the watch writes": testAlertWatch,
		"OP-6 a dropped alert takes its messages":     testAlertDropped,
		"OP-18 an older version finds no alert":       testAlertOlderClaim,
		"OP-6 alerts are off for an existing channel": testAlertsOff,
		"OP-6 a channel never gets only the end":      testAlertsTurnedOffAndOn,
	} {
		t.Run(name, func(t *testing.T) {
			run(alertFixture{t, pool, store, notificationStores{reader, writer, events, deliveries, recent, maintenance}, time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC), mustID(t)})
		})
	}
}

func (f alertFixture) take() {
	f.Helper()
	watch, err := f.store.AlertWatch(f.Context())
	if err != nil {
		f.Fatal(err)
	}
	if taken, err := f.store.PassAlertWatch(f.Context(), watch, f.holder); err != nil || !taken {
		f.Fatalf("PassAlertWatch = %t, %v", taken, err)
	}
}

func (f alertFixture) alert() core.Alert {
	f.Helper()
	id := mustID(f.T)
	return core.Alert{ID: id, Kind: core.AlertServiceFails, Subject: id, Name: "Films", Reason: "unreachable", Since: f.at, OpenedAt: &f.at, Counted: 1500 * time.Millisecond}
}

func (f alertFixture) apply(changes ...core.AlertChange) error {
	return f.store.UpdateAlerts(f.Context(), f.holder, f.at, true, func([]core.Alert) ([]core.AlertChange, error) { return changes, nil })
}

func (f alertFixture) open(id string) *core.Alert {
	f.Helper()
	alerts, err := f.store.ListOpenAlerts(f.Context())
	if err != nil {
		f.Fatal(err)
	}
	for _, alert := range alerts {
		if alert.ID == id {
			return &alert
		}
	}
	return nil
}

func (f alertFixture) channel(wants bool) core.NotificationRecord {
	f.Helper()
	record := notificationRecord(f.T, "alerts "+mustID(f.T), true, core.RequestEventFailed, f.at)
	record.HealthAlerts = wants
	if err := f.stores.writer.CreateNotificationChannel(f.Context(), record); err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { execTestSQL(f.T, f.pool, "DELETE FROM notification_channels WHERE id = $1", record.ID) })
	return record
}

func (f alertFixture) messages(channelID string) []core.NotificationDelivery {
	f.Helper()
	found, err := f.stores.recent.ListNotificationDeliveries(f.Context(), channelID, nil, 10)
	if err != nil {
		f.Fatal(err)
	}
	return found
}

func testAlertWatch(f alertFixture) {
	alert := f.alert()
	if err := f.apply(core.AlertChange{Alert: alert}); !errors.Is(err, core.ErrAlertWatchLost) || f.open(alert.ID) != nil {
		f.Fatalf("a change without the watch = %v", err)
	}
	f.take()
	seen, err := f.store.AlertWatch(f.Context())
	if err != nil {
		f.Fatal(err)
	}
	if err := f.apply(core.AlertChange{Alert: alert}); err != nil {
		f.Fatal(err)
	}
	stored := f.open(alert.ID)
	if stored == nil || !stored.Since.Equal(f.at) || stored.Counted != alert.Counted || stored.Name != "Films" || stored.Reason != "unreachable" {
		f.Errorf("stored alert = %+v", stored)
	}
	// The holder moved since it was seen, so nobody can take the watch with an old look.
	if taken, err := f.store.PassAlertWatch(f.Context(), seen, mustID(f.T)); err != nil || taken {
		f.Errorf("taken with an old look = %t, %v", taken, err)
	}
	if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertDrop}); err != nil || f.open(alert.ID) != nil {
		f.Errorf("drop = %v", err)
	}
}

func testAlertDropped(f alertFixture) {
	f.take()
	channel, alert := f.channel(true), f.alert()
	if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertOpen}); err != nil {
		f.Fatal(err)
	}
	if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertDrop}); err != nil {
		f.Fatal(err)
	}
	found := f.messages(channel.ID)
	if len(found) != 1 || found[0].Status != core.NotificationFailed || found[0].Attempts != 0 {
		f.Errorf("messages of a dropped alert = %+v", found)
	}
}

func testAlertOlderClaim(f alertFixture) {
	f.take()
	channel, alert := f.channel(true), f.alert()
	if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertOpen}); err != nil {
		f.Fatal(err)
	}
	if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertEnd}); err != nil {
		f.Fatal(err)
	}
	if found := f.messages(channel.ID); len(found) != 2 {
		f.Fatalf("messages = %+v", found)
	}
	count := func() (found int) {
		if err := f.pool.QueryRowContext(f.Context(), olderClaim, channel.ID).Scan(&found); err != nil {
			f.Fatal(err)
		}
		return found
	}
	if got := count(); got != 0 {
		f.Errorf("an older version finds %d messages about alerts", got)
	}
	execTestSQL(f.T, f.pool, "UPDATE notification_messages SET event_type = 'problem.reported' WHERE channel_id = $1 AND event_type = 'alert.ended'", channel.ID)
	if got := count(); got != 1 {
		f.Errorf("the control finds %d messages, want 1", got)
	}
}

func testAlertsOff(f alertFixture) {
	f.take()
	channel, alert := f.channel(false), f.alert()
	if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertOpen}); err != nil {
		f.Fatal(err)
	}
	stored, err := f.stores.reader.GetNotificationChannel(f.Context(), channel.ID)
	if err != nil || stored.HealthAlerts || len(f.messages(channel.ID)) != 0 {
		f.Errorf("channel without the choice = %+v, %v", stored.HealthAlerts, err)
	}
	if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertDrop}); err != nil {
		f.Fatal(err)
	}
}

// testAlertsTurnedOffAndOn changes a channel between the two messages, and back.
func testAlertsTurnedOffAndOn(f alertFixture) {
	f.take()
	for _, test := range []struct {
		name   string
		sent   bool // the first message reached the channel before the change
		change func(*core.NotificationRecord)
		ended  bool
	}{
		{"no change", true, func(*core.NotificationRecord) {}, true},
		{"alerts off before the first message", false, func(c *core.NotificationRecord) { c.HealthAlerts = false }, false},
		{"alerts off after the first message", true, func(c *core.NotificationRecord) { c.HealthAlerts = false }, false},
		{"disabled before the first message", false, func(c *core.NotificationRecord) { c.Enabled = false }, false},
		{"disabled after the first message", true, func(c *core.NotificationRecord) { c.Enabled = false }, true},
	} {
		channel, alert := f.channel(true), f.alert()
		if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertOpen}); err != nil {
			f.Fatal(err)
		}
		if test.sent {
			execTestSQL(f.T, f.pool, "UPDATE notification_messages SET status = 'sent' WHERE channel_id = $1", channel.ID)
		}
		changed := channel
		test.change(&changed)
		for _, version := range []core.NotificationRecord{changed, channel} {
			if err := f.stores.writer.UpdateNotificationChannel(f.Context(), version); err != nil {
				f.Fatal(err)
			}
		}
		if err := f.apply(core.AlertChange{Alert: alert, Step: core.AlertEnd}); err != nil {
			f.Fatal(err)
		}
		ended := slices.ContainsFunc(f.messages(channel.ID), func(d core.NotificationDelivery) bool {
			return d.EventType == core.NotificationEventAlertEnded
		})
		if ended != test.ended {
			f.Errorf("%s: a message about the end = %t, want %t", test.name, ended, test.ended)
		}
		opening := slices.ContainsFunc(f.messages(channel.ID), func(d core.NotificationDelivery) bool {
			return d.EventType == core.NotificationEventAlertOpened && d.Status == core.NotificationPending
		})
		if opening {
			f.Errorf("%s: the first message still waits", test.name)
		}
	}
}
