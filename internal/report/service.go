// Package report lets people report a problem with a title in the library, and
// lets handlers answer and resolve it.
package report

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// Viewer is the signed-in person, and whether they handle the reports of others.
type Viewer struct {
	AccountID string
	Handles   bool
}

// CanComment reports whether the report still takes a comment of this person.
func (v Viewer) CanComment(report core.ProblemReport) bool {
	return v.Handles || report.CommentCount < core.MaxProblemReportComments
}

// Input is a new report.
type Input struct {
	Subject core.ProblemSubject
	Problem core.ProblemKind
	Text    string
}

// ListInput selects one page.
type ListInput struct {
	IncludeResolved bool
	After           *core.ProblemReportCursor
	PageSize        int
}

// Service decides who may read and change a report.
type Service struct {
	store core.ProblemReportStore
	clock core.Clock
}

// NewService constructs the report service.
func NewService(store core.ProblemReportStore, clock core.Clock) (*Service, error) {
	if store == nil || clock == nil {
		return nil, errors.New("problem report service: all dependencies are required")
	}
	return &Service{store: store, clock: clock}, nil
}

// Create stores a report about something that the library has.
func (s *Service) Create(ctx context.Context, viewer Viewer, input Input) (core.ProblemReport, error) {
	text, err := core.NormalizeProblemText(input.Text)
	if err != nil {
		return core.ProblemReport{}, err
	}
	if !input.Problem.Valid() {
		return core.ProblemReport{}, &core.InvalidArgumentError{
			Field: "problem", Code: "invalid", Message: "must be video, audio, subtitles, or other",
		}
	}
	id, err := core.NewID()
	if err != nil {
		return core.ProblemReport{}, fmt.Errorf("create problem report id: %w", err)
	}
	now := s.now()
	created, err := s.store.CreateProblemReport(ctx, core.ProblemReport{
		ID: id, ReporterID: viewer.AccountID, Subject: input.Subject, Problem: input.Problem, Text: text,
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return core.ProblemReport{}, err
	}
	return s.store.GetProblemReport(ctx, created.ID)
}

// List returns everyone's reports to a handler, and their own to anyone else.
func (s *Service) List(ctx context.Context, viewer Viewer, input ListInput) ([]core.ProblemReport, error) {
	filter := core.ProblemReportFilter{
		IncludeResolved: input.IncludeResolved, After: input.After, PageSize: input.PageSize,
	}
	if !viewer.Handles {
		filter.ReporterID = viewer.AccountID
	}
	return s.store.ListProblemReports(ctx, filter)
}

// Get answers ErrNotFound for the report of somebody else, as for one that does
// not exist.
func (s *Service) Get(ctx context.Context, viewer Viewer, id string) (core.ProblemReport, error) {
	report, err := s.store.GetProblemReport(ctx, id)
	if err != nil {
		return core.ProblemReport{}, err
	}
	if !viewer.Handles && (viewer.AccountID == "" || report.ReporterID != viewer.AccountID) {
		return core.ProblemReport{}, core.ErrNotFound
	}
	return report, nil
}

// Comment adds an answer of the reporter or a handler.
func (s *Service) Comment(ctx context.Context, viewer Viewer, id, value string) (core.ProblemReport, error) {
	if _, err := s.Get(ctx, viewer, id); err != nil {
		return core.ProblemReport{}, err
	}
	text, err := core.NormalizeProblemText(value)
	if err != nil {
		return core.ProblemReport{}, err
	}
	commentID, err := core.NewID()
	if err != nil {
		return core.ProblemReport{}, fmt.Errorf("create problem report comment id: %w", err)
	}
	if err := s.store.AddProblemComment(ctx, id, core.ProblemComment{
		ID: commentID, AuthorID: viewer.AccountID, Text: text, CreatedAt: s.now(), FromHandler: viewer.Handles,
	}); err != nil {
		return core.ProblemReport{}, err
	}
	return s.Get(ctx, viewer, id)
}

// Resolve ends a report. Only a handler may: the reporter gets ErrForbidden, and
// anybody else ErrNotFound.
func (s *Service) Resolve(ctx context.Context, viewer Viewer, id string) (core.ProblemReport, error) {
	return s.change(ctx, viewer, id, s.store.ResolveProblemReport)
}

// Reopen opens a resolved report again, under the same rule.
func (s *Service) Reopen(ctx context.Context, viewer Viewer, id string) (core.ProblemReport, error) {
	return s.change(ctx, viewer, id, s.store.ReopenProblemReport)
}

func (s *Service) change(
	ctx context.Context, viewer Viewer, id string, update func(context.Context, string, time.Time) error,
) (core.ProblemReport, error) {
	if _, err := s.Get(ctx, viewer, id); err != nil {
		return core.ProblemReport{}, err
	}
	if !viewer.Handles {
		return core.ProblemReport{}, core.ErrForbidden
	}
	if err := update(ctx, id, s.now()); err != nil {
		return core.ProblemReport{}, err
	}
	return s.Get(ctx, viewer, id)
}

func (s *Service) now() time.Time { return core.NormalizeTime(s.clock.Now()) }
