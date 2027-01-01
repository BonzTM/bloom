package notify

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	audienceRecipient = "00000000-0000-4000-8000-000000000013"
	audienceEmail     = "mia@example.com"
	audienceDiscord   = "80351110224678912"
)

var audienceTime = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

func audienceDelivery(kind core.NotificationKind) core.NotificationDelivery {
	delivery := workerTestDelivery(audienceTime, 1)
	delivery.ChannelKind = kind
	delivery.Payload.RequesterUsername, delivery.Payload.ActorUsername = "alice", "alice"
	return delivery
}

// deliverAudience sends one stored message and returns what the channel got.
func deliverAudience(t *testing.T, store *workerStore) (*workerChannel, *workerMetrics, error) {
	t.Helper()
	channel, metrics := &workerChannel{}, &workerMetrics{}
	return channel, metrics, newTestWorker(t, audienceTime, store, channel, metrics).runOnce(t.Context())
}

func TestAC3SharedDiscordMessageNamesThePeopleWhoWantIt(t *testing.T) {
	t.Parallel()
	store := &workerStore{delivery: audienceDelivery(core.NotificationKindDiscord), mentions: []string{audienceDiscord}}
	channel, _, err := deliverAudience(t, store)
	if err != nil || !slices.Equal(channel.message.Mentions, []string{audienceDiscord}) || channel.message.Recipient != "" {
		t.Fatalf("message = %+v, %v", channel.message, err)
	}
	if !strings.Contains(channel.message.PlainBody, "alice") || !store.healthOK {
		t.Fatalf("body = %q, health = %t", channel.message.PlainBody, store.healthOK)
	}
}

func TestAC4SharedMessageDoesNotNameARequesterWhoTurnedItOff(t *testing.T) {
	t.Parallel()
	for _, kind := range []core.NotificationKind{core.NotificationKindDiscord, core.NotificationKindEmail, core.NotificationKindWebhook} {
		store := &workerStore{delivery: audienceDelivery(kind), optedOut: true}
		channel, _, err := deliverAudience(t, store)
		if err != nil || channel.sends != 1 {
			t.Fatalf("%s: the channel lost its message: %v", kind, err)
		}
		message := channel.message
		if strings.Contains(message.PlainBody+message.Subject, "alice") || message.Payload.RequesterUsername+message.Payload.ActorUsername != "" {
			t.Errorf("%s names the requester: %+v", kind, message)
		}
		if !strings.Contains(message.PlainBody, "Someone requested") {
			t.Errorf("%s body = %q", kind, message.PlainBody)
		}
	}
}

func TestAC3PersonalMessageGoesToThePersonAlone(t *testing.T) {
	t.Parallel()
	delivery := audienceDelivery(core.NotificationKindEmail)
	delivery.Personal, delivery.RecipientID = true, audienceRecipient
	store := &workerStore{delivery: delivery, email: audienceEmail}
	channel, _, err := deliverAudience(t, store)
	if err != nil || channel.message.Recipient != audienceEmail || len(channel.message.Mentions) != 0 || !store.completed {
		t.Fatalf("message = %+v, %v", channel.message, err)
	}
	if store.healthSeen {
		t.Error("a personal message changed the health of the channel")
	}
}

// The message may be sent already, so the worker must not touch it either.
func TestAC3LostLeaseSendsAndChangesNothing(t *testing.T) {
	t.Parallel()
	delivery := audienceDelivery(core.NotificationKindEmail)
	delivery.Personal, delivery.RecipientID = true, audienceRecipient
	store := &workerStore{delivery: delivery, email: audienceEmail, leaseLost: true}
	channel, _, err := deliverAudience(t, store)
	if !errors.Is(err, errLeaseLost) || channel.sends != 0 || store.completed || store.reason != "" || store.healthSeen {
		t.Fatalf("sends = %d, completed = %t, reason = %q, %v", channel.sends, store.completed, store.reason, err)
	}
}

func TestAC4RemovedContactEndsTheWaitingMessage(t *testing.T) {
	t.Parallel()
	delivery := audienceDelivery(core.NotificationKindEmail)
	delivery.Personal, delivery.RecipientID = true, audienceRecipient
	store := &workerStore{delivery: delivery, audience: core.ErrNotFound}
	channel, metrics, err := deliverAudience(t, store)
	if err != nil || channel.sends != 0 || !store.terminal || store.reason != recipientGoneReason || store.healthSeen {
		t.Fatalf("sends = %d, terminal = %t, reason = %q, health = %t, %v", channel.sends, store.terminal, store.reason, store.healthSeen, err)
	}
	if metrics.outcome != "dropped" {
		t.Fatalf("outcome = %q", metrics.outcome)
	}
}

