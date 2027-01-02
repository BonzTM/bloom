package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// alertChannel is a channel that gets a message about an alert. first is the message that
// it got when the alert opened.
type alertChannel struct{ id, kind, first string }

// alertQueries hides which engine runs a statement.
type alertQueries interface {
	watch(ctx context.Context) (core.AlertWatch, error)
	passWatch(ctx context.Context, seen core.AlertWatch, holder string) (int64, error)
	beat(ctx context.Context, holder string) (int64, error)
	list(ctx context.Context) ([]core.Alert, error)
	save(ctx context.Context, alert core.Alert) error
	remove(ctx context.Context, alertID string) error
	wantingChannels(ctx context.Context) ([]alertChannel, error)
	toldChannels(ctx context.Context, alertID string) ([]alertChannel, error)
	addChannel(ctx context.Context, alertID, channelID, messageID string) error
	cancelMessages(ctx context.Context, alertID string, at time.Time) error
	createMessage(ctx context.Context, row notificationOutboxRow) error
}

type alerts struct {
	alertQueries
	write func(ctx context.Context, work func(alertQueries) error) error
}

// AlertStorage is what the worker and the API use.
type AlertStorage interface {
	core.AlertStore
	core.AlertReader
}

// NewAlertStore returns alert persistence for one engine.
func NewAlertStore(pool *sql.DB, driver config.Driver) (AlertStorage, error) {
	if pool == nil {
		return nil, fmt.Errorf("alert store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLiteAlerts(pool), nil
	case config.DriverPostgres:
		return newPostgresAlerts(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *alerts) AlertWatch(ctx context.Context) (core.AlertWatch, error) {
	watch, err := s.watch(ctx)
	return watch, wrapDB("read alert watch", err)
}

func (s *alerts) PassAlertWatch(ctx context.Context, seen core.AlertWatch, holder string) (bool, error) {
	rows, err := s.passWatch(ctx, seen, holder)
	return rows == 1, wrapDB("pass alert watch", err)
}

func (s *alerts) ListOpenAlerts(ctx context.Context) ([]core.Alert, error) {
	stored, err := s.list(ctx)
	if err != nil {
		return nil, fmt.Errorf("list alerts: %w", err)
	}
	return slices.DeleteFunc(stored, func(alert core.Alert) bool { return alert.OpenedAt == nil }), nil
}

func (s *alerts) UpdateAlerts(
	ctx context.Context, holder string, at time.Time, beat bool, decide func([]core.Alert) ([]core.AlertChange, error),
) error {
	if holder == "" || at.IsZero() || decide == nil {
		return core.ErrInvalidArgument
	}
	if !beat {
		idle, err := s.nothingToWrite(ctx, holder, decide)
		if err != nil || idle {
			return err
		}
	}
	return s.write(ctx, func(q alertQueries) error {
		rows, err := q.beat(ctx, holder)
		if err != nil {
			return fmt.Errorf("keep alert watch: %w", err)
		}
		if rows != 1 {
			return core.ErrAlertWatchLost
		}
		stored, err := q.list(ctx)
		if err != nil {
			return fmt.Errorf("list alerts: %w", err)
		}
		changes, err := decide(stored)
		if err != nil {
			return err
		}
		for _, change := range changes {
			if err := applyAlertChange(ctx, q, change, core.NormalizeTime(at)); err != nil {
				return err
			}
		}
		return nil
	})
}

// nothingToWrite looks without a transaction, so that an hour without news costs no writes.
func (s *alerts) nothingToWrite(
	ctx context.Context, holder string, decide func([]core.Alert) ([]core.AlertChange, error),
) (bool, error) {
	watch, err := s.AlertWatch(ctx)
	if err != nil {
		return false, err
	}
	if watch.Holder != holder {
		return false, core.ErrAlertWatchLost
	}
	stored, err := s.list(ctx)
	if err != nil {
		return false, fmt.Errorf("list alerts: %w", err)
	}
	changes, err := decide(stored)
	return len(changes) == 0, err
}

func applyAlertChange(ctx context.Context, q alertQueries, change core.AlertChange, at time.Time) error {
	alert := change.Alert
	switch change.Step {
	case core.AlertKeep:
		return wrapDB("store alert", q.save(ctx, alert))
	case core.AlertOpen:
		if err := q.save(ctx, alert); err != nil {
			return fmt.Errorf("open alert: %w", err)
		}
		return tellAlertOpened(ctx, q, alert, at)
	case core.AlertEnd:
		if err := tellAlertEnded(ctx, q, alert, at); err != nil {
			return err
		}
		return wrapDB("end alert", q.remove(ctx, alert.ID))
	case core.AlertDrop:
		if err := q.cancelMessages(ctx, alert.ID, at); err != nil {
			return fmt.Errorf("cancel alert messages: %w", err)
		}
		return wrapDB("drop alert", q.remove(ctx, alert.ID))
	default:
		return core.ErrInvalidArgument
	}
}

// tellAlertOpened remembers each channel that it tells, for the message at the end.
func tellAlertOpened(ctx context.Context, q alertQueries, alert core.Alert, at time.Time) error {
	channels, err := q.wantingChannels(ctx)
	if err != nil {
		return fmt.Errorf("list channels that want alerts: %w", err)
	}
	return tellAlert(ctx, q, alert, core.NotificationEventAlertOpened, channels, at, func(channelID, messageID string) error {
		return q.addChannel(ctx, alert.ID, channelID, messageID)
	})
}

func tellAlertEnded(ctx context.Context, q alertQueries, alert core.Alert, at time.Time) error {
	channels, err := q.toldChannels(ctx, alert.ID)
	if err != nil {
		return fmt.Errorf("list channels that know an alert: %w", err)
	}
	return tellAlert(ctx, q, alert, core.NotificationEventAlertEnded, channels, at, func(string, string) error { return nil })
}

func tellAlert(
	ctx context.Context, q alertQueries, alert core.Alert, event core.RequestEventType,
	channels []alertChannel, at time.Time, told func(channelID, messageID string) error,
) error {
	payload, err := json.Marshal(core.NotificationPayload{
		EventType: event, AlertID: alert.ID, AlertKind: alert.Kind, AlertSince: &alert.Since,
		Title: alert.MessageName(), Reason: alert.Reason, OccurredAt: at,
	})
	if err != nil {
		return fmt.Errorf("encode alert message: %w", err)
	}
	for _, channel := range channels {
		id, err := core.NewID()
		if err != nil {
			return fmt.Errorf("create alert message id: %w", err)
		}
		if err := q.createMessage(ctx, notificationOutboxRow{
			id: id, follows: channel.first, channelID: channel.id, kind: channel.kind, event: string(event), payload: string(payload), at: at,
		}); err != nil {
			return err
		}
		if err := told(channel.id, id); err != nil {
			return fmt.Errorf("remember the channel of an alert: %w", err)
		}
	}
	return nil
}

// forgetAlerts keeps a changed channel from half of an alert. A channel that turned alerts
// off loses the messages that wait, and hears nothing more of the open ones. A disabled one
// does not get the end of an alert whose first message it loses. It comes before the
// waiting messages of a disabled channel end.
func (s *notifications) forgetAlerts(ctx context.Context, tx *sql.Tx, channel core.NotificationRegistration) error {
	if channel.HealthAlerts && channel.Enabled {
		return nil
	}
	forget := forgetPostgresAlerts
	if s.sqlite != nil {
		forget = forgetSQLiteAlerts
	}
	return wrapDB("forget the alerts of notification channel", forget(ctx, tx, channel))
}
