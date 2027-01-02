package notify

import (
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func alertDelivery(event core.RequestEventType, name string) core.NotificationDelivery {
	delivery := problemDelivery(event, core.NotificationKindEmail)
	delivery.Personal, delivery.RecipientID = false, ""
	delivery.Payload = core.NotificationPayload{
		EventType: event, AlertID: audienceReport, AlertKind: core.AlertServiceFails, AlertSince: &audienceTime,
		Title: name, Reason: "unreachable", OccurredAt: audienceTime,
	}
	return delivery
}

func TestOP6AlertMessages(t *testing.T) {
	t.Parallel()
	since := audienceTime.UTC().Format("2006-01-02 15:04") + " UTC"
	for name, test := range map[string]struct {
		event         core.RequestEventType
		title         string
		subject, body string
	}{
		"opened":         {core.NotificationEventAlertOpened, "Films", "Service fails: Films", "Films has given no good answer since " + since + ". It cannot be reached."},
		"ended":          {core.NotificationEventAlertEnded, "Films", "Service works again: Films", "Films has worked for 15 minutes again. It failed first at " + since + "."},
		"without a name": {core.NotificationEventAlertOpened, "", "Service fails: A connected service", "A connected service has given no good answer since " + since + ". It cannot be reached."},
	} {
		store := &workerStore{delivery: alertDelivery(test.event, test.title)}
		message := deliverProblem(t, store, "https://bloom.example.test", false).message
		if message.Subject != test.subject || message.PlainBody != test.body || message.Recipient != "" || len(message.Mentions) != 0 || !store.completed {
			t.Errorf("%s = %+v", name, message)
		}
		if strings.Contains(message.PlainBody, "example.test") {
			t.Errorf("%s has an address: %s", name, message.PlainBody)
		}
	}
}

func TestOP6AChannelThatWantsNoAlertsAnyMoreGetsNoWaitingOne(t *testing.T) {
	t.Parallel()
	store, channel := &workerStore{delivery: alertDelivery(core.NotificationEventAlertOpened, "Films")}, &workerChannel{}
	worker := newTestWorker(t, audienceTime, store, channel, &workerMetrics{})
	worker.deps.Channels = settingsResolver{channel: channel, noAlerts: true}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if channel.sends != 0 || !store.terminal || store.healthSeen {
		t.Errorf("sends = %d, ended = %t", channel.sends, store.terminal)
	}
}

func TestOP5AlertMessagesOfIndexers(t *testing.T) {
	t.Parallel()
	since := audienceTime.UTC().Format("2006-01-02 15:04") + " UTC"
	for name, test := range map[string]struct {
		event         core.RequestEventType
		kind          core.AlertKind
		title         string
		subject, body string
	}{
		"none answers":      {core.NotificationEventAlertOpened, core.AlertNoIndexerAnswers, "All indexers", "No indexer answers", "None of your indexers has given a good answer since " + since + "."},
		"they answer again": {core.NotificationEventAlertEnded, core.AlertNoIndexerAnswers, "All indexers", "Indexers answer again", "At least one indexer has worked for 15 minutes again. None had since " + since + "."},
		"one fails":         {core.NotificationEventAlertOpened, core.AlertIndexerFails, "Alpha", "Indexer fails: Alpha", "Alpha has given no good answer since " + since + "."},
		"named like a host": {core.NotificationEventAlertEnded, core.AlertIndexerFails, "", "Indexer works again: An indexer", "An indexer has worked for 15 minutes again. It failed first at " + since + "."},
	} {
		delivery := alertDelivery(test.event, test.title)
		delivery.Payload.AlertKind, delivery.Payload.Reason = test.kind, "certificate"
		message := deliverProblem(t, &workerStore{delivery: delivery}, "", false).message
		if message.Subject != test.subject || message.PlainBody != test.body {
			t.Errorf("%s = %q, %q", name, message.Subject, message.PlainBody)
		}
	}
}

// The operator has to do something, so the message says what Bloom misses.
func TestAlertMessagesOfSitesWithADefinition(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]string{
		"missing_credentials":   " Bloom has no key for it any more.",
		"needs_cookie":          " It needs a new cookie of your browser.",
		"unreadable_definition": " This version of Bloom cannot use its definition.",
	} {
		delivery := alertDelivery(core.NotificationEventAlertOpened, "Alpha")
		delivery.Payload.AlertKind, delivery.Payload.Reason = core.AlertIndexerFails, reason
		if message := deliverProblem(t, &workerStore{delivery: delivery}, "", false).message; !strings.HasSuffix(message.PlainBody, want) {
			t.Errorf("%s = %q", reason, message.PlainBody)
		}
	}
}

