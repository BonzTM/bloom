package core

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Problem report bounds limit what one person can store.
const (
	MaxProblemReportTextRunes = 2000
	// MaxProblemReportsPerDay and MaxProblemCommentsPerDay count the last 24 hours.
	MaxProblemReportsPerDay  = 20
	MaxProblemCommentsPerDay = 100
	// MaxProblemReportComments stops everybody who does not handle reports. It is
	// also the number of comments that an answer has, the newest ones.
	MaxProblemReportComments = 200
	maxProblemNumber         = 100_000
)

var (
	// ErrProblemAlreadyReported says that the same problem is open. It never says
	// who reported it.
	ErrProblemAlreadyReported = errors.New("this problem is already reported and still open")
	// ErrProblemReportLimit reports too many reports or comments.
	ErrProblemReportLimit = errors.New("problem report limit exceeded")
	// ErrProblemReportFull reports a comment that no later day makes possible.
	ErrProblemReportFull = errors.New("this problem report takes no more comments")
)

// ProblemKind says what is wrong with a title.
type ProblemKind string

// Kinds of problems that a person can report.
const (
	ProblemVideo     ProblemKind = "video"
	ProblemAudio     ProblemKind = "audio"
	ProblemSubtitles ProblemKind = "subtitles"
	ProblemOther     ProblemKind = "other"
)

// Valid reports whether the kind belongs to the closed set.
func (k ProblemKind) Valid() bool {
	return k == ProblemVideo || k == ProblemAudio || k == ProblemSubtitles || k == ProblemOther
}

// Specific reports whether the kind names one problem. ProblemOther does not, so
// two open reports of that kind can be about different problems.
func (k ProblemKind) Specific() bool { return k != ProblemOther }

// ProblemSubject is what a report is about: a title, a season, or an episode.
type ProblemSubject struct {
	Kind       MediaKind
	ProviderID string
	// Season and Episode are nil for the whole title and the whole season.
	Season, Episode *int
}

// Validate checks the shape. Whether the library has it is for the store.
func (s ProblemSubject) Validate() error {
	id, err := strconv.ParseInt(s.ProviderID, 10, 64)
	// Another spelling of the same number would hide that a problem is known.
	if !s.Kind.Valid() || err != nil || id <= 0 || strconv.FormatInt(id, 10) != s.ProviderID {
		return &InvalidArgumentError{Field: "provider_id", Code: "invalid", Message: "must name a movie or a series"}
	}
	if s.Season != nil && (s.Kind != MediaKindSeries || *s.Season < 0 || *s.Season > maxProblemNumber) {
		return &InvalidArgumentError{Field: "season", Code: "invalid", Message: "must be a season of a series"}
	}
	if s.Episode != nil && (s.Season == nil || *s.Episode < 0 || *s.Episode > maxProblemNumber) {
		return &InvalidArgumentError{Field: "episode", Code: "invalid", Message: "must be an episode of the season"}
	}
	return nil
}

// ProblemReport is one person's report. Only that person and people with
// PermissionReportsManage may read it. Text is personal data: it must never
// reach a log, a metric, a trace, a message, or an error.
type ProblemReport struct {
	ID               string
	ReporterID       string
	ReporterUsername string
	Subject          ProblemSubject
	Title            string
	Problem          ProblemKind
	Text             string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	ResolvedAt       *time.Time
	// Comments and CommentCount are set only when one report is read. Comments has
	// the newest MaxProblemReportComments, oldest first.
	Comments     []ProblemComment
	CommentCount int
}

// ProblemComment is one answer. Its author is empty after that account is gone.
type ProblemComment struct {
	ID             string
	AuthorID       string
	AuthorUsername string
	Text           string
	CreatedAt      time.Time
	// FromHandler lets the author write on a full report. It is not stored.
	FromHandler bool
}

// NormalizeProblemText trims a text and checks its bound.
func NormalizeProblemText(value string) (string, error) {
	text := strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
	invalid := strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
	if text == "" || !utf8.ValidString(text) || invalid || utf8.RuneCountInString(text) > MaxProblemReportTextRunes {
		return "", &InvalidArgumentError{Field: "text", Code: "invalid", Message: "must have 1 to 2000 characters"}
	}
	return text, nil
}

// ProblemReportCursor is a stable boundary of the newest-first list.
type ProblemReportCursor struct {
	CreatedAt time.Time
	ID        string
}

// ProblemReportFilter selects a page. An empty ReporterID lists everyone's.
type ProblemReportFilter struct {
	ReporterID      string
	IncludeResolved bool
	After           *ProblemReportCursor
	PageSize        int
}

// ProblemReportReader reads reports. It does not decide who may see them.
type ProblemReportReader interface {
	GetProblemReport(ctx context.Context, id string) (ProblemReport, error)
	ListProblemReports(ctx context.Context, filter ProblemReportFilter) ([]ProblemReport, error)
}

// ProblemReportWriter stores reports and comments within the limits.
type ProblemReportWriter interface {
	// CreateProblemReport sets the title from the library. It reports
	// ErrProblemAlreadyReported, ErrProblemReportLimit, or an
	// InvalidArgumentError when the library does not have the subject.
	CreateProblemReport(ctx context.Context, report ProblemReport) (ProblemReport, error)
	// AddProblemComment reports ErrProblemReportFull or ErrProblemReportLimit.
	AddProblemComment(ctx context.Context, reportID string, comment ProblemComment) error
}

// ProblemReportResolver ends a report and opens it again. Both are idempotent.
type ProblemReportResolver interface {
	ResolveProblemReport(ctx context.Context, id string, at time.Time) error
	// ReopenProblemReport reports ErrProblemAlreadyReported when somebody reported
	// the same problem since.
	ReopenProblemReport(ctx context.Context, id string, at time.Time) error
}

// ProblemReportStore is the complete report persistence boundary.
type ProblemReportStore interface {
	ProblemReportReader
	ProblemReportWriter
	ProblemReportResolver
}
