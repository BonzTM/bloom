package http

import (
	"context"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type connectionReader interface {
	States(ctx context.Context) ([]core.ConnectionState, error)
}

type connectionResponse struct {
	Kind        core.ConnectionKind    `json:"kind"`
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Status      core.ConnectionStatus  `json:"status"`
	CheckedAt   *time.Time             `json:"checked_at,omitempty"`
	FailedSince *time.Time             `json:"failed_since,omitempty"`
	Failure     core.ConnectionFailure `json:"failure,omitempty"`
}

type connectionsResponse struct {
	Items []connectionResponse `json:"items"`
}

func (s *Server) handleListConnections(w http.ResponseWriter, r *http.Request) {
	states, err := s.connections.States(r.Context())
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := connectionsResponse{Items: make([]connectionResponse, 0, len(states))}
	for _, state := range states {
		response.Items = append(response.Items, connectionDTO(state))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

// connectionDTO leaves out a failed check that does not count as a failure yet.
func connectionDTO(state core.ConnectionState) connectionResponse {
	response := connectionResponse{
		Kind: state.Kind, ID: state.ID, Name: state.Name, Status: state.Health.Status(),
	}
	if response.Status != core.ConnectionUnchecked {
		response.CheckedAt = &state.Health.CheckedAt
	}
	if response.Status == core.ConnectionFailed {
		response.FailedSince, response.Failure = state.Health.FailedSince, state.Health.Failure
	}
	return response
}
