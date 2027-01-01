package http

import (
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type alertResponse struct {
	ID       string         `json:"id"`
	Kind     core.AlertKind `json:"kind"`
	Name     string         `json:"name"`
	Reason   string         `json:"reason"`
	Since    time.Time      `json:"since"`
	OpenedAt time.Time      `json:"opened_at"`
	Quiet    bool           `json:"quiet"`
}

type alertsResponse struct {
	Items []alertResponse `json:"items"`
}

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	alerts, err := s.alerts.ListOpenAlerts(r.Context())
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := alertsResponse{Items: make([]alertResponse, 0, len(alerts))}
	for _, alert := range alerts {
		response.Items = append(response.Items, alertResponse{
			ID: alert.ID, Kind: alert.Kind, Name: alert.Name, Reason: alert.Reason,
			Since: alert.Since, OpenedAt: *alert.OpenedAt, Quiet: alert.Quiet,
		})
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}
