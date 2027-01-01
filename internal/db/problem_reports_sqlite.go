package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteProblemReportQueries struct{ q *sqlite.Queries }

func newSQLiteProblemReports(pool *sql.DB) *problemReports {
	return &problemReports{
		problemReportQueries: sqliteProblemReportQueries{sqlite.New(pool)},
		write: func(ctx context.Context, work func(problemReportQueries) error) error {
			return withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
				return work(sqliteProblemReportQueries{sqlite.New(conn)})
			})
		},
	}
}

func (r sqliteProblemReportQueries) lockAccount(ctx context.Context, accountID string) error {
	_, err := r.q.LockNotificationPreferenceAccount(ctx, accountID)
	return err
}

func (r sqliteProblemReportQueries) title(ctx context.Context, itemType string, tmdbID int64) (string, error) {
	return r.q.FindReportableTitle(ctx, sqlite.FindReportableTitleParams{
		ItemType: itemType, TmdbID: sql.NullInt64{Int64: tmdbID, Valid: true},
	})
}

func (r sqliteProblemReportQueries) hasEpisode(ctx context.Context, tmdbID int64, season, from, to int32) (bool, error) {
	return r.q.HasReportableEpisode(ctx, sqlite.HasReportableEpisodeParams{
		TmdbID: sql.NullInt64{Int64: tmdbID, Valid: true}, SeasonNumber: int64(season), EpisodeFrom: int64(from), EpisodeTo: int64(to),
	})
}

func (r sqliteProblemReportQueries) countReports(ctx context.Context, reporterID string, after time.Time) (int64, error) {
	return r.q.CountRecentProblemReports(ctx, sqlite.CountRecentProblemReportsParams{ReporterID: reporterID, After: formatSQLiteTime(after)})
}

func (r sqliteProblemReportQueries) countAuthorComments(ctx context.Context, authorID string, after time.Time) (int64, error) {
	return r.q.CountRecentProblemReportComments(ctx, sqlite.CountRecentProblemReportCommentsParams{
		AuthorID: sql.NullString{String: authorID, Valid: true}, After: formatSQLiteTime(after),
	})
}

func (r sqliteProblemReportQueries) countReportComments(ctx context.Context, reportID string) (int64, error) {
	return r.q.CountProblemReportComments(ctx, reportID)
}

func (r sqliteProblemReportQueries) hasOpen(ctx context.Context, report core.ProblemReport) (bool, error) {
	return r.q.HasOpenProblemReport(ctx, sqlite.HasOpenProblemReportParams{
		MediaKind: string(report.Subject.Kind), Provider: string(core.MetadataProviderTMDB), ProviderID: report.Subject.ProviderID,
		Problem: string(report.Problem), SeasonNumber: int64(problemNumber(report.Subject.Season)),
		EpisodeNumber: int64(problemNumber(report.Subject.Episode)),
	})
}

func (r sqliteProblemReportQueries) create(ctx context.Context, report core.ProblemReport) error {
	return r.q.CreateProblemReport(ctx, sqlite.CreateProblemReportParams{
		ID: report.ID, ReporterID: report.ReporterID, MediaKind: string(report.Subject.Kind),
		Provider: string(core.MetadataProviderTMDB), ProviderID: report.Subject.ProviderID, Title: report.Title,
		Problem: string(report.Problem), SeasonNumber: int64(problemNumber(report.Subject.Season)),
		EpisodeNumber: int64(problemNumber(report.Subject.Episode)), Body: report.Text, CreatedAt: formatSQLiteTime(report.CreatedAt),
	})
}

func (r sqliteProblemReportQueries) get(ctx context.Context, id string) (core.ProblemReport, error) {
	row, err := r.q.GetProblemReport(ctx, id)
	if err != nil {
		return core.ProblemReport{}, err
	}
	return mapSQLiteProblemReport(sqlite.ListProblemReportsRow(row))
}

func (r sqliteProblemReportQueries) list(
	ctx context.Context, filter core.ProblemReportFilter, after core.ProblemReportCursor,
) ([]core.ProblemReport, error) {
	rows, err := r.q.ListProblemReports(ctx, sqlite.ListProblemReportsParams{
		AllReporters: boolToInt64(filter.ReporterID == ""), ReporterID: filter.ReporterID, IncludeResolved: boolToInt64(filter.IncludeResolved),
		AfterCreatedAt: formatSQLiteTime(after.CreatedAt), AfterID: after.ID, PageSize: int64(filter.PageSize),
	})
	if err != nil {
		return nil, err
	}
	reports := make([]core.ProblemReport, 0, len(rows))
	for _, row := range rows {
		report, err := mapSQLiteProblemReport(row)
		if err != nil {
			return nil, err
		}
		reports = append(reports, report)
	}
	return reports, nil
}

