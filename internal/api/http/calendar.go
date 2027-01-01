package http

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

type calendarReader interface {
	Page(ctx context.Context, viewer core.CalendarViewer, days core.CalendarRange) (core.CalendarPage, error)
}

type calendarEpisodeResponse struct {
	Season  int    `json:"season_number"`
	Episode int    `json:"episode_number"`
	Name    string `json:"name"`
}

type calendarEntryResponse struct {
	Day         core.CalendarDay          `json:"day"`
	ReleaseType core.MetadataReleaseType  `json:"release_type"`
	Kind        core.MediaKind            `json:"kind"`
	Provider    core.MetadataProviderKind `json:"provider"`
	ProviderID  string                    `json:"provider_id"`
	Title       string                    `json:"title"`
	Year        int                       `json:"year"`
	PosterPath  string                    `json:"poster_path"`
	Episode     *calendarEpisodeResponse  `json:"episode"`
	ReadAt      time.Time                 `json:"read_at"`
}

type calendarResponse struct {
	Items     []calendarEntryResponse `json:"items"`
	Truncated bool                    `json:"truncated"`
	ReadAt    *time.Time              `json:"read_at"`
	Failure   *core.CalendarFailure   `json:"failure"`
	LeftOut   int                     `json:"left_out"`
	Skipped   int                     `json:"skipped"`
}

func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request) {
	days, err := calendarRange(r.URL.Query())
	if err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{
			Field: "from", Code: "invalid",
			Message: "from and to must each be sent once, as calendar dates in order that cover at most 62 days",
		}})
		return
	}
	account, _ := accountFrom(r.Context())
	page, err := s.calendar.Page(r.Context(), core.CalendarViewer{
		AccountID: account.ID, AllRequests: hasPermission(r, core.PermissionRequestsApprove),
	}, days)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, calendarDTO(page))
}

func calendarRange(values url.Values) (core.CalendarRange, error) {
	from, to := values["from"], values["to"]
	if len(from) != 1 || len(to) != 1 {
		return core.CalendarRange{}, core.ErrInvalidArgument
	}
	return core.NewCalendarRange(from[0], to[0])
}

func calendarDTO(page core.CalendarPage) calendarResponse {
	response := calendarResponse{
		Items: mapDTOs(page.Entries, calendarEntryDTO), Truncated: page.Truncated,
		LeftOut: page.LeftOut, Skipped: page.Skipped,
	}
	if page.ReadAt != nil {
		readAt := page.ReadAt.UTC()
		response.ReadAt = &readAt
	}
	if page.Failure != "" {
		response.Failure = &page.Failure
	}
	return response
}

func calendarEntryDTO(entry core.CalendarEntry) calendarEntryResponse {
	response := calendarEntryResponse{
		Day: entry.Day, ReleaseType: entry.Type, Kind: entry.Title.Kind, Provider: entry.Title.Provider,
		ProviderID: entry.Title.ProviderID, Title: entry.Title.Title, Year: entry.Title.Year,
		PosterPath: entry.Title.PosterPath, ReadAt: entry.ReadAt.UTC(),
	}
	if entry.Type == core.CalendarReleaseEpisode {
		response.Episode = &calendarEpisodeResponse{Season: entry.Season, Episode: entry.Episode, Name: entry.EpisodeName}
	}
	return response
}
