package tmdb

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	tmdbapi "github.com/BonzTM/bloom/internal/metadata/tmdb/api"
)

// The browse filters reach the client through the metadata service's filter seam.
var _ core.MetadataFilterProvider = (*Client)(nil)

type rawWatchRegion struct {
	Code string `json:"iso_3166_1"`
	Name string `json:"english_name"`
}

type rawWatchOption struct {
	rawProvider
	Priority   int            `json:"display_priority"`
	Priorities map[string]int `json:"display_priorities"`
}

// WatchRegions lists the countries TMDB has streaming data for, by name.
func (c *Client) WatchRegions(ctx context.Context) (core.MetadataWatchRegions, error) {
	const operation = "watch_regions"
	raw, err := fetchList[rawWatchRegion](ctx, c, operation, func(ctx context.Context) (*http.Response, error) {
		return c.api.WatchProvidersAvailableRegions(ctx, nil)
	})
	if err != nil {
		return core.MetadataWatchRegions{}, err
	}
	regions, skipped := mapBounded(raw, core.MaxMetadataWatchRegions, func(region rawWatchRegion) (core.MetadataCountry, bool) {
		return mapCountry(rawCountry(region))
	})
	c.observeSkipped(operation, skipped)
	slices.SortFunc(regions, func(a, b core.MetadataCountry) int { return strings.Compare(a.Name, b.Name) })
	return core.MetadataWatchRegions{Default: c.region, Items: regions}, nil
}

// WatchOptions lists the services that stream movies or series in a region,
// in TMDB's display order for that region.
func (c *Client) WatchOptions(
	ctx context.Context, kind core.MediaKind, region string,
) (core.MetadataWatchOptions, error) {
	region = cmp.Or(region, c.region)
	if !kind.Valid() || !core.ValidRegionCode(region) {
		return core.MetadataWatchOptions{}, core.ErrInvalidArgument
	}
	operation := "watch_providers_" + string(kind)
	raw, err := fetchList[rawWatchOption](ctx, c, operation, func(ctx context.Context) (*http.Response, error) {
		if kind == core.MediaKindMovie {
			return c.api.WatchProvidersMovieList(ctx, &tmdbapi.WatchProvidersMovieListParams{WatchRegion: &region})
		}
		return c.api.WatchProviderTvList(ctx, &tmdbapi.WatchProviderTvListParams{WatchRegion: &region})
	})
	if err != nil {
		return core.MetadataWatchOptions{}, err
	}
	slices.SortStableFunc(raw, func(a, b rawWatchOption) int {
		return cmp.Compare(a.priority(region), b.priority(region))
	})
	options, skipped := mapBounded(raw, core.MaxMetadataWatchOptions, func(option rawWatchOption) (core.MetadataWatchProvider, bool) {
		return mapProvider(option.rawProvider)
	})
	c.observeSkipped(operation, skipped)
	return core.MetadataWatchOptions{Region: region, Items: options}, nil
}

func (o rawWatchOption) priority(region string) int {
	if priority, ok := o.Priorities[region]; ok {
		return priority
	}
	return o.Priority
}

// FilterName names the studio, network, or keyword behind an identifier.
func (c *Client) FilterName(
	ctx context.Context, kind core.MetadataFilterKind, id int,
) (core.MetadataNamed, error) {
	if !kind.Valid() || id < 1 || id > core.MaxMetadataFilterID {
		return core.MetadataNamed{}, core.ErrInvalidArgument
	}
	operation := "name_" + string(kind)
	fetched, err := c.fetchTitle(ctx, operation, func(ctx context.Context) (*http.Response, error) {
		return c.callFilterName(ctx, kind, int32(id)) //nolint:gosec // bounded below MaxInt32 above.
	})
	if err != nil {
		return core.MetadataNamed{}, err
	}
	var raw rawNamed
	err = json.Unmarshal(fetched.body, &raw)
	name, ok := keywordName(raw)
	if err == nil && (!ok || raw.ID != id) {
		err = core.ErrInvalidArgument
	}
	c.observe(operation, fetched.started, fetched.status, err)
	if err != nil {
		return core.MetadataNamed{}, malformedTitle(operation, fetched.status, err)
	}
	return core.MetadataNamed{ID: id, Name: name}, nil
}

func (c *Client) callFilterName(
	ctx context.Context, kind core.MetadataFilterKind, id int32,
) (*http.Response, error) {
	switch kind {
	case core.MetadataFilterStudio:
		return c.api.CompanyDetails(ctx, id)
	case core.MetadataFilterNetwork:
		return c.api.NetworkDetails(ctx, id)
	case core.MetadataFilterKeyword:
		return c.api.KeywordDetails(ctx, id)
	default:
		return nil, core.ErrInvalidArgument
	}
}

// fetchList reads one TMDB "results" list and drops the items that do not
// decode. A list endpoint that answers 404 is unavailable, never "not found".
func fetchList[T any](
	ctx context.Context, c *Client, operation string, call func(context.Context) (*http.Response, error),
) ([]T, error) {
	fetched, err := c.fetchTitle(ctx, operation, call)
	if errors.Is(err, core.ErrNotFound) {
		return nil, classifyError(operation, http.StatusNotFound, core.ErrMetadataUnavailable)
	}
	if err != nil {
		return nil, err
	}
	var list rawTitleList
	err = json.Unmarshal(fetched.body, &list)
	if err == nil && list.Results == nil {
		err = core.ErrInvalidArgument
	}
	c.observe(operation, fetched.started, fetched.status, err)
	if err != nil {
		return nil, malformedTitle(operation, fetched.status, err)
	}
	items := make([]T, 0, len(*list.Results))
	for _, encoded := range *list.Results {
		var item T
		if json.Unmarshal(encoded, &item) == nil {
			items = append(items, item)
		}
	}
	c.observeSkipped(operation, len(*list.Results)-len(items))
	return items, nil
}
