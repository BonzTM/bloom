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

type trailResponse struct {
	Items     []trailItemResponse `json:"items"`
	Truncated bool                `json:"truncated"`
}

func (s *Server) handleTitleTrail(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	viewer := core.TrailViewer{AccountID: account.ID, Approver: hasPermission(r, core.PermissionRequestsApprove)}
	found, err := s.trails.Read(r.Context(), viewer, core.TrailTitle{
		Kind: core.MediaKind(r.PathValue("kind")), Provider: core.MetadataProviderKind(r.PathValue("provider")),
		ProviderID: r.PathValue("provider_id"),
	})
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := trailResponse{Items: make([]trailItemResponse, 0, len(found.Items)), Truncated: found.Truncated}
	for _, item := range found.Items {
		response.Items = append(response.Items, trailItemDTO(item))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

func trailItemDTO(item core.TrailItem) trailItemResponse {
	response := trailItemResponse{
		RequestID: item.RequestID, Title: item.Title, Year: item.Year, Requester: item.Requester,
		Status: item.Status, Seasons: item.Seasons, Steps: make([]trailStepResponse, 0, len(item.Steps)),
	}
	for _, step := range item.Steps {
		dto := trailStepResponse{Step: step.Name, At: step.At, LastAt: step.LastAt, Failure: step.Failure}
		if step.Connection != nil {
			dto.Connection = &trailConnectionResponse{Kind: step.Connection.Kind, ID: step.Connection.ID, Name: step.Connection.Name}
		}
		response.Steps = append(response.Steps, dto)
	}
	return response
}
