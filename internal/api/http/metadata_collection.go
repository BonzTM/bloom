package http

import (
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type metadataCollectionRefResponse struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
}

type metadataCollectionResponse struct {
	metadataCollectionRefResponse
	Overview string                           `json:"overview"`
	Parts    []metadataCollectionPartResponse `json:"parts"`
}

type metadataCollectionPartResponse struct {
	metadataDiscoverItemResponse
	ReleaseDate *time.Time `json:"release_date,omitempty"`
}

func (s *Server) handleMetadataCollection(w http.ResponseWriter, r *http.Request) {
	id, err := metadataFilterID(r.PathValue("id"))
	if err != nil {
		s.writeInvalidMetadataID(w, r)
		return
	}
	account, _ := accountFrom(r.Context())
	collection, err := s.metadataDiscovery.Collection(r.Context(), account.ID, id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataCollectionResponse{
		metadataCollectionRefResponse: metadataCollectionRefDTO(collection.MetadataCollectionRef),
		Overview:                      collection.Overview, Parts: mapDTOs(collection.Parts, metadataCollectionPartDTO),
	})
}

func metadataCollectionRefDTO(ref core.MetadataCollectionRef) metadataCollectionRefResponse {
	return metadataCollectionRefResponse{
		ID: ref.ID, Name: ref.Name, PosterPath: ref.PosterPath, BackdropPath: ref.BackdropPath,
	}
}

func metadataCollectionPartDTO(part core.MetadataCollectionPart) metadataCollectionPartResponse {
	return metadataCollectionPartResponse{
		metadataDiscoverItemResponse: metadataDiscoverItemDTO(part.MetadataDiscoverItem), ReleaseDate: part.ReleaseDate,
	}
}