func TestAudienceReadFailureRepeatsTheMessage(t *testing.T) {
	t.Parallel()
	for _, personal := range []bool{true, false} {
		delivery := audienceDelivery(core.NotificationKindDiscord)
		if personal {
			delivery.Personal, delivery.RecipientID = true, audienceRecipient
		}
		store := &workerStore{delivery: delivery, audience: errors.New("database is locked")}
		channel, metrics, err := deliverAudience(t, store)
		if err == nil || channel.sends != 0 || store.terminal || metrics.outcome != "retry" {
			t.Errorf("personal %t: sends = %d, terminal = %t, outcome = %q", personal, channel.sends, store.terminal, metrics.outcome)
		}
	}
}

// A message that an older version stored for the channel, or a playback message,
// keeps the address that it was stored with.
func TestAC4MessageAddressedEarlierStaysAsItWas(t *testing.T) {
	t.Parallel()
	delivery := audienceDelivery(core.NotificationKindDiscord)
	delivery.RecipientID = audienceRecipient
	store := &workerStore{delivery: delivery, optedOut: true, mentions: []string{audienceDiscord}}
	channel, _, err := deliverAudience(t, store)
	if err != nil || channel.message.Recipient != "" || len(channel.message.Mentions) != 0 || channel.message.Payload.RequesterUsername != "alice" {
		t.Fatalf("message = %+v, %v", channel.message, err)
	}
}

func TestAC4PlaybackTemplatesKeepEmptyNames(t *testing.T) {
	t.Parallel()
	message, err := RenderMessage(core.NotificationPayload{
		EventType: core.NotificationEventPlaybackSessionStarted, WatchID: audienceRecipient, MediaServerID: audienceRecipient,
		MediaUserID: "u", MediaUsername: "mia", ItemID: "i", ItemName: "Heat", OccurredAt: audienceTime,
	}, core.NotificationSettings{BodyTemplate: "{{.MediaUser}} {{.Requester}}{{.Actor}}plays {{.Item}}"})
	if err != nil || message.PlainBody != "mia plays Heat" {
		t.Fatalf("body = %q, %v", message.PlainBody, err)
	}
}

type settingsResolver struct {
	channel  *workerChannel
	settings core.NotificationSettings
	// silent says that the operator turned problem reports off.
	silent, noAlerts bool
}

func (r settingsResolver) Channel(context.Context, string) (core.NotificationRegistration, core.NotificationChannel, error) {
	return core.NotificationRegistration{Settings: r.settings, ProblemReports: !r.silent, HealthAlerts: !r.noAlerts}, r.channel, nil
}

const audienceReport = "00000000-0000-4000-8000-000000000014"

func problemDelivery(event core.RequestEventType, kind core.NotificationKind) core.NotificationDelivery {
	delivery := core.NotificationDelivery{
		ID: "00000000-0000-4000-8000-000000000010", ChannelID: "00000000-0000-4000-8000-000000000011",
		ChannelKind: kind, EventType: event, Status: core.NotificationPending, Attempts: 1, LeaseToken: "00000000-0000-4000-8000-000000000012",
		Payload: core.NotificationPayload{
			EventType: event, ReportID: audienceReport, Title: "Heat", Kind: core.MediaKindMovie, OccurredAt: audienceTime,
		},
	}
	if event == core.NotificationEventProblemResolved {
		delivery.Personal, delivery.RecipientID = true, audienceRecipient
	}
	return delivery
}

// problemReporterNow allows both contacts, and their report is resolved.
func problemReporterNow() core.ProblemReporter {
	return core.ProblemReporter{Email: audienceEmail, DiscordID: audienceDiscord, ResolvedAt: new(audienceTime)}
}

