package db

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// createMessage stores a message that an older version must not find.
func (s *notifications) createMessage(ctx context.Context, tx *sql.Tx, row notificationOutboxRow) error {
	if s.sqlite != nil {
		return createSQLiteMessage(ctx, sqlite.New(tx), row)
	}
	return createPostgresMessage(ctx, postgres.New(tx), row)
}

func createSQLiteMessage(ctx context.Context, queries *sqlite.Queries, row notificationOutboxRow) error {
	id, err := row.messageID()
	if err != nil {
		return err
	}
	return wrapDB("create notification message", queries.CreateNotificationMessage(ctx, sqlite.CreateNotificationMessageParams{
		ID: id, ChannelID: row.channelID, EventID: optionalText(row.eventID), RecipientAccountID: optionalText(row.recipientID),
		ChannelKind: row.kind, EventType: row.event, PayloadJson: row.payload, At: formatSQLiteTime(row.at),
		FollowsMessageID: optionalText(row.follows),
	}))
}

func createPostgresMessage(ctx context.Context, queries *postgres.Queries, row notificationOutboxRow) error {
	id, err := row.messageID()
	if err != nil {
		return err
	}
	return wrapDB("create notification message", queries.CreateNotificationMessage(ctx, postgres.CreateNotificationMessageParams{
		ID: id, ChannelID: row.channelID, EventID: optionalText(row.eventID), RecipientAccountID: optionalText(row.recipientID),
		ChannelKind: row.kind, EventType: row.event, PayloadJson: row.payload, At: core.NormalizeTime(row.at),
		FollowsMessageID: optionalText(row.follows),
	}))
}

func (r notificationOutboxRow) messageID() (string, error) {
	if r.id != "" {
		return r.id, nil
	}
	id, err := core.NewID()
	return id, wrapDB("create notification message id", err)
}

func optionalText(value string) sql.NullString {
	return sql.NullString{String: value, Valid: value != ""}
}

// claimMessage leases and reads one due message in one statement, so that it never
// returns what another worker changed in between.
func (s *notifications) claimMessage(
	ctx context.Context, lease core.NotificationLease, at time.Time,
) (core.NotificationDelivery, error) {
	if s.sqlite != nil {
		stamp := formatSQLiteTime(at)
		if err := s.sqlite.FailExhaustedNotificationMessages(ctx, stamp); err != nil {
			return core.NotificationDelivery{}, fmt.Errorf("fail exhausted notification messages: %w", err)
		}
		row, err := s.sqlite.ClaimNotificationMessage(ctx, sqlite.ClaimNotificationMessageParams{
			LeaseToken: lease.Token, LeaseExpiresAt: sqliteNullableTime(&lease.ExpiresAt), UpdatedAt: stamp, DueAt: stamp,
		})
		if err != nil {
			return core.NotificationDelivery{}, mapNotFound("claim notification message", err)
		}
		return mapSQLiteMessage(row)
	}
	stamp := core.NormalizeTime(at)
	if err := s.postgres.FailExhaustedNotificationMessages(ctx, stamp); err != nil {
		return core.NotificationDelivery{}, fmt.Errorf("fail exhausted notification messages: %w", err)
	}
	row, err := s.postgres.ClaimNotificationMessage(ctx, postgres.ClaimNotificationMessageParams{
		LeaseToken: lease.Token, LeaseExpiresAt: postgresNullableTime(&lease.ExpiresAt), UpdatedAt: stamp, DueAt: stamp,
	})
	if err != nil {
		return core.NotificationDelivery{}, mapNotFound("claim notification message", err)
	}
	return mapPostgresMessage(row)
}

func (s *notifications) HoldsPersonalNotification(ctx context.Context, id, leaseToken string, at time.Time) (bool, error) {
	if !core.ValidID(id) || leaseToken == "" || at.IsZero() {
		return false, core.ErrInvalidArgument
	}
	var held bool
	var err error
	if s.sqlite != nil {
		held, err = s.sqlite.HoldsNotificationMessage(ctx, sqlite.HoldsNotificationMessageParams{
			ID: id, LeaseToken: leaseToken, At: sqliteNullableTime(&at),
		})
	} else {
		held, err = s.postgres.HoldsNotificationMessage(ctx, postgres.HoldsNotificationMessageParams{
			ID: id, LeaseToken: leaseToken, At: postgresNullableTime(&at),
		})
	}
	return held, wrapDB("read lease of notification message", err)
}

func (s *notifications) completeMessage(ctx context.Context, id, token string, at time.Time) (int64, error) {
	if s.sqlite != nil {
		return s.sqlite.CompleteNotificationMessage(ctx, sqlite.CompleteNotificationMessageParams{
			ID: id, LeaseToken: token, SentAt: sqliteNullableTime(&at), UpdatedAt: formatSQLiteTime(at),
		})
	}
	return s.postgres.CompleteNotificationMessage(ctx, postgres.CompleteNotificationMessageParams{
		ID: id, LeaseToken: token, SentAt: postgresNullableTime(&at), UpdatedAt: core.NormalizeTime(at),
	})
}

