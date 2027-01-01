package db_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

type audienceFixture struct {
	stores    notificationStores
	audience  core.NotificationAudienceReader
	contacts  core.AccountContactStore
	choices   core.NotificationPreferenceStore
	titles    core.TitleSubscriptionStore
	requests  core.RequestWriter
	requester string
	profileID string
	accounts  core.AccountStore
	pool      *sql.DB
	driver    config.Driver
	at        time.Time
	next      int
}

func runNotificationAudienceTests(
	t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore, stores notificationStores,
) {
	t.Helper()
	at := core.NormalizeTime(time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC))
	f := &audienceFixture{stores: stores, accounts: accounts, pool: pool, driver: driver, at: at}
	var err error
	if f.audience, err = db.NewNotificationAudienceReader(pool, driver); err != nil {
		t.Fatalf("NewNotificationAudienceReader: %v", err)
	}
	if f.contacts, err = db.NewAccountContactStore(pool, driver); err != nil {
		t.Fatalf("NewAccountContactStore: %v", err)
	}
	if f.choices, f.titles, err = db.NewNotificationRoutingStore(pool, driver); err != nil {
		t.Fatalf("NewNotificationRoutingStore: %v", err)
	}
	f.requests, f.requester, f.profileID = notificationRequestWriter(t, pool, driver, accounts, at)
	drainNotificationEvents(t, stores.events, at)
	f.reach(t, f.requester, "requester@example.com", "80351110224678901")
	t.Run("AC-3 one message for each channel and one email for each person", f.testRouting)
	t.Run("AC-3 a fixed recipient does not get the message twice", f.testFixedRecipient)
	t.Run("AC-14 a message of a newer version waits for it", f.testNewerMessage)
	t.Run("AC-3 a worker that lost its lease does not send", f.testLostLease)
	t.Run("AC-14 a waiting message survives the cleanup of an older version", f.testOlderCleanup)
	t.Run("AC-14 old messages of a disabled channel are removed", f.testDisabledChannelCleanup)
	t.Run("AC-3 a later fixed recipient still gets the own email", f.testLaterFixedRecipient)
	t.Run("AC-3 own emails do not wait for the shared queue", f.testTurns)
	t.Run("a channel stays while an own email is being sent", f.testLeasedMessage)
	t.Run("AC-4 a choice or a missing contact leaves the channel its message", f.testSilentPeople)
	t.Run("AC-4 a playback message still needs the permission of each person", f.testPlayback)
}

func (f *audienceFixture) reach(t *testing.T, accountID, email, discordID string) {
	t.Helper()
	if email != "" {
		if err := f.contacts.ConfirmEmail(t.Context(), accountID, enterEmail(t, f.contacts, accountID, email, f.at), f.at); err != nil {
			t.Fatalf("ConfirmEmail: %v", err)
		}
	}
	if err := f.contacts.SetDiscordID(t.Context(), accountID, discordID, f.at); err != nil {
		t.Fatalf("SetDiscordID: %v", err)
	}
}

func (f *audienceFixture) turnOff(t *testing.T, accountID string) {
	t.Helper()
	if err := f.choices.ReplaceNotificationPreferences(t.Context(), accountID, completeNotificationPreferences(false)); err != nil {
		t.Fatalf("ReplaceNotificationPreferences: %v", err)
	}
}

func (f *audienceFixture) channel(t *testing.T, kind core.NotificationKind, event core.RequestEventType) string {
	t.Helper()
	record := notificationRecord(t, string(kind)+" "+mustID(t), true, event, f.at)
	record.Kind = kind
	if kind == core.NotificationKindEmail {
		record.Target = "mail.example.com"
		record.Settings = core.NotificationSettings{
			SMTPPort: 587, TLSMode: core.NotificationTLSStartTLS, AuthMode: core.NotificationAuthPlain,
			Username: "bloom", FromAddress: "bloom@example.com", Recipients: []string{"team@example.com"},
		}
	}
	if err := f.stores.writer.CreateNotificationChannel(t.Context(), record); err != nil {
		t.Fatalf("CreateNotificationChannel: %v", err)
	}
	t.Cleanup(func() {
		// The context of the test is already cancelled here.
		if err := f.stores.writer.DeleteNotificationChannel(context.Background(), record.ID, f.at); err != nil {
			t.Errorf("DeleteNotificationChannel: %v", err)
		}
	})
	return record.ID
}