func deliverProblem(t *testing.T, store *workerStore, publicURL string, silent bool) *workerChannel {
	t.Helper()
	channel := &workerChannel{}
	worker := newTestWorker(t, audienceTime, store, channel, &workerMetrics{})
	worker.config.PublicURL = publicURL
	// Templates of a channel are written for requests, and the reporter can also be
	// a fixed recipient: this message goes to nobody else.
	worker.deps.Channels = settingsResolver{channel: channel, silent: silent, settings: core.NotificationSettings{
		SubjectTemplate: "{{.Requester}}", BodyTemplate: "{{.Requester}} asked", Recipients: []string{audienceEmail},
	}}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	return channel
}

func TestAC6ProblemMessagesHaveTheTitleAndALink(t *testing.T) {
	t.Parallel()
	const origin, link = "https://bloom.example.test", "\n\nhttps://bloom.example.test/problem-reports/" + audienceReport
	for name, test := range map[string]struct {
		event     core.RequestEventType
		kind      core.NotificationKind
		publicURL string
		recipient string
		mentions  []string
		body      string
	}{
		"to the channel": {
			core.NotificationEventProblemReported, core.NotificationKindDiscord, origin, "", nil,
			"Somebody reported a problem with Heat." + link,
		},
		"without a public address": {
			core.NotificationEventProblemReported, core.NotificationKindDiscord, "", "", nil, "Somebody reported a problem with Heat.",
		},
		"to the address of the reporter": {
			core.NotificationEventProblemResolved, core.NotificationKindEmail, origin, audienceEmail, nil,
			"The problem that you reported with Heat is resolved." + link,
		},
		"as a mention of the reporter": {
			core.NotificationEventProblemResolved, core.NotificationKindDiscord, origin, "",
			[]string{audienceDiscord},
			"The problem that you reported with Heat is resolved." + link,
		},
	} {
		store := &workerStore{delivery: problemDelivery(test.event, test.kind), reporter: problemReporterNow()}
		message := deliverProblem(t, store, test.publicURL, false).message
		if message.PlainBody != test.body || message.Recipient != test.recipient || !slices.Equal(message.Mentions, test.mentions) || !store.completed {
			t.Errorf("%s = %+v", name, message)
		}
	}
}

// Everything here changed after the message was stored, or while it was leased.
func TestAC6MessageAboutTheEndIsDroppedWhenItIsNotTrueAnyMore(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		kind   core.NotificationKind
		change func(*core.ProblemReporter)
		err    error
	}{
		"opened again":               {core.NotificationKindEmail, func(r *core.ProblemReporter) { r.ResolvedAt = nil }, nil},
		"resolved again since":       {core.NotificationKindEmail, func(r *core.ProblemReporter) { r.ResolvedAt = new(audienceTime.Add(time.Minute)) }, nil},
		"address removed":            {core.NotificationKindEmail, func(r *core.ProblemReporter) { r.Email = "" }, nil},
		"mention turned off":         {core.NotificationKindDiscord, func(r *core.ProblemReporter) { r.DiscordID = "" }, nil},
		"report of a deleted person": {core.NotificationKindEmail, func(*core.ProblemReporter) {}, core.ErrNotFound},
	} {
		reporter := problemReporterNow()
		test.change(&reporter)
		store := &workerStore{delivery: problemDelivery(core.NotificationEventProblemResolved, test.kind), reporter: reporter, audience: test.err}
		if channel := deliverProblem(t, store, "", false); channel.sends != 0 || !store.terminal || store.healthSeen {
			t.Errorf("%s: sends = %d, terminal = %t", name, channel.sends, store.terminal)
		}
	}
}

// The operator can turn problem reports off while a message waits. The email of the
// reporter does not depend on that setting of the channel.
func TestAC6ChannelWithoutProblemReportsGetsNoWaitingMessage(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		event core.RequestEventType
		kind  core.NotificationKind
		sends int
	}{
		"new report":          {core.NotificationEventProblemReported, core.NotificationKindDiscord, 0},
		"mention":             {core.NotificationEventProblemResolved, core.NotificationKindDiscord, 0},
		"own email (control)": {core.NotificationEventProblemResolved, core.NotificationKindEmail, 1},
	} {
		store := &workerStore{delivery: problemDelivery(test.event, test.kind), reporter: problemReporterNow()}
		channel := deliverProblem(t, store, "", true)
		if channel.sends != test.sends || store.terminal == (test.sends == 1) || store.healthSeen {
			t.Errorf("%s: sends = %d, ended = %t", name, channel.sends, store.terminal)
		}
	}
}
