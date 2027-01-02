package http

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader/queue"
	"github.com/BonzTM/bloom/internal/httputil"
)

// downloadRemovals takes jobs out of their client. *queue.Remover satisfies it.
type downloadRemovals interface {
	Plan(ctx context.Context, id string) (core.DownloadRemovalPlan, error)
	Remove(ctx context.Context, id string, way core.DownloadRemovalWay) (core.Download, error)
}

// downloadRemovalPlanResponse is what a person has to know before they decide.
type downloadRemovalPlanResponse struct {
	Way     core.DownloadRemovalWay     `json:"way,omitempty"`
	Refusal core.DownloadRemovalRefusal `json:"refusal,omitempty"`
	Size    int64                       `json:"size,omitempty"`
	Folder  string                      `json:"folder,omitempty"`
	// Inside says that the files are in a folder with the name of the job inside of Folder.
	Inside bool `json:"inside,omitempty"`
	// Seeding is absent when the site asks for nothing.
	Seeding *downloadSeedingResponse `json:"seeding,omitempty"`
}

// downloadSeedingResponse is what the site asks for, and what the torrent has.
type downloadSeedingResponse struct {
	AskedMinutes int64   `json:"asked_minutes,omitempty"`
	AskedRatio   float64 `json:"asked_ratio,omitempty"`
	Minutes      int64   `json:"minutes"`
	Ratio        float64 `json:"ratio"`
}

func downloadRemovalPlanDTO(plan core.DownloadRemovalPlan) downloadRemovalPlanResponse {
	response := downloadRemovalPlanResponse{Way: plan.Way, Refusal: plan.Refusal, Size: plan.Size, Folder: plan.Folder, Inside: plan.Inside}
	if plan.Asked != (core.Seeding{}) {
		response.Seeding = &downloadSeedingResponse{
			AskedMinutes: int64(plan.Asked.Time / time.Minute), AskedRatio: float64(plan.Asked.Percent) / 100,
			Minutes: int64(plan.Seeded.Time / time.Minute), Ratio: float64(plan.Seeded.Percent) / 100,
		}
	}
	return response
}

type removeDownloadRequest struct {
	Way core.DownloadRemovalWay `json:"way"`
}

// downloadRemovalResponse is a removal without an answer.
type downloadRemovalResponse struct {
	Way   core.DownloadRemovalWay   `json:"way"`
	State core.DownloadRemovalState `json:"state"`
	At    time.Time                 `json:"at"`
}

func downloadRemovalDTO(download core.Download, now time.Time) *downloadRemovalResponse {
	state := download.RemovalState(now)
	if state == "" {
		return nil
	}
	return &downloadRemovalResponse{Way: download.Removal.Way, State: state, At: download.Removal.At}
}

func (s *Server) handlePlanDownloadRemoval(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok || !s.allowDownloadRemoval(w, r) {
		return
	}
	plan, err := s.downloadRemovals.Plan(r.Context(), id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, downloadRemovalPlanDTO(plan))
}

func (s *Server) handleRemoveDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	request, ok := decodeRequest[removeDownloadRequest](s, w, r)
	if !ok {
		return
	}
	if !request.Way.Valid() {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "way", Code: "invalid", Message: "must be keep_files or pause, as the question says"}})
		return
	}
	if !s.allowDownloadRemoval(w, r) {
		return
	}
	download, err := s.downloadRemovals.Remove(r.Context(), id, request.Way)
	s.auditDownload(r, "remove", id, err != nil, removalReason(request.Way, download, err))
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, downloadDTO(download, s.clock.Now()))
}

// removalReason says in the security log what Bloom did, or why not.
func removalReason(way core.DownloadRemovalWay, download core.Download, err error) string {
	if _, failed := errors.AsType[*core.DownloadClientError](err); failed {
		return downloadClientFailureReason(err)
	}
	if err != nil {
		return downloadReason(err)
	}
	if !download.Removal.At.IsZero() {
		return string(way) + "_unclear"
	}
	return string(way)
}

// allowDownloadRemoval gives the answer the time for the calls to the client.
func (s *Server) allowDownloadRemoval(w http.ResponseWriter, r *http.Request) bool {
	if err := setTransferDeadline(w, queue.RemovalLimit()+moduleAnswerReserve, false); err != nil {
		writeError(w, r, s.logger, err)
		return false
	}
	return true
}
