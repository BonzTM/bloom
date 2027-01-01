package db

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

const (
	problemReportDay         = 24 * time.Hour
	maxProblemReportPageSize = 101
	// noProblemNumber stands for the whole title or the whole season.
	noProblemNumber = -1
)

// problemReportQueries hides which engine runs a statement.
type problemReportQueries interface {
	lockAccount(ctx context.Context, accountID string) error
	title(ctx context.Context, itemType string, tmdbID int64) (string, error)
	hasEpisode(ctx context.Context, tmdbID int64, season, from, to int32) (bool, error)
	countReports(ctx context.Context, reporterID string, after time.Time) (int64, error)
	countAuthorComments(ctx context.Context, authorID string, after time.Time) (int64, error)
	countReportComments(ctx context.Context, reportID string) (int64, error)
	hasOpen(ctx context.Context, report core.ProblemReport) (bool, error)
	create(ctx context.Context, report core.ProblemReport) error
	get(ctx context.Context, id string) (core.ProblemReport, error)
	list(ctx context.Context, filter core.ProblemReportFilter, after core.ProblemReportCursor) ([]core.ProblemReport, error)
	comments(ctx context.Context, reportID string) ([]core.ProblemComment, error)
	addComment(ctx context.Context, reportID string, comment core.ProblemComment) error
	touch(ctx context.Context, id string, at time.Time) (int64, error)
	resolve(ctx context.Context, id string, at time.Time) (int64, error)
	reopen(ctx context.Context, id string, at time.Time) (int64, error)
	messageChannels(ctx context.Context) ([]core.NotificationRegistration, error)
	reporter(ctx context.Context, reportID string) (problemReporter, error)
	createMessage(ctx context.Context, row notificationOutboxRow) error
}

type problemReports struct {
	problemReportQueries
	write func(ctx context.Context, work func(problemReportQueries) error) error
}

var _ core.ProblemReportStore = (*problemReports)(nil)

