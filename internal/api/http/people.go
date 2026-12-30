package http

import (
	"encoding/base64"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
)

type peopleServerResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ManageUsers bool   `json:"manage_users"`
	SetPassword bool   `json:"set_password"`
}

type peopleServersResponse struct {
	Items      []peopleServerResponse `json:"items"`
	NextCursor string                 `json:"next_cursor"`
}

type libraryChoiceResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type libraryChoicesResponse struct {
	Items []libraryChoiceResponse `json:"items"`
}

type libraryAccessBody struct {
	All        bool     `json:"all"`
	LibraryIDs []string `json:"library_ids"`
}

type personAccountResponse struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

type personResponse struct {
	ID                 string                 `json:"id"`
	Name               string                 `json:"name"`
	Administrator      bool                   `json:"administrator"`
	Disabled           bool                   `json:"disabled"`
	LastSeenAt         *time.Time             `json:"last_seen_at,omitempty"`
	LibraryAccess      libraryAccessBody      `json:"library_access"`
	BlockedLibraryIDs  []string               `json:"blocked_library_ids,omitempty"`
	AllowDownloads     bool                   `json:"allow_downloads"`
	AllowLiveTV        bool                   `json:"allow_live_tv"`
	MaxActiveSessions  int                    `json:"max_active_sessions"`
	RemoteBitrateLimit int64                  `json:"remote_bitrate_limit"`
	Account            *personAccountResponse `json:"account,omitempty"`
	Expiry             *personExpiryResponse  `json:"expiry,omitempty"`
}

type personExpiryResponse struct {
	ExpiresAt time.Time                  `json:"expires_at"`
	Action    core.MediaUserExpiryAction `json:"action"`
	State     core.MediaUserExpiryState  `json:"state"`
	LastError string                     `json:"last_error,omitempty"`
}

type peopleResponse struct {
	Items   []personResponse `json:"items"`
	Skipped int              `json:"skipped"`
}

func (s *Server) handleListPeopleServers(w http.ResponseWriter, r *http.Request) {
	after, size, fields := mediaServerPageParams(r)
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	servers, err := s.people.ListServers(r.Context(), after, size+1)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := peopleServersResponse{Items: make([]peopleServerResponse, 0, min(len(servers), size))}
	for index, server := range servers {
		if index == size {
			last := core.MediaServerNameKey(servers[size-1].Name)
			response.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(last))
			break
		}
		response.Items = append(response.Items, peopleServerResponse(server))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

func (s *Server) handleListPeopleLibraries(w http.ResponseWriter, r *http.Request) {
	serverID, ok := accountMediaPathID(w, r, s, "media_server_id")
	if !ok {
		return
	}
	libraries, err := s.people.Libraries(r.Context(), serverID)
	if err != nil {
		s.writeMediaServerError(w, r, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, libraryChoicesDTO(libraries))
}

func (s *Server) handleListPeople(w http.ResponseWriter, r *http.Request) {
	serverID, ok := accountMediaPathID(w, r, s, "media_server_id")
	if !ok {
		return
	}
	people, err := s.people.List(r.Context(), serverID)
	if err != nil {
		s.writeMediaServerError(w, r, err)
		return
	}
	response := peopleResponse{Items: make([]personResponse, 0, len(people.Items)), Skipped: people.Skipped}
	for _, person := range people.Items {
		response.Items = append(response.Items, personDTO(person))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

func libraryChoicesDTO(libraries []core.Library) libraryChoicesResponse {
	items := make([]libraryChoiceResponse, 0, len(libraries))
	for _, library := range libraries {
		items = append(items, libraryChoiceResponse{ID: library.ID, Name: library.Name})
	}
	return libraryChoicesResponse{Items: items}
}

func personDTO(person mediauser.Person) personResponse {
	user := person.User
	response := personResponse{
		ID: user.ID, Name: user.Name, Administrator: user.Administrator, Disabled: user.Disabled,
		LastSeenAt:        user.LastSeenAt,
		LibraryAccess:     libraryAccessBody{All: user.Libraries.All, LibraryIDs: append([]string{}, user.Libraries.IDs...)},
		BlockedLibraryIDs: user.BlockedLibraryIDs,
		AllowDownloads:    user.AllowDownloads, AllowLiveTV: user.AllowLiveTV,
		MaxActiveSessions: user.MaxActiveSessions, RemoteBitrateLimit: user.RemoteBitrateLimit,
	}
	if person.Account != nil {
		response.Account = &personAccountResponse{ID: person.Account.AccountID, Username: person.Account.Username}
	}
	if person.Expiry != nil {
		response.Expiry = &personExpiryResponse{
			ExpiresAt: person.Expiry.ExpiresAt, Action: person.Expiry.Action,
			State: person.Expiry.State, LastError: person.Expiry.LastError,
		}
	}
	return response
}