func TestOP6BackupMessages(t *testing.T) {
	t.Parallel()
	since := audienceTime.UTC().Format("2006-01-02 15:04") + " UTC"
	for reason, test := range map[string]struct {
		event         core.RequestEventType
		subject, body string
	}{
		"directory_full": {core.NotificationEventAlertOpened, "Backup fails", "Bloom has made no good daily backup since " + since + ". The directory is full."},
		"too_old":        {core.NotificationEventAlertOpened, "Backup fails", "Bloom has made no good daily backup since " + since + ". The last good backup is older than two days."},
		"of_a_later_one": {core.NotificationEventAlertOpened, "Backup fails", "Bloom has made no good daily backup since " + since + "."},
		"":               {core.NotificationEventAlertEnded, "Backup works again", "Bloom makes daily backups again. They failed first at " + since + "."},
	} {
		delivery := alertDelivery(test.event, "Daily backup")
		delivery.Payload.AlertKind, delivery.Payload.Reason = core.AlertBackupFails, reason
		message := deliverProblem(t, &workerStore{delivery: delivery}, "https://bloom.example.test", false).message
		if message.Subject != test.subject || message.PlainBody != test.body {
			t.Errorf("%q = %q, %q", reason, message.Subject, message.PlainBody)
		}
	}
}

func TestOP6MessagesAboutStuckSends(t *testing.T) {
	t.Parallel()
	since := audienceTime.UTC().Format("2006-01-02 15:04") + " UTC"
	for name, test := range map[string]struct {
		event                        core.RequestEventType
		title, reason, subject, body string
	}{
		"refused":           {core.NotificationEventAlertOpened, "SAB", "refused", "Downloads are stuck: SAB", "Downloads for SAB have been stuck since " + since + ". It refused the last 3 releases."},
		"uncertain":         {core.NotificationEventAlertOpened, "SAB", "uncertain", "Downloads are stuck: SAB", "Downloads for SAB have been stuck since " + since + ". Bloom does not know whether the client took a release, and does not send it again by itself. Send it again, or give it up."},
		"takes nothing":     {core.NotificationEventAlertOpened, "SAB", "takes_nothing", "Downloads are stuck: SAB", "Downloads for SAB have been stuck since " + since + ". The client works, but a setting there stops every release. The download names it."},
		"of a later one":    {core.NotificationEventAlertOpened, "SAB", "other", "Downloads are stuck: SAB", "Downloads for SAB have been stuck since " + since + "."},
		"named like a host": {core.NotificationEventAlertOpened, "", "refused", "Downloads are stuck: a download client", "Downloads for a download client have been stuck since " + since + ". It refused the last 3 releases."},
		"ended":             {core.NotificationEventAlertEnded, "SAB", "refused", "Downloads are no longer stuck: SAB", "No download for SAB has been stuck for 15 minutes. The first one was stuck at " + since + "."},
	} {
		delivery := alertDelivery(test.event, test.title)
		delivery.Payload.AlertKind, delivery.Payload.Reason = core.AlertSendsStuck, test.reason
		message := deliverProblem(t, &workerStore{delivery: delivery}, "", false).message
		if message.Subject != test.subject || message.PlainBody != test.body {
			t.Errorf("%s = %q, %q", name, message.Subject, message.PlainBody)
		}
	}
}
