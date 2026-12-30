package http

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

type metadataWatchRegionsResponse struct {
	DefaultRegion string                    `json:"default_region"`
	Items         []metadataCountryResponse `json:"items"`
}

type metadataWatchOptionsResponse struct {
	Region string                          `json:"region"`
	Items  []metadataWatchProviderResponse `json:"items"`
}

type metadataNamedResponse struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func (s *Server) handleMetadataBrowseMovies(w http.ResponseWriter, r *http.Request) {
	s.handleMetadataBrowse(w, r, core.MetadataMoviesBrowse, core.MediaKindMovie)
}

func (s *Server) handleMetadataBrowseSeries(w http.ResponseWriter, r *http.Request) {
	s.handleMetadataBrowse(w, r, core.MetadataSeriesBrowse, core.MediaKindSeries)
}

func (s *Server) handleMetadataBrowse(
	w http.ResponseWriter, r *http.Request, list core.MetadataDiscoverList, kind core.MediaKind,
) {
	filter, problems := parseMetadataFilter(r.URL.Query(), kind)
	if len(problems) > 0 {
		s.writeValidation(w, r, problems)
		return
	}
	s.discover(w, r, core.MetadataDiscover{List: list, Filter: &filter})
}

// filterQuery reads browse parameters and collects one problem per bad field.
type filterQuery struct {
	values   url.Values
	problems []httputil.FieldError
}

func parseMetadataFilter(values url.Values, kind core.MediaKind) (core.MetadataFilter, []httputil.FieldError) {
	query := &filterQuery{values: values}
	filter := core.MetadataFilter{
		Genres:     query.ids("genres", core.MaxMetadataFilterGenres),
		YearFrom:   query.number("year_from", core.MinMetadataFilterYear, core.MaxMetadataFilterYear),
		YearTo:     query.number("year_to", core.MinMetadataFilterYear, core.MaxMetadataFilterYear),
		Language:   query.code("language", core.ValidLanguageCode, "must be a two-letter language code"),
		MinRating:  query.number("rating", 1, core.MaxMetadataFilterRating),
		RuntimeMin: query.number("runtime_min", 1, core.MaxMetadataFilterRuntime),
		RuntimeMax: query.number("runtime_max", 1, core.MaxMetadataFilterRuntime),
		Providers:  query.ids("providers", core.MaxMetadataFilterProviders),
		Region:     query.code("region", core.ValidRegionCode, "must be a two-letter country code"),
		StudioID:   query.kindID("studio", kind == core.MediaKindMovie, "applies to movies only"),
		NetworkID:  query.kindID("network", kind == core.MediaKindSeries, "applies to series only"),
		KeywordID:  query.number("keyword", 1, core.MaxMetadataFilterID),
		Sort:       query.sort(),
	}
	query.ordered("year_to", filter.YearFrom, filter.YearTo, "must not be before year_from")
	query.ordered("runtime_max", filter.RuntimeMin, filter.RuntimeMax, "must not be below runtime_min")
	return filter, query.problems
}

func (q *filterQuery) reject(field, message string) {
	q.problems = append(q.problems, httputil.FieldError{Field: field, Code: "invalid", Message: message})
}

// single returns the field's only value; a repeated field is a problem.
func (q *filterQuery) single(field string) (string, bool) {
	values, present := q.values[field]
	if !present {
		return "", false
	}
	if len(values) != 1 {
		q.reject(field, "must appear once")
		return "", false
	}
	return values[0], true
}

func (q *filterQuery) number(field string, minimum, maximum int) int {
	raw, present := q.single(field)
	if !present {
		return 0
	}
	value, err := metadataFilterID(raw)
	if err != nil || value < minimum || value > maximum {
		q.reject(field, "must be a whole number from "+strconv.Itoa(minimum)+" through "+strconv.Itoa(maximum))
		return 0
	}
	return value
}

