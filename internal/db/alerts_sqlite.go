package db

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteAlertQueries struct{ q *sqlite.Queries }

func newSQLiteAlerts(pool *sql.DB) *alerts {
	return &alerts{
		alertQueries: sqliteAlertQueries{sqliteQueries(pool)},
		write: func(ctx context.Context, work func(alertQueries) error) error {
			return withSQLiteWriteTransaction(ctx, pool, func(tx *sql.Conn) error {
				return work(sqliteAlertQueries{sqlite.New(tx)})
			})
		},
	}
}

func (r sqliteAlertQueries) watch(ctx context.Context) (core.AlertWatch, error) {
	row, err := r.q.GetAlertWatch(ctx)
	return core.AlertWatch{Holder: row.Holder, Beats: row.Beats}, err
}

func (r sqliteAlertQueries) passWatch(ctx context.Context, seen core.AlertWatch, holder string) (int64, error) {
	return r.q.PassAlertWatch(ctx, sqlite.PassAlertWatchParams{Holder: holder, SeenHolder: seen.Holder, SeenBeats: seen.Beats})
}

func (r sqliteAlertQueries) beat(ctx context.Context, holder string) (int64, error) {
	return r.q.BeatAlertWatch(ctx, holder)
}

func (r sqliteAlertQueries) list(ctx context.Context) ([]core.Alert, error) {
	rows, err := r.q.ListAlerts(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]core.Alert, 0, len(rows))
	for _, row := range rows {
		since, sinceErr := parseSQLiteTime(row.Since)
		opened, openedErr := parseNullableSQLiteTime(row.OpenedAt)
		if err := errors.Join(sinceErr, openedErr); err != nil {
			return nil, err
		}
		result = append(result, core.Alert{
			ID: row.ID, Kind: core.AlertKind(row.Kind), Subject: row.Subject, Name: row.Name, Reason: row.Reason,
			Since: since, OpenedAt: opened, Quiet: row.Quiet != 0, Counted: time.Duration(row.CountedMs) * time.Millisecond,
		})
	}
	return result, nil
}

func (r sqliteAlertQueries) save(ctx context.Context, alert core.Alert) error {
	return r.q.SaveAlert(ctx, sqlite.SaveAlertParams{
		ID: alert.ID, Kind: string(alert.Kind), Subject: alert.Subject, Name: alert.Name, Reason: alert.Reason,
		Since: formatSQLiteTime(alert.Since), OpenedAt: sqliteNullableTime(alert.OpenedAt),
		Quiet: boolToInt64(alert.Quiet), CountedMs: alert.Counted.Milliseconds(),
	})
}

func (r sqliteAlertQueries) remove(ctx context.Context, alertID string) error {
	return r.q.DeleteAlert(ctx, alertID)
}

func (r sqliteAlertQueries) wantingChannels(ctx context.Context) ([]alertChannel, error) {
	rows, err := r.q.ListHealthAlertChannels(ctx)
	channels := make([]alertChannel, 0, len(rows))
	for _, row := range rows {
		channels = append(channels, alertChannel{id: row.ID, kind: row.Kind})
	}
	return channels, err
}

func (r sqliteAlertQueries) toldChannels(ctx context.Context, alertID string) ([]alertChannel, error) {
	rows, err := r.q.ListToldAlertChannels(ctx, alertID)
	channels := make([]alertChannel, 0, len(rows))
	for _, row := range rows {
		channels = append(channels, alertChannel{row.ID, row.Kind, row.MessageID})
	}
	return channels, err
}

func (r sqliteAlertQueries) addChannel(ctx context.Context, alertID, channelID, messageID string) error {
	return r.q.AddAlertChannel(ctx, sqlite.AddAlertChannelParams{AlertID: alertID, ChannelID: channelID, MessageID: messageID})
}

func (r sqliteAlertQueries) cancelMessages(ctx context.Context, alertID string, at time.Time) error {
	return r.q.CancelAlertMessages(ctx, sqlite.CancelAlertMessagesParams{AlertID: alertID, At: formatSQLiteTime(at)})
}

func (r sqliteAlertQueries) createMessage(ctx context.Context, row notificationOutboxRow) error {
	return createSQLiteMessage(ctx, r.q, row)
}

func forgetSQLiteAlerts(ctx context.Context, tx *sql.Tx, channel core.NotificationRegistration) error {
	q := sqlite.New(tx)
	if channel.HealthAlerts {
		return q.ForgetUnsentAlertsOfChannel(ctx, sqlite.ForgetUnsentAlertsOfChannelParams{
			ChannelID: channel.ID, At: sqliteNullableTime(&channel.UpdatedAt),
		})
	}
	err := q.CancelAlertsOfChannel(ctx, sqlite.CancelAlertsOfChannelParams{ChannelID: channel.ID, At: formatSQLiteTime(channel.UpdatedAt)})
	if err != nil {
		return err
	}
	return q.ForgetAlertsOfChannel(ctx, channel.ID)
}