func (s *notifications) rescheduleMessage(
	ctx context.Context, id, token, status, reason string, at, next time.Time,
) (int64, error) {
	if s.sqlite != nil {
		return s.sqlite.RescheduleNotificationMessage(ctx, sqlite.RescheduleNotificationMessageParams{
			ID: id, LeaseToken: token, Status: status, LastError: reason,
			NextAttemptAt: formatSQLiteTime(next), UpdatedAt: formatSQLiteTime(at),
		})
	}
	return s.postgres.RescheduleNotificationMessage(ctx, postgres.RescheduleNotificationMessageParams{
		ID: id, LeaseToken: token, Status: status, LastError: reason,
		NextAttemptAt: core.NormalizeTime(next), UpdatedAt: core.NormalizeTime(at),
	})
}

func (s *notifications) failPendingMessages(ctx context.Context, tx *sql.Tx, channelID string, at time.Time) error {
	if s.sqlite != nil {
		return sqlite.New(tx).FailPendingNotificationMessages(ctx, sqlite.FailPendingNotificationMessagesParams{
			ChannelID: channelID, UpdatedAt: formatSQLiteTime(at),
		})
	}
	return postgres.New(tx).FailPendingNotificationMessages(ctx, postgres.FailPendingNotificationMessagesParams{
		ChannelID: channelID, UpdatedAt: core.NormalizeTime(at),
	})
}

func (s *notifications) countPendingMessages(ctx context.Context) (int64, error) {
	if s.sqlite != nil {
		return s.sqlite.CountPendingNotificationMessages(ctx)
	}
	return s.postgres.CountPendingNotificationMessages(ctx)
}

func (s *notifications) pruneMessages(ctx context.Context, before time.Time, size int) (int64, error) {
	if s.sqlite != nil {
		return s.sqlite.PruneNotificationMessages(ctx, sqlite.PruneNotificationMessagesParams{
			BeforeAt: formatSQLiteTime(before), BatchSize: int64(size),
		})
	}
	return s.postgres.PruneNotificationMessages(ctx, postgres.PruneNotificationMessagesParams{
		BeforeAt: core.NormalizeTime(before), BatchSize: int32(size), //nolint:gosec // the caller bounds it at 1000.
	})
}

// withMessages merges the second outbox into one page of the delivery
// log. Both parts have the same order and the same boundary.
func (s *notifications) withMessages(
	ctx context.Context, page []core.NotificationDelivery, channelID string, when time.Time, id string, size int,
) ([]core.NotificationDelivery, error) {
	messages, err := s.listMessages(ctx, channelID, when, id, size)
	if err != nil {
		return nil, fmt.Errorf("list notification messages: %w", err)
	}
	merged := slices.Concat(page, messages)
	slices.SortFunc(merged, func(a, b core.NotificationDelivery) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return merged[:min(size, len(merged))], nil
}

func (s *notifications) listMessages(
	ctx context.Context, channelID string, when time.Time, id string, size int,
) ([]core.NotificationDelivery, error) {
	var result []core.NotificationDelivery
	if s.sqlite != nil {
		rows, err := s.sqlite.ListNotificationMessages(ctx, sqlite.ListNotificationMessagesParams{
			ChannelID: channelID, AfterCreatedAt: formatSQLiteTime(when), AfterID: id, PageSize: int64(size),
		})
		for _, row := range rows {
			delivery, mapErr := mapSQLiteMessage(row)
			if mapErr != nil {
				return nil, mapErr
			}
			result = append(result, delivery)
		}
		return result, err
	}
	rows, err := s.postgres.ListNotificationMessages(ctx, postgres.ListNotificationMessagesParams{
		ChannelID: channelID, AfterCreatedAt: core.NormalizeTime(when), AfterID: id, PageSize: int32(size), //nolint:gosec // the caller bounds it at 101.
	})
	for _, row := range rows {
		delivery, mapErr := mapPostgresMessage(row)
		if mapErr != nil {
			return nil, mapErr
		}
		result = append(result, delivery)
	}
	return result, err
}

func mapSQLiteMessage(row sqlite.NotificationMessage) (core.NotificationDelivery, error) {
	delivery, err := mapSQLiteDelivery(sqlite.NotificationOutbox{
		ID: row.ID, EventID: row.EventID.String, ChannelID: row.ChannelID, RecipientAccountID: row.RecipientAccountID,
		ChannelKind: row.ChannelKind, EventType: row.EventType, PayloadJson: row.PayloadJson, Status: row.Status,
		Attempts: row.Attempts, NextAttemptAt: row.NextAttemptAt, LeaseToken: row.LeaseToken, LeaseExpiresAt: row.LeaseExpiresAt, LastError: row.LastError,
		SentAt: row.SentAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	})
	delivery.Personal = row.RecipientAccountID.Valid
	return delivery, err
}

func mapPostgresMessage(row postgres.NotificationMessage) (core.NotificationDelivery, error) {
	delivery, err := mapPostgresDelivery(postgres.NotificationOutbox{
		ID: row.ID, EventID: row.EventID.String, ChannelID: row.ChannelID, RecipientAccountID: row.RecipientAccountID,
		ChannelKind: row.ChannelKind, EventType: row.EventType, PayloadJson: row.PayloadJson, Status: row.Status,
		Attempts: row.Attempts, NextAttemptAt: row.NextAttemptAt, LeaseToken: row.LeaseToken, LeaseExpiresAt: row.LeaseExpiresAt, LastError: row.LastError,
		SentAt: row.SentAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	})
	delivery.Personal = row.RecipientAccountID.Valid
	return delivery, err
}
