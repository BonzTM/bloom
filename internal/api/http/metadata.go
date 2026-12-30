package http

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type metadataTitleResponse struct {
	Kind         core.MediaKind            `json:"kind"`
	Provider     core.MetadataProviderKind `json:"provider"`
	ProviderID   string                    `json:"provider_id"`
	Title        string                    `json:"title"`
	Year         int                       `json:"year"`
	Overview     string                    `json:"overview"`
	PosterPath   string                    `json:"poster_path"`
	BackdropPath string                    `json:"backdrop_path"`
}

type metadataTitleDetailResponse struct {
	metadataDiscoverItemResponse
	Subscribed bool                `json:"subscribed"`
	WatchLinks []watchLinkResponse `json:"watch_links"`
	// ClaimedProfiles would be refused: they already have this movie, or an open request for it.
	ClaimedProfiles []string                `json:"claimed_profile_ids"`
	Details         metadataDetailsResponse `json:"details"`
}

type metadataSeasonResponse struct {
	Number       int        `json:"number"`
	Name         string     `json:"name"`
	EpisodeCount int        `json:"episode_count"`
	AirDate      *time.Time `json:"air_date,omitempty"`
	// Availability, Requested, and the two counts describe the library, not the caller.
	Availability      core.SeasonLibraryState `json:"availability"`
	Requested         core.TitleAvailability  `json:"requested"`
	EpisodesAvailable int                     `json:"episodes_available"`
	EpisodesAired     int                     `json:"episodes_aired"`
	ClaimedProfiles   []string                `json:"claimed_profile_ids"`
}

type metadataSeriesResponse struct {
	metadataDiscoverItemResponse
	Subscribed bool                     `json:"subscribed"`
	WatchLinks []watchLinkResponse      `json:"watch_links"`
	Seasons    []metadataSeasonResponse `json:"seasons"`
	Details    metadataDetailsResponse  `json:"details"`
}

type (
	metadataKeyRequest struct {
		APIKey string `json:"api_key"`
	}
	metadataKeyPresenceResponse struct {
		Configured bool `json:"configured"`
	}
)

func (s *Server) handleMetadataMovie(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if core.ValidateProviderID(id) != nil {
		s.writeRequestError(w, r, core.ErrInvalidArgument)
		return
	}
	account, ok := accountFrom(r.Context())
	if !ok {
		writeError(w, r, s.logger, errAuthenticationRequired)
		return
	}
	movie, err := s.metadataReader.MovieDetail(r.Context(), account.ID, id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	subscribed, err := s.titleSubscribed(r, movie.Provider, movie.ProviderID)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	links, err := s.titleWatchLinks(r, movie.MetadataTitle, movie.Availability)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataTitleDetailResponse{
		metadataDiscoverItemResponse: metadataDiscoverItemDTO(core.MetadataDiscoverItem{
			MetadataTitle: movie.MetadataTitle, RequestState: movie.RequestState, Availability: movie.Availability,
		}),
		Subscribed: subscribed, WatchLinks: links, ClaimedProfiles: nonNilStrings(movie.ClaimedProfiles),
		Details: metadataDetailsDTO(movie.Details, core.MediaKindMovie),
	})
}

func (s *Server) handleMetadataSeries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	includeSpecials, err := parseIncludeSpecials(r.URL.Query().Get("include_specials"))
	if core.ValidateProviderID(id) != nil || err != nil {
		s.writeRequestError(w, r, core.ErrInvalidArgument)
		return
	}
	account, ok := accountFrom(r.Context())
	if !ok {
		writeError(w, r, s.logger, errAuthenticationRequired)
		return
	}
	series, err := s.metadataReader.SeriesDetail(r.Context(), account.ID, id, includeSpecials)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	subscribed, err := s.titleSubscribed(r, series.Provider, series.ProviderID)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	links, err := s.titleWatchLinks(r, series.MetadataTitle, series.Availability)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataSeriesResponse{
		metadataDiscoverItemResponse: metadataDiscoverItemDTO(core.MetadataDiscoverItem{
			MetadataTitle: series.MetadataTitle, RequestState: series.RequestState, Availability: series.Availability,
		}),
		Subscribed: subscribed, WatchLinks: links,
		Seasons: metadataSeasonDTOs(series.Seasons, series.Holdings), Details: metadataDetailsDTO(series.Details, core.MediaKindSeries),
	})
}

func parseIncludeSpecials(raw string) (bool, error) {
	if raw == "" {
		return false, nil
	}
	return strconv.ParseBool(raw)
}

