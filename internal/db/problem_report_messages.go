package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

var _ core.ProblemReporterReader = (*notifications)(nil)

// problemReporter is one report as its messages need it.
type problemReporter struct {
	core.ProblemReporter
	accountID string
	title     string
	kind      core.MediaKind
}

// enqueueProblemReported addresses every channel that wants problem reports.
func enqueueProblemReported(ctx context.Context, q problemReportQueries, report core.ProblemReport) error {
	channels, err := q.messageChannels(ctx)
	if err != nil {
		return fmt.Errorf("list problem report channels: %w", err)
	}
	row, err := problemMessage(core.NotificationEventProblemReported, report.ID, report.Title, report.Subject.Kind, report.CreatedAt)
	if err != nil {
		return err
	}
	for _, channel := range channels {
		if !channel.ProblemReports {
			continue
		}
		row.channelID, row.kind = channel.ID, string(channel.Kind)
		if err := q.createMessage(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

// enqueueProblemResolved writes to each contact that the reporter allows.
func enqueueProblemResolved(ctx context.Context, q problemReportQueries, reportID string, at time.Time) error {
	reporter, err := q.reporter(ctx, reportID)
	if err != nil {
		return fmt.Errorf("read problem reporter: %w", err)
	}
	channels, err := q.messageChannels(ctx)
	if err != nil {
		return fmt.Errorf("list problem report channels: %w", err)
	}
	row, err := problemMessage(core.NotificationEventProblemResolved, reportID, reporter.title, reporter.kind, at)
	if err != nil {
		return err
	}
	row.recipientID = reporter.accountID
	for _, channel := range reporterChannels(reporter.ProblemReporter, channels) {
		row.channelID, row.kind = channel.ID, string(channel.Kind)
		if err := q.createMessage(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

// reporterChannels picks one channel for each contact that the person allows. A
// mention goes only where the operator wants problem reports.
func reporterChannels(reporter core.ProblemReporter, channels []core.NotificationRegistration) []core.NotificationRegistration {
	var chosen []core.NotificationRegistration
	first := func(matches func(core.NotificationRegistration) bool) {
		if index := slices.IndexFunc(channels, matches); index >= 0 {
			chosen = append(chosen, channels[index])
		}
	}
	if reporter.Email != "" {
		first(func(channel core.NotificationRegistration) bool { return channel.Kind == core.NotificationKindEmail })
	}
	if reporter.DiscordID != "" {
		first(func(channel core.NotificationRegistration) bool {
			return channel.Kind == core.NotificationKindDiscord && channel.ProblemReports
		})
	}
	return chosen
}

// problemMessage holds all that a message may say: never the text or a name.
func problemMessage(
	event core.RequestEventType, reportID, title string, kind core.MediaKind, at time.Time,
) (notificationOutboxRow, error) {
	at = core.NormalizeTime(at)
	payload, err := json.Marshal(core.NotificationPayload{
		EventType: event, ReportID: reportID, Title: title, Kind: kind, OccurredAt: at,
	})
	if err != nil || len(payload) > core.MaxNotificationPayloadBytes {
		return notificationOutboxRow{}, core.ErrInvalidArgument
	}
	return notificationOutboxRow{event: string(event), payload: string(payload), at: at}, nil
}

func (s *notifications) ProblemReporter(ctx context.Context, reportID string) (core.ProblemReporter, error) {
	if !core.ValidID(reportID) {
		return core.ProblemReporter{}, core.ErrInvalidArgument
	}
	var reporter problemReporter
	var err error
	if s.sqlite != nil {
		reporter, err = readSQLiteReporter(ctx, s.sqlite, reportID)
	} else {
		reporter, err = readPostgresReporter(ctx, s.postgres, reportID)
	}
	if err != nil {
		return core.ProblemReporter{}, mapNotFound("read problem reporter", err)
	}
	return reporter.ProblemReporter, nil
}

func readSQLiteReporter(ctx context.Context, queries *sqlite.Queries, reportID string) (problemReporter, error) {
	row, err := queries.GetProblemReporter(ctx, reportID)
	if err != nil {
		return problemReporter{}, err
	}
	resolved, err := parseNullableSQLiteTime(row.ResolvedAt)
	return problemReporter{
		Email: row.Email, DiscordID: row.DiscordID, ResolvedAt: resolved,
		accountID: row.ReporterID, title: row.Title, kind: core.MediaKind(row.MediaKind),
	}, err
}

func readPostgresReporter(ctx context.Context, queries *postgres.Queries, reportID string) (problemReporter, error) {
	row, err := queries.GetProblemReporter(ctx, reportID)
	if err != nil {
		return problemReporter{}, err
	}
	reporter := problemReporter{
		Email: row.Email, DiscordID: row.DiscordID,
		accountID: row.ReporterID, title: row.Title, kind: core.MediaKind(row.MediaKind),
	}
	if row.ResolvedAt.Valid {
		reporter.ResolvedAt = new(core.NormalizeTime(row.ResolvedAt.Time))
	}
	return reporter, nil
}

// setChannelMessages stores which messages without a subscription a channel wants.
func (s *notifications) setChannelMessages(ctx context.Context, tx *sql.Tx, channel core.NotificationRegistration) error {
	var rows int64
	var err error
	if s.sqlite != nil {
		rows, err = sqlite.New(tx).SetNotificationChannelMessages(ctx, sqlite.SetNotificationChannelMessagesParams{
			ID: channel.ID, ProblemReports: boolToInt64(channel.ProblemReports), HealthAlerts: boolToInt64(channel.HealthAlerts),
		})
	} else {
		rows, err = postgres.New(tx).SetNotificationChannelMessages(ctx, postgres.SetNotificationChannelMessagesParams{
			ID: channel.ID, ProblemReports: channel.ProblemReports, HealthAlerts: channel.HealthAlerts,
		})
	}
	return requireOneRow(rows, err, "set the messages of notification channel")
}
