package http

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

// metadataSearchPeople is the kind that searches people only.
const metadataSearchPeople = "person"

type metadataSearchResponse struct {
	Items      []metadataDiscoverItemResponse `json:"items"`
	People     []metadataPersonMatchResponse  `json:"people"`
	NextCursor string                         `json:"next_cursor"`
}

type metadataPersonMatchResponse struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Department  string   `json:"known_for_department"`
	ProfilePath string   `json:"profile_path"`
	KnownFor    []string `json:"known_for"`
}

func (s *Server) handleMetadataSearch(w http.ResponseWriter, r *http.Request) {
	page, err := metadataPage(r)
	if err != nil {
		s.writeInvalidMetadataCursor(w, r)
		return
	}
	input := metadataSearchInput(r.URL.Query(), page)
	if err = core.ValidateMetadataSearch(input); err != nil {
		s.writeRequestError(w, r, err)
		return
	}
	account, ok := accountFrom(r.Context())
	if !ok {
		writeError(w, r, s.logger, errAuthenticationRequired)
		return
	}
	results, err := s.metadataDiscovery.SearchTitles(r.Context(), account.ID, input)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataSearchResponse{
		Items: mapDTOs(results.Titles, metadataDiscoverItemDTO), People: mapDTOs(results.People, metadataPersonMatchDTO),
		NextCursor: nextMetadataCursor(results.Page, results.TotalPages),
	})
}

func metadataSearchInput(query url.Values, page int) core.MetadataSearch {
	input := core.MetadataSearch{Query: query.Get("q"), Page: page}
	switch raw := query.Get("kind"); raw {
	case "":
	case metadataSearchPeople:
		input.PeopleOnly = true
	default:
		kind := core.MediaKind(raw)
		input.Kind = &kind
	}
	return input
}

func metadataPersonMatchDTO(person core.MetadataPersonMatch) metadataPersonMatchResponse {
	return metadataPersonMatchResponse{
		ID: person.ID, Name: person.Name, Department: person.Department, ProfilePath: person.ProfilePath,
		KnownFor: nonNilStrings(person.KnownFor),
	}
}

// nextMetadataCursor returns the cursor of the page after this one, or empty at the end.
func nextMetadataCursor(page, total int) string {
	if page >= total || page >= core.MaxMetadataPage {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(page + 1)))
}

func (s *Server) writeInvalidMetadataCursor(w http.ResponseWriter, r *http.Request) {
	s.writeValidation(w, r, []httputil.FieldError{{Field: "cursor", Code: "invalid", Message: "must be a valid discovery cursor"}})
}
