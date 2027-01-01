package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresProblemReportQueries struct{ q *postgres.Queries }

func newPostgresProblemReports(pool *sql.DB) *problemReports {
	return &problemReports{
		problemReportQueries: postgresProblemReportQueries{postgres.New(pool)},
		write: func(ctx context.Context, work func(problemReportQueries) error) error {
			return withTransaction(ctx, pool, func(tx *sql.Tx) error {
				return work(postgresProblemReportQueries{postgres.New(tx)})
			})
		},
	}
}

func (r postgresProblemReportQueries) lockAccount(ctx context.Context, accountID string) error {
	_, err := r.q.LockNotificationPreferenceAccount(ctx, accountID)
	return err
}

func (r postgresProblemReportQueries) title(ctx context.Context, itemType string, tmdbID int64) (string, error) {
	return r.q.FindReportableTitle(ctx, postgres.FindReportableTitleParams{
		ItemType: itemType, TmdbID: sql.NullInt64{Int64: tmdbID, Valid: true},
	})
}

func (r postgresProblemReportQueries) hasEpisode(ctx context.Context, tmdbID int64, season, from, to int32) (bool, error) {
	return r.q.HasReportableEpisode(ctx, postgres.HasReportableEpisodeParams{
		TmdbID: sql.NullInt64{Int64: tmdbID, Valid: true}, SeasonNumber: season, EpisodeFrom: from, EpisodeTo: to,
	})
}

func (r postgresProblemReportQueries) countReports(ctx context.Context, reporterID string, after time.Time) (int64, error) {
	return r.q.CountRecentProblemReports(ctx, postgres.CountRecentProblemReportsParams{ReporterID: reporterID, After: core.NormalizeTime(after)})
}

func (r postgresProblemReportQueries) countAuthorComments(ctx context.Context, authorID string, after time.Time) (int64, error) {
	return r.q.CountRecentProblemReportComments(ctx, postgres.CountRecentProblemReportCommentsParams{
		AuthorID: sql.NullString{String: authorID, Valid: true}, After: core.NormalizeTime(after),
	})
}

func (r postgresProblemReportQueries) countReportComments(ctx context.Context, reportID string) (int64, error) {
	return r.q.CountProblemReportComments(ctx, reportID)
}

func (r postgresProblemReportQueries) hasOpen(ctx context.Context, report core.ProblemReport) (bool, error) {
	return r.q.HasOpenProblemReport(ctx, postgres.HasOpenProblemReportParams{
		MediaKind: string(report.Subject.Kind), Provider: string(core.MetadataProviderTMDB), ProviderID: report.Subject.ProviderID,
		Problem: string(report.Problem), SeasonNumber: problemNumber(report.Subject.Season),
		EpisodeNumber: problemNumber(report.Subject.Episode),
	})
}

func (r postgresProblemReportQueries) create(ctx context.Context, report core.ProblemReport) error {
	return r.q.CreateProblemReport(ctx, postgres.CreateProblemReportParams{
		ID: report.ID, ReporterID: report.ReporterID, MediaKind: string(report.Subject.Kind),
		Provider: string(core.MetadataProviderTMDB), ProviderID: report.Subject.ProviderID, Title: report.Title,
		Problem: string(report.Problem), SeasonNumber: problemNumber(report.Subject.Season),
		EpisodeNumber: problemNumber(report.Subject.Episode), Body: report.Text, CreatedAt: core.NormalizeTime(report.CreatedAt),
	})
}

func (r postgresProblemReportQueries) get(ctx context.Context, id string) (core.ProblemReport, error) {
	row, err := r.q.GetProblemReport(ctx, id)
	if err != nil {
		return core.ProblemReport{}, err
	}
	return mapPostgresProblemReport(postgres.ListProblemReportsRow(row))
}

func (r postgresProblemReportQueries) list(
	ctx context.Context, filter core.ProblemReportFilter, after core.ProblemReportCursor,
) ([]core.ProblemReport, error) {
	rows, err := r.q.ListProblemReports(ctx, postgres.ListProblemReportsParams{
		AllReporters: filter.ReporterID == "", ReporterID: filter.ReporterID, IncludeResolved: filter.IncludeResolved,
		AfterCreatedAt: core.NormalizeTime(after.CreatedAt), AfterID: after.ID, PageSize: int32(filter.PageSize), //nolint:gosec // validated as at most 101.
	})
	if err != nil {
		return nil, err
	}
	reports := make([]core.ProblemReport, 0, len(rows))
	for _, row := range rows {
		report, err := mapPostgresProblemReport(row)
		if err != nil {
			return nil, err
		}
		reports = append(reports, report)
	}
	return reports, nil
}

