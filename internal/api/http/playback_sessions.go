package http

import (
	"context"
	"errors"
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// sessionController sends commands to live sessions on a registered server.
type sessionController interface {
	StopSession(ctx context.Context, serverID string, target core.PlaybackSessionTarget) error
	MessageSession(ctx context.Context, serverID string, target core.PlaybackSessionTarget, text string) error
}

type sessionMessageRequest struct {
	Text string `json:"text"`
}

func (s *Server) handleStopWatch(w http.ResponseWriter, r *http.Request) {
	s.controlWatch(w, r, "playback.session.stop",
		func(ctx context.Context, watch core.PlaybackWatch) error {
			return s.sessionController.StopSession(ctx, watch.MediaServerID, sessionTarget(watch))
		})
}

func (s *Server) handleMessageWatch(w http.ResponseWriter, r *http.Request) {
	if !loginContentTypeSupported(r.Header.Get("Content-Type")) {
		writeError(w, r, s.logger, errUnsupportedMediaType)
		return
	}
	request, err := httputil.DecodeJSON[sessionMessageRequest](w, r, s.maxBodyBytes)
	if err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "body", Code: "invalid", Message: "must be one valid JSON object"}})
		return
	}
	if !core.ValidSessionMessage(request.Text) {
		s.writeValidation(w, r, []httputil.FieldError{{
			Field: "text", Code: "invalid",
			Message: "must be 1 through 500 bytes on one line without surrounding whitespace",
		}})
		return
	}
	s.controlWatch(w, r, "playback.session.message",
		func(ctx context.Context, watch core.PlaybackWatch) error {
			return s.sessionController.MessageSession(ctx, watch.MediaServerID, sessionTarget(watch), request.Text)
		})
}

func sessionTarget(watch core.PlaybackWatch) core.PlaybackSessionTarget {
	return core.PlaybackSessionTarget{
		SessionID: watch.ServerSessionID, MediaUserID: watch.MediaUserID, ItemID: watch.ItemID,
	}
}

// controlWatch sends one command to the session behind an open watch and
// records the outcome. The audit never carries the message text.
func (s *Server) controlWatch(
	w http.ResponseWriter, r *http.Request, action string,
	send func(context.Context, core.PlaybackWatch) error,
) {
	id, ok := s.playbackWatchID(w, r)
	if !ok {
		return
	}
	watch, err := s.playbackReader.GetWatch(r.Context(), id)
	if err == nil {
		err = sendToOpenWatch(r.Context(), watch, send)
	}
	if err != nil {
		s.emitMediaServerAudit(r, action, watchResource(id), "", false, telemetry.AuditFailure, sessionFailureReason(err))
		s.writeMediaServerError(w, r, err)
		return
	}
	s.emitMediaServerAudit(r, action, watchResource(id), "", false, telemetry.AuditSuccess, "sent")
	w.WriteHeader(http.StatusNoContent)
}

func sendToOpenWatch(
	ctx context.Context, watch core.PlaybackWatch, send func(context.Context, core.PlaybackWatch) error,
) error {
	if watch.State == core.WatchStopped || !sessionTarget(watch).Valid() {
		return core.ErrPlaybackSessionEnded
	}
	return send(ctx, watch)
}

func sessionFailureReason(err error) string {
	switch {
	case errors.Is(err, core.ErrPlaybackSessionEnded):
		return codeSessionEnded
	case errors.Is(err, core.ErrPlaybackSessionNotControllable):
		return codeSessionNotControllable
	case errors.Is(err, core.ErrNotFound):
		return codeNotFound
	default:
		return "failed"
	}
}

func watchResource(id string) string { return "watch:" + id }
