package metadata

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/BonzTM/bloom/internal/core"
)

// WatchRegions returns the regions with streaming data, cached for one day.
func (s *Service) WatchRegions(ctx context.Context) (core.MetadataWatchRegions, error) {
	key := cacheKey{provider: core.MetadataProviderTMDB, resource: "watch_regions"}
	value, err := s.cachedLoad(key, genreCacheTTL, func() (cacheValue, error) {
		provider, err := s.filterProvider(ctx)
		if err != nil {
			return cacheValue{}, err
		}
		regions, err := provider.WatchRegions(ctx)
		if err != nil {
			return cacheValue{}, s.providerError(ctx, "load watch regions", err)
		}
		return cacheValue{regions: regions}, nil
	})
	return value.regions, err
}

// WatchOptions returns the streaming providers of one region, cached for one
// day. An empty region means the configured one.
func (s *Service) WatchOptions(
	ctx context.Context, kind core.MediaKind, region string,
) (core.MetadataWatchOptions, error) {
	if !kind.Valid() || region != "" && !core.ValidRegionCode(region) {
		return core.MetadataWatchOptions{}, core.ErrInvalidArgument
	}
	key := cacheKey{provider: core.MetadataProviderTMDB, resource: "watch_providers", kind: kind, id: region}
	value, err := s.cachedLoad(key, genreCacheTTL, func() (cacheValue, error) {
		provider, err := s.filterProvider(ctx)
		if err != nil {
			return cacheValue{}, err
		}
		options, err := provider.WatchOptions(ctx, kind, region)
		if err != nil {
			return cacheValue{}, s.providerError(ctx, "load watch providers", err)
		}
		return cacheValue{watch: options}, nil
	})
	return value.watch, err
}

// FilterName returns the name of a studio, network, or keyword, cached for one day.
func (s *Service) FilterName(
	ctx context.Context, kind core.MetadataFilterKind, id int,
) (core.MetadataNamed, error) {
	if !kind.Valid() || id < 1 || id > core.MaxMetadataFilterID {
		return core.MetadataNamed{}, core.ErrInvalidArgument
	}
	key := cacheKey{provider: core.MetadataProviderTMDB, resource: "name_" + string(kind), id: strconv.Itoa(id)}
	value, err := s.cachedLoad(key, genreCacheTTL, func() (cacheValue, error) {
		provider, err := s.filterProvider(ctx)
		if err != nil {
			return cacheValue{}, err
		}
		named, err := provider.FilterName(ctx, kind, id)
		if err != nil {
			return cacheValue{}, s.providerError(ctx, "load filter name", err)
		}
		return cacheValue{named: named}, nil
	})
	return value.named, err
}

func (s *Service) filterProvider(ctx context.Context) (core.MetadataFilterProvider, error) {
	provider, err := s.loadProvider(ctx, core.MetadataProviderTMDB)
	if err != nil {
		return nil, err
	}
	filters, ok := provider.(core.MetadataFilterProvider)
	if !ok {
		return nil, errors.New("metadata provider does not support browse filters")
	}
	return filters, nil
}

func discoverCacheID(input core.MetadataDiscover) string {
	id := string(input.List) + ":" + strconv.Itoa(input.FilterID) + ":" + strconv.Itoa(input.Page)
	if input.Filter != nil {
		id += ":" + input.Filter.CacheKey()
	}
	return id
}

func cloneDiscoveryValues(value cacheValue) cacheValue {
	value.regions.Items = slices.Clone(value.regions.Items)
	value.watch.Items = slices.Clone(value.watch.Items)
	value.person = clonePerson(value.person)
	value.search = cloneSearchPage(value.search)
	value.collection.Parts = slices.Clone(value.collection.Parts)
	return value
}
