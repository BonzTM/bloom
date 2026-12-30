package http

import (
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type watchLinkResponse struct {
	ServerName string `json:"server_name"`
	URL        string `json:"url"`
}

type mediaServerPublicURLRequest struct {
	PublicURL *string `json:"public_url"`
}

// titleWatchLinks lists where the viewer can open a title the library holds.
func (s *Server) titleWatchLinks(
	r *http.Request, title core.MetadataTitle, availability core.TitleAvailability,
) ([]watchLinkResponse, error) {
	held := availability == core.TitleAvailable || availability == core.TitlePartial
	if !held || s.mediaServerReader == nil {
		return []watchLinkResponse{}, nil
	}
	links, err := s.mediaServerReader.WatchLinks(
		r.Context(), title.Kind, title.ProviderID, hasPermission(r, core.PermissionAdminSettings),
	)
	if err != nil {
		return nil, err
	}
	return mapDTOs(links, watchLinkDTO), nil
}

// itemWatchLinks gives an active catalog item its link on its own server.
func (s *Server) itemWatchLinks(r *http.Request, item core.LibraryItem) ([]watchLinkResponse, error) {
	if item.Archived || s.mediaServerReader == nil {
		return []watchLinkResponse{}, nil
	}
	connection, err := s.mediaServerReader.Get(r.Context(), item.MediaServerID)
	if err != nil {
		return nil, err
	}
	copies := []core.TitleCopy{{Server: connection.Server, ItemID: item.ItemID}}
	return mapDTOs(core.WatchLinks(copies, hasPermission(r, core.PermissionAdminSettings)), watchLinkDTO), nil
}

func watchLinkDTO(link core.WatchLink) watchLinkResponse {
	return watchLinkResponse{ServerName: link.ServerName, URL: link.URL}
}

func (s *Server) handleSetMediaServerPublicURL(w http.ResponseWriter, r *http.Request) {
	id, ok := s.mediaServerID(w, r)
	if !ok {
		return
	}
	if !loginContentTypeSupported(r.Header.Get("Content-Type")) {
		writeError(w, r, s.logger, errUnsupportedMediaType)
		return
	}
	body, err := httputil.DecodeJSON[mediaServerPublicURLRequest](w, r, s.maxBodyBytes)
	if err != nil || body.PublicURL == nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "body", Code: "invalid", Message: "must be one valid JSON object with public_url"}})
		return
	}
	if _, err = core.ValidateMediaServerPublicURL(*body.PublicURL); err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{
			Field: "public_url", Code: "invalid",
			Message: "must be empty or an http or https address of at most 2048 bytes without credentials, query, or fragment",
		}})
		return
	}
	connection, err := s.mediaServerManager.SetPublicURL(r.Context(), id, *body.PublicURL)
	if err != nil {
		s.emitMediaServerAudit(r, "media_server.public_url.set", mediaServerResource(id), "", false, telemetry.AuditFailure, "failed")
		writeError(w, r, s.logger, err)
		return
	}
	s.emitMediaServerAudit(r, "media_server.public_url.set", mediaServerResource(id), connection.Server.Kind,
		connection.Server.AllowInsecure, telemetry.AuditSuccess, "updated")
	writeJSON(w, r, s.logger, http.StatusOK, mediaServerDTO(connection.Server, connection.Capabilities))
}
