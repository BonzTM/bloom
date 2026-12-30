package jellyfin

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	jellyfinapi "github.com/BonzTM/bloom/internal/mediaserver/jellyfin/api"
)

const (
	availabilityPageSize = 100
	maxAvailabilityPages = 100
)

// TitlePresence reports a TMDB title and, for a series, the episodes of the
// requested seasons that have a file. Placeholder episodes do not count.
func (c *Client) TitlePresence(
	ctx context.Context, kind core.MediaKind, provider core.MetadataProviderKind,
	providerID string, seasons []int,
) (core.TitlePresence, error) {
	if !kind.Valid() || provider != core.MetadataProviderTMDB || core.ValidateProviderID(providerID) != nil {
		return core.TitlePresence{}, core.ErrInvalidArgument
	}
	items, err := c.findProviderItems(ctx, kind, providerID)
	if err != nil {
		return core.TitlePresence{}, err
	}
	presence := core.TitlePresence{Found: len(items) > 0}
	if kind == core.MediaKindMovie || len(seasons) == 0 {
		return presence, nil
	}
	for _, item := range items {
		if err := c.addSeasonEpisodes(ctx, item, seasons, &presence); err != nil {
			return core.TitlePresence{}, err
		}
	}
	return presence, nil
}

// findProviderItems returns the first matching movie, or every matching
// series: a show split across two libraries is one show.
func (c *Client) findProviderItems(
	ctx context.Context, kind core.MediaKind, providerID string,
) ([]jellyfinapi.BaseItemDto, error) {
	var matches []jellyfinapi.BaseItemDto
	path := "/Items?recursive=true&hasTmdbId=true&fields=ProviderIds&includeItemTypes=" + jellyfinItemType(kind)
	err := c.eachItem(ctx, "provider_id_lookup", path, func(item jellyfinapi.BaseItemDto) bool {
		if providerIDMatches(item.ProviderIds, "tmdb", providerID) {
			matches = append(matches, item)
			return kind == core.MediaKindSeries
		}
		return true
	})
	return matches, err
}

func (c *Client) addSeasonEpisodes(
	ctx context.Context, series jellyfinapi.BaseItemDto, seasons []int, presence *core.TitlePresence,
) error {
	if series.Id == nil {
		return mediaError("season_availability", core.MediaServerMalformed, errors.New("series id is missing"))
	}
	path := "/Items?recursive=true&includeItemTypes=Episode&excludeLocationTypes=Virtual&parentId=" +
		url.QueryEscape(series.Id.String())
	return c.eachItem(ctx, "season_availability", path, func(item jellyfinapi.BaseItemDto) bool {
		if item.ParentIndexNumber == nil || item.IndexNumber == nil || virtualItem(item) {
			return true
		}
		season := int(*item.ParentIndexNumber)
		if slices.Contains(seasons, season) {
			first, last := core.EpisodeSpan(*item.IndexNumber, item.IndexNumberEnd)
			presence.AddEpisodes(season, first, last)
		}
		return true
	})
}

func virtualItem(item jellyfinapi.BaseItemDto) bool {
	return item.LocationType != nil && string(*item.LocationType) == string(jellyfinapi.Virtual)
}

// eachItem visits every item of a bounded item listing until visit returns false.
func (c *Client) eachItem(
	ctx context.Context, operation, path string, visit func(jellyfinapi.BaseItemDto) bool,
) error {
	for page := range maxAvailabilityPages {
		pagePath := path + "&limit=" + strconv.Itoa(availabilityPageSize) +
			"&startIndex=" + strconv.Itoa(page*availabilityPageSize)
		var result jellyfinapi.BaseItemDtoQueryResult
		if _, err := c.getJSON(ctx, operation, pagePath, &result); err != nil {
			return err
		}
		if result.Items == nil {
			return nil
		}
		for _, item := range *result.Items {
			if !visit(item) {
				return nil
			}
		}
		if len(*result.Items) < availabilityPageSize {
			return nil
		}
	}
	return mediaError(operation, core.MediaServerMalformed, errors.New("item listing exceeds its page bound"))
}

func providerIDMatches(values *map[string]*string, key, expected string) bool {
	if values == nil {
		return false
	}
	for candidate, value := range *values {
		if strings.EqualFold(candidate, key) && value != nil && *value == expected {
			return true
		}
	}
	return false
}
