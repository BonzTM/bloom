package http

import (
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type metadataPersonResponse struct {
	ID          int                            `json:"id"`
	Name        string                         `json:"name"`
	Biography   string                         `json:"biography"`
	Department  string                         `json:"known_for_department"`
	Birthplace  string                         `json:"birthplace"`
	ProfilePath string                         `json:"profile_path"`
	IMDbID      string                         `json:"imdb_id"`
	Birthday    *time.Time                     `json:"birthday,omitempty"`
	Deathday    *time.Time                     `json:"deathday,omitempty"`
	KnownFor    []metadataDiscoverItemResponse `json:"known_for"`
	Credits     []metadataPersonCreditResponse `json:"credits"`
}

type metadataPersonCreditResponse struct {
	metadataDiscoverItemResponse
	Characters  []string   `json:"characters"`
	Jobs        []string   `json:"jobs"`
	ReleaseDate *time.Time `json:"release_date,omitempty"`
	Popularity  float64    `json:"popularity"`
}

func (s *Server) handleMetadataPerson(w http.ResponseWriter, r *http.Request) {
	id, err := metadataFilterID(r.PathValue("id"))
	if err != nil {
		s.writeInvalidMetadataID(w, r)
		return
	}
	account, _ := accountFrom(r.Context())
	person, err := s.metadataDiscovery.Person(r.Context(), account.ID, id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataPersonDTO(person))
}

func metadataPersonDTO(person core.MetadataPerson) metadataPersonResponse {
	return metadataPersonResponse{
		ID: person.ID, Name: person.Name, Biography: person.Biography, Department: person.Department,
		Birthplace: person.Birthplace, ProfilePath: person.ProfilePath, IMDbID: person.IMDbID,
		Birthday: person.Birthday, Deathday: person.Deathday,
		KnownFor: mapDTOs(person.KnownFor, metadataDiscoverItemDTO), Credits: mapDTOs(person.Credits, metadataPersonCreditDTO),
	}
}

func metadataPersonCreditDTO(credit core.MetadataPersonCredit) metadataPersonCreditResponse {
	return metadataPersonCreditResponse{
		metadataDiscoverItemResponse: metadataDiscoverItemDTO(credit.MetadataDiscoverItem),
		Characters:                   nonNilStrings(credit.Characters), Jobs: nonNilStrings(credit.Jobs),
		ReleaseDate: credit.ReleaseDate, Popularity: credit.Popularity,
	}
}