func mapPostgresProblemReport(row postgres.ListProblemReportsRow) (core.ProblemReport, error) {
	report := core.ProblemReport{
		ID: row.ID, ReporterID: row.ReporterID, ReporterUsername: row.ReporterUsername, Title: row.Title,
		Problem: core.ProblemKind(row.Problem), Text: row.Body,
		Subject: core.ProblemSubject{
			Kind: core.MediaKind(row.MediaKind), ProviderID: row.ProviderID,
			Season: problemNumberValue(int64(row.SeasonNumber)), Episode: problemNumberValue(int64(row.EpisodeNumber)),
		},
	}
	report.CreatedAt, report.UpdatedAt = core.NormalizeTime(row.CreatedAt), core.NormalizeTime(row.UpdatedAt)
	if row.ResolvedAt.Valid {
		report.ResolvedAt = new(core.NormalizeTime(row.ResolvedAt.Time))
	}
	return report, nil
}

func (r postgresProblemReportQueries) comments(ctx context.Context, reportID string) ([]core.ProblemComment, error) {
	rows, err := r.q.ListNewestProblemReportComments(ctx, postgres.ListNewestProblemReportCommentsParams{
		ReportID: reportID, PageSize: core.MaxProblemReportComments,
	})
	if err != nil {
		return nil, err
	}
	comments := make([]core.ProblemComment, 0, len(rows))
	for _, row := range rows {
		createdAt := core.NormalizeTime(row.CreatedAt)
		comments = append(comments, core.ProblemComment{
			ID: row.ID, AuthorID: row.AuthorID.String, AuthorUsername: row.AuthorUsername.String, Text: row.Body, CreatedAt: createdAt,
		})
	}
	return comments, nil
}

func (r postgresProblemReportQueries) addComment(ctx context.Context, reportID string, comment core.ProblemComment) error {
	return r.q.CreateProblemReportComment(ctx, postgres.CreateProblemReportCommentParams{
		ID: comment.ID, ReportID: reportID, AuthorID: sql.NullString{String: comment.AuthorID, Valid: true},
		Body: comment.Text, CreatedAt: core.NormalizeTime(comment.CreatedAt),
	})
}

func (r postgresProblemReportQueries) touch(ctx context.Context, id string, at time.Time) (int64, error) {
	return r.q.TouchProblemReport(ctx, postgres.TouchProblemReportParams{ID: id, UpdatedAt: core.NormalizeTime(at)})
}

func (r postgresProblemReportQueries) resolve(ctx context.Context, id string, at time.Time) (int64, error) {
	return r.q.ResolveProblemReport(ctx, postgres.ResolveProblemReportParams{
		ID: id, ResolvedAt: postgresNullableTime(&at), UpdatedAt: core.NormalizeTime(at),
	})
}

func (r postgresProblemReportQueries) reopen(ctx context.Context, id string, at time.Time) (int64, error) {
	return r.q.ReopenProblemReport(ctx, postgres.ReopenProblemReportParams{ID: id, UpdatedAt: core.NormalizeTime(at)})
}

func (r postgresProblemReportQueries) messageChannels(ctx context.Context) ([]core.NotificationRegistration, error) {
	rows, err := r.q.ListProblemReportChannels(ctx)
	channels := make([]core.NotificationRegistration, 0, len(rows))
	for _, row := range rows {
		channels = append(channels, core.NotificationRegistration{
			ID: row.ID, Kind: core.NotificationKind(row.Kind), ProblemReports: row.ProblemReports,
		})
	}
	return channels, err
}

func (r postgresProblemReportQueries) reporter(ctx context.Context, reportID string) (problemReporter, error) {
	return readPostgresReporter(ctx, r.q, reportID)
}

func (r postgresProblemReportQueries) createMessage(ctx context.Context, row notificationOutboxRow) error {
	return createPostgresMessage(ctx, r.q, row)
}
