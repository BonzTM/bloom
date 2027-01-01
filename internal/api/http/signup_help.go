package http

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type signupHelpRequest struct {
	Text *string `json:"text"`
}

type signupHelpResponse struct {
	Text string `json:"text"`
}

type ownSignupHelpResponse struct {
	MediaServerID   string `json:"media_server_id"`
	MediaServerName string `json:"media_server_name"`
	MediaServerURL  string `json:"media_server_url,omitempty"`
	Username        string `json:"username"`
	Text            string `json:"text"`
}

type ownSignupHelpListResponse struct {
	Items []ownSignupHelpResponse `json:"items"`
}

// everyPermission lets any account with a role through. What the account may
// read on such a route depends on its own data, here its links.
func everyPermission() []core.Permission {
	catalog := core.PermissionCatalog()
	permissions := make([]core.Permission, 0, len(catalog))
	for _, definition := range catalog {
		permissions = append(permissions, definition.ID)
	}
	return permissions
}

func (s *Server) handleGetSignupHelp(w http.ResponseWriter, r *http.Request) {
	id, ok := s.mediaServerID(w, r)
	if !ok {
		return
	}
	help, err := s.signupHelp.GetSignupHelp(r.Context(), id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, signupHelpResponse{Text: help.Text})
}

func (s *Server) handleSetSignupHelp(w http.ResponseWriter, r *http.Request) {
	id, ok := s.mediaServerID(w, r)
	if !ok {
		return
	}
	request, ok := decodeRequest[signupHelpRequest](s, w, r)
	if !ok {
		return
	}
	text, err := request.normalized()
	if err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{
			Field: "text", Code: "invalid",
			Message: fmt.Sprintf("must be a text of at most %d characters without control characters, or empty", core.MaxSignupHelpCharacters),
		}})
		return
	}
	err = s.signupHelp.SetSignupHelp(r.Context(), id, text, s.clockNow())
	s.auditSignupHelp(r, id, err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, signupHelpResponse{Text: text})
}

func (request signupHelpRequest) normalized() (string, error) {
	if request.Text == nil {
		return "", core.ErrInvalidArgument
	}
	return core.NormalizeSignupHelp(*request.Text)
}

func (s *Server) auditSignupHelp(r *http.Request, serverID string, err error) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: "media_server.signup_help.set", Resource: mediaServerResource(serverID),
		Result: telemetry.AuditSuccess, Reason: "updated",
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, "failed"
	}
	s.emitAudit(r, event)
}

// handleOwnSignupHelp lists the help of the servers that the account is linked
// to. It takes no server, so it cannot tell anyone about another one.
func (s *Server) handleOwnSignupHelp(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	links, err := s.accountMediaUsers.List(r.Context(), account.ID, false)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	items, err := s.linkedSignupHelp(r.Context(), links)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, ownSignupHelpListResponse{Items: items})
}

func (s *Server) linkedSignupHelp(
	ctx context.Context, links []core.AccountMediaUser,
) ([]ownSignupHelpResponse, error) {
	items := make([]ownSignupHelpResponse, 0, len(links))
	for _, link := range links {
		help, err := s.signupHelp.GetSignupHelp(ctx, link.MediaServerID)
		// The server can be removed between the two reads.
		if errors.Is(err, core.ErrNotFound) || err == nil && help.Text == "" {
			continue
		}
		if err != nil {
			return nil, err
		}
		items = append(items, ownSignupHelpResponse{
			MediaServerID: link.MediaServerID, MediaServerName: help.MediaServerName,
			MediaServerURL: help.MediaServerURL, Username: link.Username, Text: help.Text,
		})
	}
	return items, nil
}

// inviteSignupHelp returns the help text for a guest who just finished signup.
// A failed read must not turn that into an error.
func (s *Server) inviteSignupHelp(ctx context.Context, mediaServerID string) string {
	if s.signupHelp == nil {
		return ""
	}
	help, err := s.signupHelp.GetSignupHelp(ctx, mediaServerID)
	if err != nil {
		s.logger.WarnContext(ctx, "read signup help after invite", "error", err, "media_server_id", mediaServerID)
		return ""
	}
	return help.Text
}