// available makes one title of the requester available to these followers.
func (f *audienceFixture) available(t *testing.T, followers ...string) {
	t.Helper()
	f.next++
	request := requestFixture(t, f.requester, f.profileID, strconv.Itoa(7700+f.next), f.at)
	for _, accountID := range followers {
		if err := f.titles.SubscribeTitle(t.Context(), core.TitleSubscription{
			AccountID: accountID, Provider: request.Provider, ProviderID: request.ProviderID, CreatedAt: f.at,
		}); err != nil {
			t.Fatalf("SubscribeTitle: %v", err)
		}
	}
	fulfilRequestForNotification(t, f.requests, request, f.requester, f.at)
	fanOutAllNotificationEvents(t, f.stores.events, f.at)
}

func (f *audienceFixture) deliveries(t *testing.T, channelID string) (shared []core.NotificationDelivery, personal []string) {
	t.Helper()
	rows, err := f.stores.recent.ListNotificationDeliveries(t.Context(), channelID, nil, 50)
	if err != nil {
		t.Fatalf("ListNotificationDeliveries: %v", err)
	}
	for _, row := range rows {
		if row.Personal {
			personal = append(personal, row.RecipientID)
			continue
		}
		shared = append(shared, row)
	}
	slices.Sort(personal)
	return shared, personal
}

func sortedIDs(ids ...string) []string {
	slices.Sort(ids)
	return ids
}

func (f *audienceFixture) testRouting(t *testing.T) {
	discord := f.channel(t, core.NotificationKindDiscord, core.RequestEventAvailable)
	mails := []string{
		f.channel(t, core.NotificationKindEmail, core.RequestEventAvailable),
		f.channel(t, core.NotificationKindEmail, core.RequestEventAvailable),
	}
	follower := requestTestAccount(t, f.accounts, f.at, "audience-follower").ID
	f.reach(t, follower, "follower@example.com", "80351110224678902")
	f.reach(t, requestTestAccount(t, f.accounts, f.at, "audience-stranger").ID, "stranger@example.com", "80351110224678903")
	f.available(t, follower)

	shared, personal := f.deliveries(t, discord)
	if len(shared) != 1 || shared[0].RecipientID != "" || len(personal) != 0 || shared[0].Payload.RequesterUsername == "" {
		t.Fatalf("Discord deliveries = %+v, %v", shared, personal)
	}
	mentions, err := f.audience.NotificationMentions(t.Context(), shared[0].EventID, core.MaxNotificationMentions)
	if err != nil || !slices.Equal(mentions, []string{"80351110224678901", "80351110224678902"}) {
		t.Fatalf("mentions = %v, %v", mentions, err)
	}
	var people []string
	for _, mail := range mails {
		mailShared, mailPersonal := f.deliveries(t, mail)
		if len(mailShared) != 1 {
			t.Fatalf("email channel has %d shared messages", len(mailShared))
		}
		people = append(people, mailPersonal...)
	}
	if !slices.Equal(sortedIDs(people...), sortedIDs(f.requester, follower)) {
		t.Fatalf("own emails go to %v, want the requester and the follower once", people)
	}
	email, err := f.audience.PersonalNotificationEmail(t.Context(), follower, core.RequestEventAvailable)
	if err != nil || email != "follower@example.com" {
		t.Fatalf("follower address = %q, %v", email, err)
	}
	// An older version sends every row of its outbox to the whole channel.
	assertRowCount(t, f.pool, "SELECT COUNT(*) FROM notification_outbox WHERE recipient_account_id IS NOT NULL AND event_id = $1", shared[0].EventID, 0)
	f.assertChangesWhileWaiting(t, shared[0].EventID, follower)
}

