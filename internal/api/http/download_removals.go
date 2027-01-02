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
	Remove(ctx context.Context, id string, way core.DownloadRemovalWay, fingerprint string) (core.Download, error)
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
	// Deletion is absent for a client that cannot delete the files of one job alone.
	Deletion *downloadDeletionResponse `json:"deletion,omitempty"`
}

// maxShownFiles bounds the list for the reader. Count and Size are for all of them.
const maxShownFiles = 20

// downloadDeletionResponse is what would be gone. Either Refusal is set, or the rest.
type downloadDeletionResponse struct {
	Refusal     core.DownloadDeletionRefusal `json:"refusal,omitempty"`
	Fingerprint string                       `json:"fingerprint,omitempty"`
	Count       int                          `json:"count,omitempty"`
	Size        int64                        `json:"size,omitempty"`
	Files       []downloadFileResponse       `json:"files,omitempty"`
	// Trash says that they go to the trash of the client, where they still take space.
	Trash bool `json:"trash,omitempty"`
}

type downloadFileResponse struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

func downloadDeletionDTO(plan *core.DownloadDeletionPlan) *downloadDeletionResponse {
	if plan == nil {
		return nil
	}
	if plan.Refusal != "" {
		return &downloadDeletionResponse{Refusal: plan.Refusal}
	}
	response := &downloadDeletionResponse{Fingerprint: plan.Fingerprint, Count: len(plan.Files), Trash: plan.Trash}
	for index, file := range plan.Files {
		response.Size += file.Size
		if index < maxShownFiles {
			response.Files = append(response.Files, downloadFileResponse(file))
		}
	}
	return response
}

// downloadSeedingResponse is what the site asks for, and what the torrent has.
type downloadSeedingResponse struct {
	AskedMinutes int64   `json:"asked_minutes,omitempty"`
	AskedRatio   float64 `json:"asked_ratio,omitempty"`
	Minutes      int64   `json:"minutes"`
	Ratio        float64 `json:"ratio"`
}

func downloadRemovalPlanDTO(plan core.DownloadRemovalPlan) downloadRemovalPlanResponse {
	response := downloadRemovalPlanResponse{Way: plan.Way, Refusal: plan.Refusal, Size: plan.Size, Folder: plan.Folder, Inside: plan.Inside, Deletion: downloadDeletionDTO(plan.Deletion)}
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
	// Fingerprint is the one of the question. Only a deletion has it, and always.
	Fingerprint string `json:"fingerprint"`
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
		s.writeValidation(w, r, []httputil.FieldError{{Field: "way", Code: "invalid", Message: "must be keep_files, pause, or delete_files, as the question says"}})
		return
	}
	if (request.Way == core.DownloadRemovalDeletesFiles) != (request.Fingerprint != "") || len(request.Fingerprint) > maxFingerprint {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "fingerprint", Code: "invalid", Message: "must be the one of the question, and only for delete_files"}})
		return
	}
	if !s.allowDownloadRemoval(w, r) {
		return
	}
	download, err := s.downloadRemovals.Remove(r.Context(), id, request.Way, request.Fingerprint)
	s.auditDownload(r, "remove", id, err != nil, removalReason(request.Way, download, err))
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, downloadDTO(download, s.clock.Now()))
}

// maxFingerprint is longer than each one.
const maxFingerprint = 200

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
