package http

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	auditSaveRelease = "release.save"
	// savingAtOnce bounds the memory, because a file can have 100 MiB until its last byte
	// has left.
	savingAtOnce = 2
	// saveFileLimit bounds the wait for a place and for the file.
	saveFileLimit    = 90 * time.Second
	maxFileNameBytes = 150
)

type releaseMagnetResponse struct {
	Magnet string `json:"magnet"`
}

// handleSaveRelease sends the file of a result, or the magnet link that the site has
// instead. It is a POST, because it calls the site and counts for its limit: nothing that
// opens links ahead may do that.
func (s *Server) handleSaveRelease(w http.ResponseWriter, r *http.Request) {
	if err := setTransferDeadline(w, saveFileLimit+s.importTransferTimeout, false); err != nil {
		s.failReleaseFile(w, r, core.FoundRelease{}, fmt.Errorf("extend the deadline of a file: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), saveFileLimit)
	defer cancel()
	select {
	case s.saving <- struct{}{}:
		defer func() { <-s.saving }()
	case <-ctx.Done():
		s.failReleaseFile(w, r, core.FoundRelease{}, errAuthenticationBusy)
		return
	}
	account, _ := accountFrom(r.Context())
	release, file, err := s.releaseSearches.SaveFile(ctx, account.ID, r.PathValue("id"))
	if err != nil {
		s.failReleaseFile(w, r, release, err)
		return
	}
	s.auditReleaseFile(r, release, nil)
	if file.Magnet != (core.SecretText{}) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, s.logger, http.StatusOK, releaseMagnetResponse{Magnet: file.Magnet.Reveal()})
		return
	}
	s.sendReleaseFile(w, r, release, file.Data)
}

func (s *Server) sendReleaseFile(w http.ResponseWriter, r *http.Request, release core.FoundRelease, data []byte) {
	kind, ending := "application/x-nzb", ".nzb"
	if release.Protocol == core.IndexerTorznab {
		kind, ending = "application/x-bittorrent", ".torrent"
	}
	header := w.Header()
	header.Set("Content-Type", kind)
	header.Set("Content-Length", strconv.Itoa(len(data)))
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": releaseFileName(release.Title, ending)}))
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if streamingSessionCommitFailed(w) {
		return
	}
	if _, err := w.Write(data); err != nil {
		s.logger.InfoContext(r.Context(), "the file of a release did not arrive", "error", err)
	}
}

// releaseFileName makes a name that every file system takes. The title comes from a site.
func releaseFileName(title, ending string) string {
	name := strings.Map(func(letter rune) rune {
		switch {
		case unicode.Is(unicode.Cf, letter): // Such a mark can turn the ending around.
			return -1
		case letter == utf8.RuneError, unicode.IsControl(letter), strings.ContainsRune(`<>:"/\|?*`, letter):
			return '_'
		default:
			return letter
		}
	}, title)
	if cut := len(name) - len(ending); cut > 0 && strings.EqualFold(name[cut:], ending) {
		name = name[:cut]
	}
	for len(name) > maxFileNameBytes {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	name = strings.TrimLeft(strings.Trim(name, " "), ".")
	name = strings.Trim(name, " .")
	if name == "" {
		name = "release"
	}
	return name + ending
}

func (s *Server) failReleaseFile(w http.ResponseWriter, r *http.Request, release core.FoundRelease, err error) {
	s.auditReleaseFile(r, release, err)
	if pause, ok := errors.AsType[*core.IndexerPauseError](err); ok {
		setRetryAfter(w, pause.Until.Sub(s.clock.Now()))
	}
	writeError(w, r, s.logger, err)
}

func setRetryAfter(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int((wait+time.Second-1)/time.Second))))
}

// auditReleaseFile names the site and the result, and not the title: what somebody looks
// for is personal, and the limit of the site is what an operator asks about.
func (s *Server) auditReleaseFile(r *http.Request, release core.FoundRelease, err error) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: auditSaveRelease, Resource: "release:unresolved", Result: telemetry.AuditSuccess, Reason: "saved",
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if release.SiteID != "" {
		event.Resource = "indexer_site:" + release.SiteID + "/release:" + release.ID
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, releaseFileReason(err)
	}
	s.emitAudit(r, event)
}

func releaseFileReason(err error) string {
	_, code := errorClass(err)
	switch code {
	case codeIndexerCheckFailed:
		return indexer.FailureReason(err)
	case codeIndexerSiteWaits:
		return pauseReason(err)
	default:
		return code
	}
}

// pauseReason is why Bloom makes no call to a site: its daily limit, or its last failure.
func pauseReason(err error) string {
	pause, ok := errors.AsType[*core.IndexerPauseError](err)
	if !ok {
		return ""
	}
	if pause.Pause == core.IndexerPauseLimit {
		return string(core.IndexerPauseLimit)
	}
	return pause.Reason
}

// pauseEnd is when the next call to the site can start.
func pauseEnd(err error) *time.Time {
	if pause, ok := errors.AsType[*core.IndexerPauseError](err); ok {
		return &pause.Until
	}
	if failed, ok := errors.AsType[*core.IndexerError](err); ok && failed.Kind == core.IndexerLoginPaused {
		until := core.NormalizeTime(time.Now().Add(failed.RetryAfter))
		return &until
	}
	return nil
}