// testFixedRecipient has one person whose address the second channel already has.
func (f *audienceFixture) testFixedRecipient(t *testing.T) {
	mails := []string{
		f.channel(t, core.NotificationKindEmail, core.RequestEventAvailable),
		f.channel(t, core.NotificationKindEmail, core.RequestEventAvailable),
	}
	fixed := requestTestAccount(t, f.accounts, f.at, "audience-fixed").ID
	f.reach(t, fixed, "Team@Example.com", "80351110224678931")
	control := requestTestAccount(t, f.accounts, f.at, "audience-single").ID
	f.reach(t, control, "single@example.com", "80351110224678932")
	f.available(t, fixed, control)
	var people []string
	for _, mail := range mails {
		shared, personal := f.deliveries(t, mail)
		if len(shared) != 1 {
			t.Fatalf("shared messages = %d", len(shared))
		}
		people = append(people, personal...)
	}
	if slices.Contains(people, fixed) || !slices.Contains(people, control) {
		t.Fatalf("own emails = %v; want the control and not the fixed recipient", people)
	}
}

// testNewerMessage has what a newer version left behind before the operator went
// back to this one. It must not stop the messages of this version.
func (f *audienceFixture) testNewerMessage(t *testing.T) {
	mail := f.channel(t, core.NotificationKindEmail, core.RequestEventAvailable)
	id := mustID(t)
	execTestSQL(t, f.pool, `INSERT INTO notification_messages (
        id, channel_id, channel_kind, event_type, payload_json, status, next_attempt_at, created_at, updated_at)
        SELECT $1, id, kind, 'later.event', '{}', 'pending', created_at, created_at, updated_at FROM notification_channels WHERE id = $2`, id, mail)
	follower := requestTestAccount(t, f.accounts, f.at, "audience-newer").ID
	f.reach(t, follower, "newer@example.com", "80351110224678951")
	f.available(t, follower)
	sent := 0
	for range 500 {
		delivery, err := f.stores.deliveries.ClaimNotificationDelivery(t.Context(), core.NotificationLease{Token: mustID(t), ExpiresAt: f.at.Add(time.Minute)}, f.at)
		if errors.Is(err, core.ErrNotFound) {
			break
		}
		if err != nil {
			t.Fatalf("ClaimNotificationDelivery: %v", err)
		}
		if err = f.stores.deliveries.CompleteNotificationDelivery(t.Context(), delivery.ID, delivery.LeaseToken, f.at); err != nil {
			t.Fatalf("CompleteNotificationDelivery: %v", err)
		}
		if delivery.Personal && delivery.RecipientID == follower {
			sent++
		}
	}
	if _, personal := f.deliveries(t, mail); sent != 1 || !slices.Contains(personal, follower) {
		t.Fatalf("own emails sent = %d, in the log: %v", sent, personal)
	}
	assertRowCount(t, f.pool, "SELECT COUNT(*) FROM notification_messages WHERE id = $1 AND status = 'pending' AND attempts = 0", id, 1)
}

