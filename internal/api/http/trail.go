package http

import (
	"context"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/trail"
)

type trailReader interface {
	Read(ctx context.Context, viewer core.TrailViewer, title core.TrailTitle) (trail.Trail, error)
}

type trailConnectionResponse struct {
	Kind core.ConnectionKind `json:"kind"`
	ID   string              `json:"id"`
	Name string              `json:"name"`
}

type trailStepResponse struct {
	Step       core.TrailStepName       `json:"step"`
	At         *time.Time               `json:"at,omitempty"`
	LastAt     *time.Time               `json:"last_at,omitempty"`
	Failure    core.TrailFailure        `json:"failure,omitempty"`
	Connection *trailConnectionResponse `json:"connection,omitempty"`
}

type trailItemResponse struct {
	RequestID string              `json:"request_id"`
	Title     string              `json:"title"`
	Year      int                 `json:"year"`
	Requester string              `json:"requester_username,omitempty"`
	Status    core.RequestStatus  `json:"status"`
	Seasons   []int               `json:"seasons"`
	Steps     []trailStepResponse `json:"steps"`
}

// trailDownloadResponse has names and an ID only for an approver who manages downloads.
type trailDownloadResponse struct {
	ID      string              `json:"id,omitempty"`
	Title   string              `json:"title"`
	Year    int                 `json:"year"`
	Season  *int                `json:"season,omitempty"`
	Episode *int                `json:"episode,omitempty"`
	Release string              `json:"release,omitempty"`
	Folder  string              `json:"folder,omitempty"`
	Steps   []trailStepResponse `json:"steps"`
}

type trailResponse struct {
	Items              []trailItemResponse     `json:"items"`
	Truncated          bool                    `json:"truncated"`
	Downloads          []trailDownloadResponse `json:"downloads"`
	DownloadsTruncated bool                    `json:"downloads_truncated"`
}

func (s *Server) handleTitleTrail(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	viewer := core.TrailViewer{AccountID: account.ID, Approver: hasPermission(r, core.PermissionRequestsApprove), Downloads: hasPermission(r, core.PermissionDownloadsManage)}
	found, err := s.trails.Read(r.Context(), viewer, core.TrailTitle{
		Kind: core.MediaKind(r.PathValue("kind")), Provider: core.MetadataProviderKind(r.PathValue("provider")),
		ProviderID: r.PathValue("provider_id"),
	})
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := trailResponse{
		Items: make([]trailItemResponse, 0, len(found.Items)), Truncated: found.Truncated,
		Downloads: make([]trailDownloadResponse, 0, len(found.Downloads)), DownloadsTruncated: found.OlderDownloads,
	}
	for _, item := range found.Items {
		response.Items = append(response.Items, trailItemDTO(item))
	}
	for _, download := range found.Downloads {
		response.Downloads = append(response.Downloads, trailDownloadResponse{
			ID: download.ID, Title: download.Title, Year: download.Year, Season: download.Season, Episode: download.Episode,
			Release: download.Release, Folder: download.Folder, Steps: trailStepDTOs(download.Steps),
		})
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

func trailItemDTO(item core.TrailItem) trailItemResponse {
	return trailItemResponse{
		RequestID: item.RequestID, Title: item.Title, Year: item.Year, Requester: item.Requester,
		Status: item.Status, Seasons: item.Seasons, Steps: trailStepDTOs(item.Steps),
	}
}

func trailStepDTOs(steps []core.TrailStep) []trailStepResponse {
	response := make([]trailStepResponse, 0, len(steps))
	for _, step := range steps {
		dto := trailStepResponse{Step: step.Name, At: step.At, LastAt: step.LastAt, Failure: step.Failure}
		if step.Connection != nil {
			dto.Connection = &trailConnectionResponse{Kind: step.Connection.Kind, ID: step.Connection.ID, Name: step.Connection.Name}
		}
		response = append(response, dto)
	}
	return response
}
