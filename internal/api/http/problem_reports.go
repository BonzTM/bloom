package http

import (
	"context"
	"encoding/base64"
	"net/http"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/report"
)

// problemReportService decides who may read and change a report.
type problemReportService interface {
	Create(ctx context.Context, viewer report.Viewer, input report.Input) (core.ProblemReport, error)
	List(ctx context.Context, viewer report.Viewer, input report.ListInput) ([]core.ProblemReport, error)
	Get(ctx context.Context, viewer report.Viewer, id string) (core.ProblemReport, error)
	Comment(ctx context.Context, viewer report.Viewer, id, text string) (core.ProblemReport, error)
	Resolve(ctx context.Context, viewer report.Viewer, id string) (core.ProblemReport, error)
	Reopen(ctx context.Context, viewer report.Viewer, id string) (core.ProblemReport, error)
}

type createProblemReportRequest struct {
	Kind       core.MediaKind   `json:"kind"`
	ProviderID string           `json:"provider_id"`
	Season     *int             `json:"season,omitempty"`
	Episode    *int             `json:"episode,omitempty"`
	Problem    core.ProblemKind `json:"problem"`
	Text       string           `json:"text"`
}

type problemCommentRequest struct {
	Text string `json:"text"`
}

type problemReportResponse struct {
	ID               string           `json:"id"`
	Kind             core.MediaKind   `json:"kind"`
	ProviderID       string           `json:"provider_id"`
	Title            string           `json:"title"`
	Season           *int             `json:"season,omitempty"`
	Episode          *int             `json:"episode,omitempty"`
	Problem          core.ProblemKind `json:"problem"`
	Text             string           `json:"text"`
	ReporterUsername string           `json:"reporter_username"`
	IsOwn            bool             `json:"is_own"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
	ResolvedAt       *time.Time       `json:"resolved_at,omitempty"`
}

type problemCommentResponse struct {
	ID             string    `json:"id"`
	AuthorUsername string    `json:"author_username"`
	IsOwn          bool      `json:"is_own"`
	Text           string    `json:"text"`
	CreatedAt      time.Time `json:"created_at"`
}

type problemReportDetailResponse struct {
	problemReportResponse
	Comments     []problemCommentResponse `json:"comments"`
	CommentCount int                      `json:"comment_count"`
	CanComment   bool                     `json:"can_comment"`
}

type problemReportsResponse struct {
	Items      []problemReportResponse `json:"items"`
	NextCursor string                  `json:"next_cursor"`
}

type problemReportChange func(ctx context.Context, viewer report.Viewer, id string) (core.ProblemReport, error)

func problemViewer(r *http.Request) report.Viewer {
	account, _ := accountFrom(r.Context())
	permissions, _ := permissionsFrom(r.Context())
	return report.Viewer{AccountID: account.ID, Handles: slices.Contains(permissions, core.PermissionReportsManage)}
}

func (s *Server) handleCreateProblemReport(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[createProblemReportRequest](s, w, r)
	if !ok {
		return
	}
	viewer := problemViewer(r)
	created, err := s.problemReports.Create(r.Context(), viewer, report.Input{
		Subject: core.ProblemSubject{
			Kind: request.Kind, ProviderID: request.ProviderID, Season: request.Season, Episode: request.Episode,
		},
		Problem: request.Problem, Text: request.Text,
	})
	s.auditAuthority(r, "problem_report.create", problemReportResource(created.ID), "", err)
	s.writeProblemReport(w, r, http.StatusCreated, viewer, created, err)
}

// handleListProblemReports gives a handler everyone's reports in one list.
func (s *Server) handleListProblemReports(w http.ResponseWriter, r *http.Request) {
	input, size, fields := problemReportPage(r)
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	viewer := problemViewer(r)
	reports, err := s.problemReports.List(r.Context(), viewer, input)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := problemReportsResponse{Items: make([]problemReportResponse, 0, len(reports))}
	if len(reports) > size {
		reports = reports[:size]
		last := reports[size-1]
		response.NextCursor = problemReportCursor(last)
	}
	for _, item := range reports {
		response.Items = append(response.Items, problemReportDTO(item, viewer))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

func problemReportPage(r *http.Request) (report.ListInput, int, []httputil.FieldError) {
	query := r.URL.Query()
	size, sizeProblem := parseMediaServerPageSize(query["page_size"])
	if sizeProblem != "" {
		return report.ListInput{}, 0, []httputil.FieldError{{Field: "page_size", Code: "invalid", Message: sizeProblem}}
	}
	input := report.ListInput{PageSize: size + 1}
	switch query.Get("state") {
	case "", "open":
	case "all":
		input.IncludeResolved = true
	default:
		return report.ListInput{}, 0, []httputil.FieldError{{Field: "state", Code: "invalid", Message: "must be open or all"}}
	}
	if raw := query.Get("cursor"); raw != "" {
		cursor, err := decodeRequestCursor(raw)
		if err != nil {
			return report.ListInput{}, 0, []httputil.FieldError{{Field: "cursor", Code: "invalid", Message: "is invalid"}}
		}
		input.After = &core.ProblemReportCursor{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
	}
	return input, size, nil
}

// problemReportCursor has the form that decodeRequestCursor reads.
func problemReportCursor(last core.ProblemReport) string {
	return base64.RawURLEncoding.EncodeToString([]byte(last.CreatedAt.Format(time.RFC3339Nano) + "|" + last.ID))
}

func (s *Server) handleGetProblemReport(w http.ResponseWriter, r *http.Request) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	viewer := problemViewer(r)
	found, err := s.problemReports.Get(r.Context(), viewer, id)
	s.writeProblemReport(w, r, http.StatusOK, viewer, found, err)
}

func (s *Server) handleCommentProblemReport(w http.ResponseWriter, r *http.Request) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	request, ok := decodeRequest[problemCommentRequest](s, w, r)
	if !ok {
		return
	}
	viewer := problemViewer(r)
	changed, err := s.problemReports.Comment(r.Context(), viewer, id, request.Text)
	s.auditAuthority(r, "problem_report.comment", problemReportResource(id), "", err)
	s.writeProblemReport(w, r, http.StatusCreated, viewer, changed, err)
}

func (s *Server) handleResolveProblemReport(w http.ResponseWriter, r *http.Request) {
	s.changeProblemReport(w, r, "problem_report.resolve", s.problemReports.Resolve)
}

func (s *Server) handleReopenProblemReport(w http.ResponseWriter, r *http.Request) {
	s.changeProblemReport(w, r, "problem_report.reopen", s.problemReports.Reopen)
}

// changeProblemReport leaves the decision to the service: a stranger must get
// 404, and only the reporter may learn that the permission is missing.
func (s *Server) changeProblemReport(w http.ResponseWriter, r *http.Request, action string, change problemReportChange) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	viewer := problemViewer(r)
	changed, err := change(r.Context(), viewer, id)
	s.auditAuthority(r, action, problemReportResource(id), "", err)
	s.writeProblemReport(w, r, http.StatusOK, viewer, changed, err)
}

func (s *Server) writeProblemReport(
	w http.ResponseWriter, r *http.Request, status int, viewer report.Viewer, value core.ProblemReport, err error,
) {
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return
	}
	response := problemReportDetailResponse{
		problemReportResponse: problemReportDTO(value, viewer),
		Comments:              make([]problemCommentResponse, 0, len(value.Comments)),
		CommentCount:          value.CommentCount, CanComment: viewer.CanComment(value),
	}
	for _, comment := range value.Comments {
		response.Comments = append(response.Comments, problemCommentResponse{
			ID: comment.ID, AuthorUsername: comment.AuthorUsername, IsOwn: comment.AuthorID == viewer.AccountID,
			Text: comment.Text, CreatedAt: comment.CreatedAt,
		})
	}
	writeJSON(w, r, s.logger, status, response)
}

func problemReportDTO(value core.ProblemReport, viewer report.Viewer) problemReportResponse {
	return problemReportResponse{
		ID: value.ID, Kind: value.Subject.Kind, ProviderID: value.Subject.ProviderID, Title: value.Title,
		Season: value.Subject.Season, Episode: value.Subject.Episode, Problem: value.Problem, Text: value.Text,
		ReporterUsername: value.ReporterUsername, IsOwn: value.ReporterID == viewer.AccountID,
		CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt, ResolvedAt: value.ResolvedAt,
	}
}

func problemReportResource(id string) string {
	if id == "" {
		return "problem_report:unresolved"
	}
	return "problem_report:" + id
}