// testLeasedMessage removes a channel while its own email is being sent.
func (f *audienceFixture) testLeasedMessage(t *testing.T) {
	record := notificationRecord(t, "Leaving "+mustID(t), true, core.RequestEventAvailable, f.at)
	record.Kind, record.Target = core.NotificationKindEmail, "mail.example.com"
	record.Settings = core.NotificationSettings{
		SMTPPort: 587, TLSMode: core.NotificationTLSStartTLS, AuthMode: core.NotificationAuthPlain,
		Username: "bloom", FromAddress: "bloom@example.com", Recipients: []string{"team@example.com"},
	}
	if err := f.stores.writer.CreateNotificationChannel(t.Context(), record); err != nil {
		t.Fatalf("CreateNotificationChannel: %v", err)
	}
	follower := requestTestAccount(t, f.accounts, f.at, "audience-leased").ID
	f.reach(t, follower, "leased@example.com", "80351110224678941")
	f.available(t, follower)
	var leased []core.NotificationDelivery
	for range 500 {
		delivery, err := f.stores.deliveries.ClaimNotificationDelivery(t.Context(), core.NotificationLease{Token: mustID(t), ExpiresAt: f.at.Add(time.Minute)}, f.at)
		if errors.Is(err, core.ErrNotFound) {
			break
		}
		if err != nil {
			t.Fatalf("ClaimNotificationDelivery: %v", err)
		}
		if delivery.Personal && delivery.ChannelID == record.ID {
			leased = append(leased, delivery)
			continue
		}
		if err = f.stores.deliveries.CompleteNotificationDelivery(t.Context(), delivery.ID, delivery.LeaseToken, f.at); err != nil {
			t.Fatalf("CompleteNotificationDelivery: %v", err)
		}
	}
	if len(leased) == 0 {
		t.Fatal("no own email was leased")
	}
	if err := f.stores.writer.DeleteNotificationChannel(t.Context(), record.ID, f.at); err != nil {
		t.Fatalf("DeleteNotificationChannel: %v", err)
	}
	for _, want := range []int{1, 0} {
		if _, err := f.stores.maintenance.DeleteTombstonedNotificationChannels(t.Context(), f.at, 100); err != nil {
			t.Fatalf("DeleteTombstonedNotificationChannels: %v", err)
		}
		assertRowCount(t, f.pool, "SELECT COUNT(*) FROM notification_channels WHERE id = $1", record.ID, want)
		if want == 0 {
			break
		}
		for _, own := range leased {
			if err := f.stores.deliveries.CompleteNotificationDelivery(t.Context(), own.ID, own.LeaseToken, f.at); err != nil {
				t.Fatalf("complete a leased message: %v", err)
			}
		}
	}
}

// assertChangesWhileWaiting removes the contact after the message was stored.
func (f *audienceFixture) assertChangesWhileWaiting(t *testing.T, eventID, follower string) {
	t.Helper()
	if err := f.contacts.RemoveEmail(t.Context(), follower, f.at); err != nil {
		t.Fatalf("RemoveEmail: %v", err)
	}
	if _, err := f.audience.PersonalNotificationEmail(t.Context(), follower, core.RequestEventAvailable); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("target after removal = %v, want not found", err)
	}
	if err := f.contacts.SetDiscordID(t.Context(), follower, "", f.at); err != nil {
		t.Fatalf("SetDiscordID: %v", err)
	}
	mentions, err := f.audience.NotificationMentions(t.Context(), eventID, core.MaxNotificationMentions)
	if err != nil || !slices.Equal(mentions, []string{"80351110224678901"}) {
		t.Fatalf("mentions after removal = %v, %v", mentions, err)
	}
}