// NewProblemReportStore returns report persistence for one engine.
func NewProblemReportStore(pool *sql.DB, driver config.Driver) (core.ProblemReportStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("problem report store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLiteProblemReports(pool), nil
	case config.DriverPostgres:
		return newPostgresProblemReports(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *problemReports) GetProblemReport(ctx context.Context, id string) (core.ProblemReport, error) {
	if !core.ValidID(id) {
		return core.ProblemReport{}, core.ErrInvalidArgument
	}
	report, err := s.get(ctx, id)
	if err != nil {
		return core.ProblemReport{}, mapNotFound("read problem report", err)
	}
	newestFirst, err := s.comments(ctx, id)
	if err != nil {
		return core.ProblemReport{}, fmt.Errorf("list problem report comments: %w", err)
	}
	count, err := s.countReportComments(ctx, id)
	if err != nil {
		return core.ProblemReport{}, fmt.Errorf("count problem report comments: %w", err)
	}
	slices.Reverse(newestFirst)
	report.Comments, report.CommentCount = newestFirst, max(int(count), len(newestFirst))
	return report, nil
}

func (s *problemReports) ListProblemReports(
	ctx context.Context, filter core.ProblemReportFilter,
) ([]core.ProblemReport, error) {
	if filter.PageSize < 1 || filter.PageSize > maxProblemReportPageSize ||
		(filter.ReporterID != "" && !core.ValidID(filter.ReporterID)) {
		return nil, core.ErrInvalidArgument
	}
	after := core.ProblemReportCursor{CreatedAt: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), ID: "~"}
	if filter.After != nil {
		after = *filter.After
	}
	reports, err := s.list(ctx, filter, after)
	if err != nil {
		return nil, fmt.Errorf("list problem reports: %w", err)
	}
	return reports, nil
}

func (s *problemReports) CreateProblemReport(
	ctx context.Context, report core.ProblemReport,
) (core.ProblemReport, error) {
	if err := report.Subject.Validate(); err != nil {
		return core.ProblemReport{}, err
	}
	if !core.ValidID(report.ID) || !core.ValidID(report.ReporterID) || !report.Problem.Valid() || report.CreatedAt.IsZero() {
		return core.ProblemReport{}, core.ErrInvalidArgument
	}
	text, err := core.NormalizeProblemText(report.Text)
	if err != nil {
		return core.ProblemReport{}, err
	}
	report.Text = text
	err = s.write(ctx, func(q problemReportQueries) error {
		if err = q.lockAccount(ctx, report.ReporterID); err != nil {
			return mapNotFound("lock problem reporter", err)
		}
		if report.Title, err = reportableTitle(ctx, q, report.Subject); err != nil {
			return err
		}
		if err = admitProblemReport(ctx, q, report); err != nil {
			return err
		}
		if err = q.create(ctx, report); err != nil {
			return problemConflict("create problem report", err)
		}
		return enqueueProblemReported(ctx, q, report)
	})
	return report, err
}

// admitProblemReport says that a problem is known before it says that a person
// has reported too much.
func admitProblemReport(ctx context.Context, q problemReportQueries, report core.ProblemReport) error {
	if report.Problem.Specific() {
		open, err := q.hasOpen(ctx, report)
		if err != nil {
			return fmt.Errorf("find open problem report: %w", err)
		}
		if open {
			return core.ErrProblemAlreadyReported
		}
	}
	count, err := q.countReports(ctx, report.ReporterID, report.CreatedAt.Add(-problemReportDay))
	if err != nil {
		return fmt.Errorf("count problem reports: %w", err)
	}
	if count >= core.MaxProblemReportsPerDay {
		return core.ErrProblemReportLimit
	}
	return nil
}

// reportableTitle names a title that the library has now, with the season or the
// episode of the report.
func reportableTitle(ctx context.Context, q problemReportQueries, subject core.ProblemSubject) (string, error) {
	tmdbID, err := strconv.ParseInt(subject.ProviderID, 10, 64)
	if err != nil {
		return "", core.ErrInvalidArgument
	}
	title, err := q.title(ctx, core.CatalogItemType(subject.Kind), tmdbID)
	if err != nil {
		if mapped := mapNotFound("find reported title", err); mapped != core.ErrNotFound { //nolint:errorlint // mapNotFound returns the bare sentinel.
			return "", mapped
		}
		return "", &core.InvalidArgumentError{Field: "provider_id", Code: "not_in_library", Message: "the library does not have this title"}
	}
	if subject.Season == nil {
		return title, nil
	}
	from, to, field := int32(math.MaxInt32), int32(-1), "season"
	if subject.Episode != nil {
		from, to, field = problemNumber(subject.Episode), problemNumber(subject.Episode), "episode"
	}
	has, err := q.hasEpisode(ctx, tmdbID, problemNumber(subject.Season), from, to)
	if err != nil {
		return "", fmt.Errorf("find reported episode: %w", err)
	}
	if !has {
		return "", &core.InvalidArgumentError{Field: field, Code: "not_in_library", Message: "the library does not have this " + field}
	}
	return title, nil
}

func (s *problemReports) AddProblemComment(ctx context.Context, reportID string, comment core.ProblemComment) error {
	if !core.ValidID(reportID) || !core.ValidID(comment.ID) || !core.ValidID(comment.AuthorID) || comment.CreatedAt.IsZero() {
		return core.ErrInvalidArgument
	}
	var err error
	if comment.Text, err = core.NormalizeProblemText(comment.Text); err != nil {
		return err
	}
	return s.write(ctx, func(q problemReportQueries) error {
		if err := q.lockAccount(ctx, comment.AuthorID); err != nil {
			return mapNotFound("lock comment author", err)
		}
		// The update also locks the report, so that its bound holds for all authors.
		rows, err := q.touch(ctx, reportID, comment.CreatedAt)
		if err = requireOneRow(rows, err, "find commented problem report"); err != nil {
			return err
		}
		if err := admitProblemComment(ctx, q, reportID, comment); err != nil {
			return err
		}
		return wrapDB("create problem report comment", q.addComment(ctx, reportID, comment))
	})
}

// admitProblemComment names the limit that never ends before the one that does.
func admitProblemComment(ctx context.Context, q problemReportQueries, reportID string, comment core.ProblemComment) error {
	onReport, err := q.countReportComments(ctx, reportID)
	if err != nil {
		return fmt.Errorf("count report comments: %w", err)
	}
	if onReport >= core.MaxProblemReportComments && !comment.FromHandler {
		return core.ErrProblemReportFull
	}
	byAuthor, err := q.countAuthorComments(ctx, comment.AuthorID, comment.CreatedAt.Add(-problemReportDay))
	if err != nil {
		return fmt.Errorf("count author comments: %w", err)
	}
	if byAuthor >= core.MaxProblemCommentsPerDay {
		return core.ErrProblemReportLimit
	}
	return nil
}

func (s *problemReports) ResolveProblemReport(ctx context.Context, id string, at time.Time) error {
	return s.change(ctx, id, func(q problemReportQueries) (int64, error) {
		rows, err := q.resolve(ctx, id, at)
		if err != nil || rows == 0 {
			return rows, err
		}
		return rows, enqueueProblemResolved(ctx, q, id, at)
	})
}

// ReopenProblemReport leaves a message about the end where it is. The worker sends
// one only while the resolution that it names still holds.
func (s *problemReports) ReopenProblemReport(ctx context.Context, id string, at time.Time) error {
	return s.change(ctx, id, func(q problemReportQueries) (int64, error) { return q.reopen(ctx, id, at) })
}

// change accepts a report that is already in the wanted state.
func (s *problemReports) change(
	ctx context.Context, id string, update func(problemReportQueries) (int64, error),
) error {
	if !core.ValidID(id) {
		return core.ErrInvalidArgument
	}
	return s.write(ctx, func(q problemReportQueries) error {
		rows, err := update(q)
		if err != nil || rows == 1 {
			return problemConflict("change problem report", err)
		}
		_, err = q.get(ctx, id)
		if err != nil {
			return mapNotFound("find problem report", err)
		}
		return nil
	})
}

// problemConflict names a second open report for the same problem.
func problemConflict(operation string, err error) error {
	if isUniqueError(err) {
		return core.ErrProblemAlreadyReported
	}
	return wrapDB(operation, err)
}

func problemNumber(value *int) int32 {
	if value == nil {
		return noProblemNumber
	}
	return int32(*value) //nolint:gosec // ProblemSubject.Validate bounds it.
}

func problemNumberValue(value int64) *int {
	if value == noProblemNumber {
		return nil
	}
	return new(int(value))
}
