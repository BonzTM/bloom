package http

import (
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

type catalogGrowthBucketResponse struct {
	Date    string `json:"date"`
	Total   *int64 `json:"total"`
	Added   int64  `json:"added"`
	Removed *int64 `json:"removed"`
}

type catalogGrowthResponse struct {
	Window       statsWindowResponse           `json:"window"`
	RecordedFrom *time.Time                    `json:"recorded_from"`
	Items        []catalogGrowthBucketResponse `json:"items"`
}

func (s *Server) handleCatalogGrowth(w http.ResponseWriter, r *http.Request) {
	query, fields := catalogGrowthQuery(r, s.clock.Now())
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	growth, err := s.catalog.Growth(r.Context(), query)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, catalogGrowthDTO(growth))
}

// catalogGrowthQuery reads the window as the statistics reports do, so both show
// the same days. A count at the end of a day needs whole ones.
func catalogGrowthQuery(r *http.Request, now time.Time) (core.LibraryGrowthQuery, []httputil.FieldError) {
	values, fields := statsQueryValues(r.URL.RawQuery)
	serverID, fields := statsServer([]string{r.PathValue("id")}, fields)
	libraryID, fields := statsLibrary([]string{r.PathValue("library_id")}, serverID, fields)
	window, fields := statsWindow(values, serverID, now, fields)
	if len(fields) > 0 {
		return core.LibraryGrowthQuery{}, fields
	}
	return core.LibraryGrowthQuery{Window: window.WholeDays(), LibraryID: libraryID}, nil
}

func catalogGrowthDTO(growth core.LibraryGrowth) catalogGrowthResponse {
	items := make([]catalogGrowthBucketResponse, 0, len(growth.Buckets))
	for _, bucket := range growth.Buckets {
		items = append(items, catalogGrowthBucketResponse(bucket))
	}
	return catalogGrowthResponse{
		Window: statsWindowDTO(growth.Window), RecordedFrom: growth.RecordedFrom, Items: items,
	}
}