func (q *filterQuery) kindID(field string, applies bool, message string) int {
	if _, present := q.values[field]; present && !applies {
		q.reject(field, message)
		return 0
	}
	return q.number(field, 1, core.MaxMetadataFilterID)
}

// ids reads a comma-separated list and returns it sorted without repeats, so
// the order a client sends does not split the cache.
func (q *filterQuery) ids(field string, maximum int) []int {
	raw, present := q.single(field)
	if !present {
		return nil
	}
	message := "must be 1 through " + strconv.Itoa(maximum) + " comma-separated TMDB identifiers"
	if strings.Count(raw, ",") >= maximum {
		q.reject(field, message)
		return nil
	}
	parts := strings.Split(raw, ",")
	ids := make([]int, 0, len(parts))
	for _, part := range parts {
		id, err := metadataFilterID(part)
		if err != nil {
			q.reject(field, message)
			return nil
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (q *filterQuery) code(field string, valid func(string) bool, message string) string {
	raw, present := q.single(field)
	if !present {
		return ""
	}
	if !valid(raw) {
		q.reject(field, message)
		return ""
	}
	return raw
}

func (q *filterQuery) sort() core.MetadataSort {
	raw, present := q.single("sort")
	if !present {
		return core.MetadataSortPopularity
	}
	sort := core.MetadataSort(raw)
	if !sort.Valid() {
		q.reject("sort", "must be popularity, rating, release_date, or title")
	}
	return sort
}

func (q *filterQuery) ordered(field string, from, to int, message string) {
	if from != 0 && to != 0 && from > to {
		q.reject(field, message)
	}
}

func (s *Server) handleMetadataWatchRegions(w http.ResponseWriter, r *http.Request) {
	regions, err := s.metadataDiscovery.WatchRegions(r.Context())
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataWatchRegionsResponse{
		DefaultRegion: regions.Default, Items: mapDTOs(regions.Items, metadataCountryDTO),
	})
}

func (s *Server) handleMetadataWatchProviders(w http.ResponseWriter, r *http.Request) {
	query := &filterQuery{values: r.URL.Query()}
	raw, _ := query.single("kind")
	kind := core.MediaKind(raw)
	if !kind.Valid() && len(query.problems) == 0 {
		query.reject("kind", "must be movie or series")
	}
	region := query.code("region", core.ValidRegionCode, "must be a two-letter country code")
	if len(query.problems) > 0 {
		s.writeValidation(w, r, query.problems)
		return
	}
	options, err := s.metadataDiscovery.WatchOptions(r.Context(), kind, region)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataWatchOptionsResponse{
		Region: options.Region, Items: mapDTOs(options.Items, metadataWatchProviderDTO),
	})
}

func (s *Server) handleMetadataStudio(w http.ResponseWriter, r *http.Request) {
	s.handleMetadataFilterName(w, r, core.MetadataFilterStudio)
}

func (s *Server) handleMetadataNetwork(w http.ResponseWriter, r *http.Request) {
	s.handleMetadataFilterName(w, r, core.MetadataFilterNetwork)
}

func (s *Server) handleMetadataKeyword(w http.ResponseWriter, r *http.Request) {
	s.handleMetadataFilterName(w, r, core.MetadataFilterKeyword)
}

func (s *Server) handleMetadataFilterName(w http.ResponseWriter, r *http.Request, kind core.MetadataFilterKind) {
	id, err := metadataFilterID(r.PathValue("id"))
	if err != nil {
		s.writeInvalidMetadataID(w, r)
		return
	}
	named, err := s.metadataDiscovery.FilterName(r.Context(), kind, id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataNamedDTO(named))
}

func metadataNamedDTO(named core.MetadataNamed) metadataNamedResponse {
	return metadataNamedResponse{ID: named.ID, Name: named.Name}
}

func (s *Server) writeInvalidMetadataID(w http.ResponseWriter, r *http.Request) {
	s.writeValidation(w, r, []httputil.FieldError{{Field: "id", Code: "invalid", Message: "must be a positive TMDB identifier"}})
}
