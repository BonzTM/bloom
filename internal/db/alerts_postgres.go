package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresAlertQueries struct{ q *postgres.Queries }

func newPostgresAlerts(pool *sql.DB) *alerts {
	return &alerts{
		alertQueries: postgresAlertQueries{postgres.New(pool)},
		write: func(ctx context.Context, work func(alertQueries) error) error {
			return withTransaction(ctx, pool, func(tx *sql.Tx) error {
				return work(postgresAlertQueries{postgres.New(tx)})
			})
		},
	}
}

func (r postgresAlertQueries) watch(ctx context.Context) (core.AlertWatch, error) {
	row, err := r.q.GetAlertWatch(ctx)
	return core.AlertWatch{Holder: row.Holder, Beats: row.Beats}, err
}

func (r postgresAlertQueries) passWatch(ctx context.Context, seen core.AlertWatch, holder string) (int64, error) {
	return r.q.PassAlertWatch(ctx, postgres.PassAlertWatchParams{Holder: holder, SeenHolder: seen.Holder, SeenBeats: seen.Beats})
}

func (r postgresAlertQueries) beat(ctx context.Context, holder string) (int64, error) {
	return r.q.BeatAlertWatch(ctx, holder)
}

func (r postgresAlertQueries) list(ctx context.Context) ([]core.Alert, error) {
	rows, err := r.q.ListAlerts(ctx)
	result := make([]core.Alert, 0, len(rows))
	for _, row := range rows {
		result = append(result, core.Alert{
			ID: row.ID, Kind: core.AlertKind(row.Kind), Subject: row.Subject, Name: row.Name, Reason: row.Reason,
			Since: core.NormalizeTime(row.Since), OpenedAt: timeFromNull(row.OpenedAt), Quiet: row.Quiet,
			Counted: time.Duration(row.CountedMs) * time.Millisecond,
		})
	}
	return result, err
}

func (r postgresAlertQueries) save(ctx context.Context, alert core.Alert) error {
	return r.q.SaveAlert(ctx, postgres.SaveAlertParams{
		ID: alert.ID, Kind: string(alert.Kind), Subject: alert.Subject, Name: alert.Name, Reason: alert.Reason,
		Since: core.NormalizeTime(alert.Since), OpenedAt: postgresNullableTime(alert.OpenedAt),
		Quiet: alert.Quiet, CountedMs: alert.Counted.Milliseconds(),
	})
}

func (r postgresAlertQueries) remove(ctx context.Context, alertID string) error {
	return r.q.DeleteAlert(ctx, alertID)
}

func (r postgresAlertQueries) wantingChannels(ctx context.Context) ([]alertChannel, error) {
	rows, err := r.q.ListHealthAlertChannels(ctx)
	channels := make([]alertChannel, 0, len(rows))
	for _, row := range rows {
		channels = append(channels, alertChannel{id: row.ID, kind: row.Kind})
	}
	return channels, err
}

func (r postgresAlertQueries) toldChannels(ctx context.Context, alertID string) ([]alertChannel, error) {
	rows, err := r.q.ListToldAlertChannels(ctx, alertID)
	channels := make([]alertChannel, 0, len(rows))
	for _, row := range rows {
		channels = append(channels, alertChannel{row.ID, row.Kind, row.MessageID})
	}
	return channels, err
}

func (r postgresAlertQueries) addChannel(ctx context.Context, alertID, channelID, messageID string) error {
	return r.q.AddAlertChannel(ctx, postgres.AddAlertChannelParams{AlertID: alertID, ChannelID: channelID, MessageID: messageID})
}

func (r postgresAlertQueries) cancelMessages(ctx context.Context, alertID string, at time.Time) error {
	return r.q.CancelAlertMessages(ctx, postgres.CancelAlertMessagesParams{AlertID: alertID, At: core.NormalizeTime(at)})
}

func (r postgresAlertQueries) createMessage(ctx context.Context, row notificationOutboxRow) error {
	return createPostgresMessage(ctx, r.q, row)
}

func forgetPostgresAlerts(ctx context.Context, tx *sql.Tx, channel core.NotificationRegistration) error {
	q := postgres.New(tx)
	if channel.HealthAlerts {
		return q.ForgetUnsentAlertsOfChannel(ctx, postgres.ForgetUnsentAlertsOfChannelParams{
			ChannelID: channel.ID, At: postgresNullableTime(&channel.UpdatedAt),
		})
	}
	err := q.CancelAlertsOfChannel(ctx, postgres.CancelAlertsOfChannelParams{ChannelID: channel.ID, At: core.NormalizeTime(channel.UpdatedAt)})
	if err != nil {
		return err
	}
	return q.ForgetAlertsOfChannel(ctx, channel.ID)
}