func (f *audienceFixture) testSilentPeople(t *testing.T) {
	discord := f.channel(t, core.NotificationKindDiscord, core.RequestEventAvailable)
	mail := f.channel(t, core.NotificationKindEmail, core.RequestEventAvailable)
	control := requestTestAccount(t, f.accounts, f.at, "audience-control").ID
	f.reach(t, control, "control@example.com", "80351110224678911")
	off := requestTestAccount(t, f.accounts, f.at, "audience-off").ID
	f.reach(t, off, "off@example.com", "80351110224678912")
	f.turnOff(t, off)
	waiting := requestTestAccount(t, f.accounts, f.at, "audience-waiting").ID
	enterEmail(t, f.contacts, waiting, "waiting@example.com", f.at)
	disabled := requestTestAccount(t, f.accounts, f.at, "audience-disabled").ID
	f.reach(t, disabled, "disabled@example.com", "80351110224678913")
	execTestSQL(t, f.pool, "UPDATE accounts SET disabled = TRUE WHERE id = $1", disabled)
	f.turnOff(t, f.requester)
	f.available(t, control, off, waiting, disabled)

	shared, _ := f.deliveries(t, discord)
	mailShared, personal := f.deliveries(t, mail)
	if len(shared) != 1 || len(mailShared) != 1 || !slices.Equal(personal, []string{control}) {
		t.Fatalf("Discord %d, mail %d, own emails %v; want 1, 1, and the control", len(shared), len(mailShared), personal)
	}
	// An older version sends the stored payload as it is.
	for _, message := range []core.NotificationDelivery{shared[0], mailShared[0]} {
		if message.Payload.RequesterUsername+message.Payload.ActorUsername != "" {
			t.Errorf("the stored message names a requester who turned it off: %+v", message.Payload)
		}
	}
	mentions, err := f.audience.NotificationMentions(t.Context(), shared[0].EventID, core.MaxNotificationMentions)
	if err != nil || !slices.Equal(mentions, []string{"80351110224678911"}) {
		t.Fatalf("mentions = %v, %v", mentions, err)
	}
	optedOut, err := f.audience.NotificationRequesterOptedOut(t.Context(), shared[0].EventID)
	if err != nil || !optedOut {
		t.Fatalf("requester opted out = %t, %v", optedOut, err)
	}
	for _, accountID := range []string{off, waiting, disabled} {
		if _, err := f.audience.PersonalNotificationEmail(t.Context(), accountID, core.RequestEventAvailable); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("silent person has a target: %v", err)
		}
	}
}

func (f *audienceFixture) testPlayback(t *testing.T) {
	discord := f.channel(t, core.NotificationKindDiscord, core.NotificationEventPlaybackSessionStarted)
	mail := f.channel(t, core.NotificationKindEmail, core.NotificationEventPlaybackSessionStarted)
	wants := requestTestAccount(t, f.accounts, f.at, "audience-watcher").ID
	f.reach(t, wants, "watcher@example.com", "80351110224678921")
	off := requestTestAccount(t, f.accounts, f.at, "audience-private").ID
	f.reach(t, off, "private@example.com", "80351110224678922")
	f.turnOff(t, off)
	for _, accountID := range []string{off, wants} {
		f.playback(t, accountID)
	}
	for _, channelID := range []string{discord, mail} {
		shared, personal := f.deliveries(t, channelID)
		if len(shared) != 1 || shared[0].RecipientID != wants || len(personal) != 0 {
			t.Fatalf("playback deliveries = %+v, %v; want one for the person who allows it", shared, personal)
		}
	}
}

func (f *audienceFixture) playback(t *testing.T, accountID string) {
	t.Helper()
	eventID, stamp := mustID(t), any(f.at)
	if f.driver == config.DriverSQLite {
		stamp = f.at.Format("2006-01-02T15:04:05.000000Z")
	}
	watch := `{"watch_id":"` + eventID + `","media_server_id":"` + eventID + `","media_user_id":"u","item_id":"i","item_name":"Heat"}`
	execTestSQL(t, f.pool, `INSERT INTO notification_events (id, event_type, request_id, requester_id, actor_id, media_kind, title,
        request_status, reason, source_payload_json, event_sequence, occurred_at, created_at)
        VALUES ($1, 'playback.session_started', $1, '00000000-0000-4000-8000-000000000000', 'system', 'movie', 'Heat',
        'available', '', $2, 0, $3, $3)`, eventID, watch, stamp)
	execTestSQL(t, f.pool, "INSERT INTO notification_event_recipients (event_id, account_id) VALUES ($1, $2)", eventID, accountID)
	payload := core.NotificationPayload{
		EventType: core.NotificationEventPlaybackSessionStarted, WatchID: eventID, MediaServerID: eventID,
		MediaUserID: "u", ItemID: "i", ItemName: "Heat", OccurredAt: f.at,
	}
	if _, err := f.stores.events.FanOutNotificationEvent(t.Context(), eventID, payload, f.at); err != nil {
		t.Fatalf("FanOutNotificationEvent: %v", err)
	}
}
