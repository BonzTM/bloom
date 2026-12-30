package fulfilment

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/BonzTM/bloom/internal/core"
)

// DownloadAvailability uses a manager's authoritative file signal.
type DownloadAvailability struct {
	Download Downloader
}

// Available reports the manager's authoritative completion state.
func (a DownloadAvailability) Available(
	ctx context.Context, request core.MediaRequest,
) (bool, error) {
	progress, err := a.Download.Progress(
		ctx, request.DownloadManagerID, request.DownloadManagerItemID, seasonNumbers(request.Seasons),
	)
	if err != nil {
		return false, err
	}
	return progress.HasFile, nil
}

// MediaServerPresence looks up what registered media servers hold of a title.
type MediaServerPresence interface {
	TitlePresence(
		ctx context.Context, kind core.MediaKind, provider core.MetadataProviderKind,
		providerID string, seasons []int,
	) (core.TitlePresence, error)
}

// SeriesMetadata supplies the aired-episode count of each season.
type SeriesMetadata interface {
	Series(ctx context.Context, providerID string, includeSpecials bool) (core.MetadataSeries, error)
}

// MediaAvailability uses registered media servers as the authority.
type MediaAvailability struct {
	MediaServers MediaServerPresence
	Metadata     SeriesMetadata
	Download     Downloader
	Logger       *slog.Logger
}

// Available reports whether media servers hold the requested movie, or every
// aired episode of each requested season.
//
// The metadata provider and the download manager can number a season
// differently, which would leave a request open for good. So a season also
// counts when the manager has a file for each aired episode it follows and the
// media servers show at least that many episodes.
func (a MediaAvailability) Available(ctx context.Context, request core.MediaRequest) (bool, error) {
	seasons := seasonNumbers(request.Seasons)
	presence, err := a.MediaServers.TitlePresence(ctx, request.Kind, request.Provider, request.ProviderID, seasons)
	if err != nil || !presence.Found {
		return false, err
	}
	if request.Kind == core.MediaKindMovie {
		return true, nil
	}
	for _, season := range seasons {
		if len(presence.Seasons[season]) == 0 {
			return false, nil
		}
	}
	if a.airedEpisodesPresent(ctx, request, presence) {
		return true, nil
	}
	return a.managerFilesPresent(ctx, request, seasons, presence), nil
}

func (a MediaAvailability) airedEpisodesPresent(
	ctx context.Context, request core.MediaRequest, presence core.TitlePresence,
) bool {
	series, err := a.Metadata.Series(ctx, request.ProviderID, false)
	if err != nil {
		a.Logger.WarnContext(ctx, "read aired episodes for availability", "request_id", request.ID, "error", err)
		return false
	}
	aired := core.AiredEpisodes(series.Seasons)
	for _, season := range request.Seasons {
		if !core.SeasonComplete(len(presence.Seasons[season.Number]), aired[season.Number]) {
			return false
		}
	}
	return true
}

// managerFilesPresent never fails the request: the media server is the
// authority here, and a manager that cannot answer only withholds its help.
func (a MediaAvailability) managerFilesPresent(
	ctx context.Context, request core.MediaRequest, seasons []int, presence core.TitlePresence,
) bool {
	progress, err := a.Download.Progress(ctx, request.DownloadManagerID, request.DownloadManagerItemID, seasons)
	if err != nil {
		a.Logger.WarnContext(ctx, "read download manager files for availability", "request_id", request.ID, "error", err)
		return false
	}
	if !progress.HasFile {
		return false
	}
	for _, season := range seasons {
		if !core.SeasonComplete(len(presence.Seasons[season]), progress.SeasonFiles[season]) {
			return false
		}
	}
	return true
}

// SeparateCopyAvailability guards profiles that fill their own copy. The media
// server may already hold another copy of the title, so such a request also
// waits for its download manager to report the files.
type SeparateCopyAvailability struct {
	Profiles core.RequestProfileReader
	Download DownloadAvailability
	Next     Availability
}

// Available reports whether the request's own copy arrived.
func (a SeparateCopyAvailability) Available(ctx context.Context, request core.MediaRequest) (bool, error) {
	profile, err := a.Profiles.GetRequestProfile(ctx, request.ProfileID)
	if err != nil {
		return false, fmt.Errorf("read request profile for availability: %w", err)
	}
	if profile.SeparateCopy {
		delivered, deliveredErr := a.Download.Available(ctx, request)
		if deliveredErr != nil || !delivered {
			return false, deliveredErr
		}
	}
	return a.Next.Available(ctx, request)
}
