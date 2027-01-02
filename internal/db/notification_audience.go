package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

var _ core.NotificationAudienceReader = (*notifications)(nil)

// notificationOutboxRow is one delivery to create.
type notificationOutboxRow struct {
	// id is set by a caller that must know it. The second outbox makes its own without one.
	id string
	// follows is the message that must arrive first.
	follows                         string
	eventID, channelID, recipientID string
	kind, event, payload            string
	at                              time.Time
}

// enqueueEvent addresses one event. A playback message says what a person
// watches, so each delivery belongs to a person who allows it. Every other event
// gets one message for each channel, and one email for each person who wants it. A
// shared message is stored without a requester who turned the event off, because an
// older version sends the stored text.
func (s *notifications) enqueueEvent(
	ctx context.Context, tx *sql.Tx, eventID string, payload core.NotificationPayload, encoded string, at time.Time,
) (int, error) {
	event := payload.EventType
	if event == core.NotificationEventPlaybackSessionStarted {
		return s.enqueueForSubscribers(ctx, tx, eventID, event, encoded, at)
	}
	channels, err := s.subscribedChannels(ctx, tx, event)
	if err != nil {
		return 0, fmt.Errorf("list subscribed notification channels: %w", err)
	}
	stored := encoded
	optedOut, err := s.requesterOptedOut(ctx, tx, eventID)
	if err != nil {
		return 0, fmt.Errorf("read notification requester choice: %w", err)
	}
	if optedOut {
		if stored, err = encodeNotificationPayload(eventID, payload.WithoutRequester(), at); err != nil {
			return 0, err
		}
	}
	row := notificationOutboxRow{eventID: eventID, event: string(event), payload: stored, at: at}
	for _, channel := range channels {
		row.channelID, row.kind = channel.ID, string(channel.Kind)
		if err = createOutbox(ctx, s, tx, row); err != nil {
			return 0, err
		}
	}
	people, err := s.enqueuePersonalEmails(ctx, tx, row, payload, channels)
	return len(channels) + people, err
}

func (s *notifications) requesterOptedOut(ctx context.Context, tx *sql.Tx, eventID string) (bool, error) {
	if s.sqlite != nil {
		return sqlite.New(tx).NotificationRequesterOptedOut(ctx, eventID)
	}
	return postgres.New(tx).NotificationRequesterOptedOut(ctx, eventID)
}

// enqueuePersonalEmails uses the first email channel, so that two of them do not
// send a person the same message twice. A person whose address is a fixed
// recipient now already gets the message of that channel. Each message holds its
// whole text, because its event can be gone when it is sent.
func (s *notifications) enqueuePersonalEmails(
	ctx context.Context, tx *sql.Tx, row notificationOutboxRow, payload core.NotificationPayload,
	channels []core.NotificationRegistration,
) (int, error) {
	first := slices.IndexFunc(channels, func(channel core.NotificationRegistration) bool {
		return channel.Kind == core.NotificationKindEmail
	})
	if first < 0 {
		return 0, nil
	}
	row.channelID, row.kind = channels[first].ID, string(core.NotificationKindEmail)
	people, err := s.personalEmailRecipients(ctx, tx, row)
	if err != nil {
		return 0, fmt.Errorf("list personal email recipients: %w", err)
	}
	named := row.payload
	unnamed, err := encodeNotificationPayload(row.eventID, payload.WithoutRequester(), row.at)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, person := range people {
		if slices.ContainsFunc(channels, func(channel core.NotificationRegistration) bool { return channel.Settings.FixedRecipient(person.Email) }) {
			continue
		}
		row.recipientID, row.payload = person.AccountID, unnamed
		if person.AccountID == person.RequesterID {
			row.payload = named
		}
		if err := s.createMessage(ctx, tx, row); err != nil {
			return 0, err
		}
		count++
	}
	return count, nil
}