func metadataSeasonDTOs(seasons []core.MetadataSeason, holdings []core.SeasonHolding) []metadataSeasonResponse {
	held := make(map[int]core.SeasonHolding, len(holdings))
	for _, holding := range holdings {
		held[holding.Number] = holding
	}
	return mapDTOs(seasons, func(season core.MetadataSeason) metadataSeasonResponse {
		holding, ok := held[season.Number]
		if !ok {
			holding = core.SeasonHolding{State: core.SeasonMissing, Request: core.TitleNone, EpisodesAired: season.AiredEpisodes}
		}
		return metadataSeasonResponse{
			Number: season.Number, Name: season.Name, EpisodeCount: season.EpisodeCount, AirDate: season.AirDate,
			Availability: holding.State, Requested: holding.Request,
			EpisodesAvailable: holding.EpisodesPresent, EpisodesAired: holding.EpisodesAired,
			ClaimedProfiles: nonNilStrings(holding.ClaimedProfiles),
		}
	})
}

func (s *Server) titleSubscribed(
	r *http.Request, provider core.MetadataProviderKind, providerID string,
) (bool, error) {
	if s.notificationRouting == nil {
		return false, nil
	}
	account, ok := accountFrom(r.Context())
	if !ok {
		return false, errAuthenticationRequired
	}
	return s.notificationRouting.TitleSubscribed(r.Context(), account.ID, provider, providerID)
}

func (s *Server) handleMetadataKeyPresence(w http.ResponseWriter, r *http.Request) {
	present, err := s.metadataManager.HasKey(r.Context(), core.MetadataProviderTMDB)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, metadataKeyPresenceResponse{Configured: present})
}

func (s *Server) handleSetMetadataKey(w http.ResponseWriter, r *http.Request) {
	if !loginContentTypeSupported(r.Header.Get("Content-Type")) {
		writeError(w, r, s.logger, errUnsupportedMediaType)
		return
	}
	request, err := httputil.DecodeJSON[metadataKeyRequest](w, r, s.maxBodyBytes)
	if err != nil || core.ValidateMetadataCredential(core.MetadataProviderTMDB, request.APIKey) != nil {
		s.writeValidation(w, r, []httputil.FieldError{metadataReadAccessTokenError()})
		return
	}
	if err := s.metadataManager.SetKey(r.Context(), core.MetadataProviderTMDB, request.APIKey); err != nil {
		s.emitMetadataAudit(r, "metadata_provider.key.set", telemetry.AuditFailure)
		writeError(w, r, s.logger, err)
		return
	}
	s.emitMetadataAudit(r, "metadata_provider.key.set", telemetry.AuditSuccess)
	writeJSON(w, r, s.logger, http.StatusOK, metadataKeyPresenceResponse{Configured: true})
}

func metadataReadAccessTokenError() httputil.FieldError {
	return httputil.FieldError{
		Field: "api_key", Code: "read_access_token_required",
		Message: "TMDB needs the API Read Access Token, not the v3 API key",
	}
}

func (s *Server) handleDeleteMetadataKey(w http.ResponseWriter, r *http.Request) {
	if err := s.metadataManager.RemoveKey(r.Context(), core.MetadataProviderTMDB); err != nil {
		s.emitMetadataAudit(r, "metadata_provider.key.remove", telemetry.AuditFailure)
		writeError(w, r, s.logger, err)
		return
	}
	s.emitMetadataAudit(r, "metadata_provider.key.remove", telemetry.AuditSuccess)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) emitMetadataAudit(r *http.Request, action string, result telemetry.AuditResult) {
	s.emitProviderKeyAudit(r, core.MetadataProviderTMDB, action, result)
}

func (s *Server) emitProviderKeyAudit(
	r *http.Request, kind core.MetadataProviderKind, action string, result telemetry.AuditResult,
) {
	account, _ := accountFrom(r.Context())
	err := s.audit.Emit(r.Context(), telemetry.AuditEvent{
		Actor: account.ID, Action: action, Resource: "metadata_provider:" + string(kind),
		Kind: string(kind), Result: result, Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	})
	if err != nil {
		s.auditFailureMetrics.IncAuditWriteFailure()
		s.logger.ErrorContext(r.Context(), "write audit event", "error", err, "action", action)
	}
}

func metadataTitleDTO(title core.MetadataTitle) metadataTitleResponse {
	return metadataTitleResponse{
		Kind: title.Kind, Provider: title.Provider, ProviderID: title.ProviderID, Title: title.Title,
		Year: title.Year, Overview: title.Overview, PosterPath: title.PosterPath, BackdropPath: title.BackdropPath,
	}
}

func hasPermission(r *http.Request, permission core.Permission) bool {
	permissions, ok := permissionsFrom(r.Context())
	return ok && slices.Contains(permissions, permission)
}