func mapSQLiteProblemReport(row sqlite.ListProblemReportsRow) (core.ProblemReport, error) {
	report := core.ProblemReport{
		ID: row.ID, ReporterID: row.ReporterID, ReporterUsername: row.ReporterUsername, Title: row.Title,
		Problem: core.ProblemKind(row.Problem), Text: row.Body,
		Subject: core.ProblemSubject{
			Kind: core.MediaKind(row.MediaKind), ProviderID: row.ProviderID,
			Season: problemNumberValue(row.SeasonNumber), Episode: problemNumberValue(row.EpisodeNumber),
		},
	}
	var err error
	if report.CreatedAt, err = parseSQLiteTime(row.CreatedAt); err != nil {
		return core.ProblemReport{}, err
	}
	if report.UpdatedAt, err = parseSQLiteTime(row.UpdatedAt); err != nil {
		return core.ProblemReport{}, err
	}
	report.ResolvedAt, err = parseNullableSQLiteTime(row.ResolvedAt)
	return report, err
}

func (r sqliteProblemReportQueries) comments(ctx context.Context, reportID string) ([]core.ProblemComment, error) {
	rows, err := r.q.ListNewestProblemReportComments(ctx, sqlite.ListNewestProblemReportCommentsParams{
		ReportID: reportID, PageSize: core.MaxProblemReportComments,
	})
	if err != nil {
		return nil, err
	}
	comments := make([]core.ProblemComment, 0, len(rows))
	for _, row := range rows {
		createdAt, err := parseSQLiteTime(row.CreatedAt)
		if err != nil {
			return nil, err
		}
		comments = append(comments, core.ProblemComment{
			ID: row.ID, AuthorID: row.AuthorID.String, AuthorUsername: row.AuthorUsername.String, Text: row.Body, CreatedAt: createdAt,
		})
	}
	return comments, nil
}

func (r sqliteProblemReportQueries) addComment(ctx context.Context, reportID string, comment core.ProblemComment) error {
	return r.q.CreateProblemReportComment(ctx, sqlite.CreateProblemReportCommentParams{
		ID: comment.ID, ReportID: reportID, AuthorID: sql.NullString{String: comment.AuthorID, Valid: true},
		Body: comment.Text, CreatedAt: formatSQLiteTime(comment.CreatedAt),
	})
}

func (r sqliteProblemReportQueries) touch(ctx context.Context, id string, at time.Time) (int64, error) {
	return r.q.TouchProblemReport(ctx, sqlite.TouchProblemReportParams{ID: id, UpdatedAt: formatSQLiteTime(at)})
}

func (r sqliteProblemReportQueries) resolve(ctx context.Context, id string, at time.Time) (int64, error) {
	return r.q.ResolveProblemReport(ctx, sqlite.ResolveProblemReportParams{
		ID: id, ResolvedAt: sqliteNullableTime(&at), UpdatedAt: formatSQLiteTime(at),
	})
}

func (r sqliteProblemReportQueries) reopen(ctx context.Context, id string, at time.Time) (int64, error) {
	return r.q.ReopenProblemReport(ctx, sqlite.ReopenProblemReportParams{ID: id, UpdatedAt: formatSQLiteTime(at)})
}

func (r sqliteProblemReportQueries) messageChannels(ctx context.Context) ([]core.NotificationRegistration, error) {
	rows, err := r.q.ListProblemReportChannels(ctx)
	channels := make([]core.NotificationRegistration, 0, len(rows))
	for _, row := range rows {
		channels = append(channels, core.NotificationRegistration{
			ID: row.ID, Kind: core.NotificationKind(row.Kind), ProblemReports: row.ProblemReports != 0,
		})
	}
	return channels, err
}

func (r sqliteProblemReportQueries) reporter(ctx context.Context, reportID string) (problemReporter, error) {
	return readSQLiteReporter(ctx, r.q, reportID)
}

func (r sqliteProblemReportQueries) createMessage(ctx context.Context, row notificationOutboxRow) error {
	return createSQLiteMessage(ctx, r.q, row)
}