func (s *notifications) subscribedChannels(
	ctx context.Context, tx *sql.Tx, event core.RequestEventType,
) ([]core.NotificationRegistration, error) {
	if s.sqlite != nil {
		rows, err := sqlite.New(tx).ListSubscribedNotificationChannels(ctx, sqlite.ListSubscribedNotificationChannelsParams{
			Enabled: 1, EventType: string(event),
		})
		if err != nil {
			return nil, err
		}
		converted := make([]postgres.ListSubscribedNotificationChannelsRow, 0, len(rows))
		for _, row := range rows {
			converted = append(converted, postgres.ListSubscribedNotificationChannelsRow(row))
		}
		return mapSubscribedChannels(converted)
	}
	rows, err := postgres.New(tx).ListSubscribedNotificationChannels(ctx, postgres.ListSubscribedNotificationChannelsParams{
		Enabled: true, EventType: string(event),
	})
	if err != nil {
		return nil, err
	}
	return mapSubscribedChannels(rows)
}

func mapSubscribedChannels(rows []postgres.ListSubscribedNotificationChannelsRow) ([]core.NotificationRegistration, error) {
	channels := make([]core.NotificationRegistration, 0, len(rows))
	for _, row := range rows {
		settings, err := decodeNotificationSettings(row.SettingsJson)
		if err != nil {
			return nil, err
		}
		channels = append(channels, core.NotificationRegistration{ID: row.ID, Kind: core.NotificationKind(row.Kind), Settings: settings})
	}
	return channels, nil
}

func (s *notifications) personalEmailRecipients(
	ctx context.Context, tx *sql.Tx, row notificationOutboxRow,
) ([]postgres.ListPersonalEmailRecipientsRow, error) {
	if s.sqlite == nil {
		return postgres.New(tx).ListPersonalEmailRecipients(ctx, postgres.ListPersonalEmailRecipientsParams{
			EventID: row.eventID, EventType: row.event,
		})
	}
	rows, err := sqlite.New(tx).ListPersonalEmailRecipients(ctx, sqlite.ListPersonalEmailRecipientsParams{
		EventID: row.eventID, EventType: row.event,
	})
	people := make([]postgres.ListPersonalEmailRecipientsRow, 0, len(rows))
	for _, row := range rows {
		people = append(people, postgres.ListPersonalEmailRecipientsRow(row))
	}
	return people, err
}

func createOutbox(ctx context.Context, s *notifications, tx *sql.Tx, row notificationOutboxRow) error {
	if s.sqlite != nil {
		return createSQLiteOutbox(ctx, sqlite.New(tx), row)
	}
	return createPostgresOutbox(ctx, postgres.New(tx), row)
}

func (s *notifications) NotificationMentions(ctx context.Context, eventID string, limit int) ([]string, error) {
	if !core.ValidID(eventID) || limit < 1 || limit > core.MaxNotificationMentions {
		return nil, core.ErrInvalidArgument
	}
	var ids []string
	var err error
	if s.sqlite != nil {
		ids, err = s.sqlite.ListNotificationMentions(ctx, sqlite.ListNotificationMentionsParams{EventID: eventID, PageSize: int64(limit)})
	} else {
		ids, err = s.postgres.ListNotificationMentions(ctx, postgres.ListNotificationMentionsParams{EventID: eventID, PageSize: int32(limit)})
	}
	if err != nil {
		return nil, fmt.Errorf("list notification mentions: %w", err)
	}
	return ids, nil
}

func (s *notifications) NotificationRequesterOptedOut(ctx context.Context, eventID string) (bool, error) {
	if !core.ValidID(eventID) {
		return false, core.ErrInvalidArgument
	}
	var optedOut bool
	var err error
	if s.sqlite != nil {
		optedOut, err = s.sqlite.NotificationRequesterOptedOut(ctx, eventID)
	} else {
		optedOut, err = s.postgres.NotificationRequesterOptedOut(ctx, eventID)
	}
	if err != nil {
		return false, fmt.Errorf("read notification requester choice: %w", err)
	}
	return optedOut, nil
}

func (s *notifications) PersonalNotificationEmail(
	ctx context.Context, accountID string, event core.RequestEventType,
) (string, error) {
	if !core.ValidID(accountID) || !event.Valid() {
		return "", core.ErrInvalidArgument
	}
	var email string
	var err error
	if s.sqlite != nil {
		email, err = s.sqlite.GetPersonalNotificationEmail(ctx, sqlite.GetPersonalNotificationEmailParams{EventType: string(event), AccountID: accountID})
	} else {
		email, err = s.postgres.GetPersonalNotificationEmail(ctx, postgres.GetPersonalNotificationEmailParams{EventType: string(event), AccountID: accountID})
	}
	if err != nil {
		return "", mapNotFound("read address for personal notification", err)
	}
	return email, nil
}
