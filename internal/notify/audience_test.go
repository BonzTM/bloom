package notify

import (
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
