// Package catalog coordinates the durable, type-agnostic media library catalog.
package catalog

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// Service provides catalog commands and bounded reads to the HTTP layer.
type Service struct {
	store   core.LibraryCatalogStore
	servers interface {
		Get(context.Context, string) (core.MediaServerConnection, error)
	}
	wake       chan<- struct{}
	cache      *resultCache
	exclusions core.ExclusionReader
}

// NewService validates and constructs a catalog service.
func NewService(
	store core.LibraryCatalogStore,
	servers interface {
		Get(context.Context, string) (core.MediaServerConnection, error)
	},
	wake chan<- struct{}, clock core.Clock, cacheTTL time.Duration, supplied ...core.ExclusionReader,
) (*Service, error) {
	if store == nil || servers == nil || clock == nil || cacheTTL < 0 {
		return nil, fmt.Errorf("catalog service: %w", core.ErrInvalidArgument)
	}
	service := &Service{store: store, servers: servers, wake: wake, cache: newResultCache(clock, cacheTTL)}
	if len(supplied) > 0 {
		service.exclusions = supplied[0]
	}
	return service, nil
}

// RequestSync durably schedules an immediate full walk.
func (s *Service) RequestSync(ctx context.Context, serverID string) (core.LibrarySync, error) {
	if _, err := s.servers.Get(ctx, serverID); err != nil {
		return core.LibrarySync{}, err
	}
	sync, err := s.store.RequestLibrarySync(ctx, serverID)
	if err != nil {
		return core.LibrarySync{}, err
	}
	s.cache.clear(serverID)
	if s.wake != nil {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return sync, nil
}

// ListLibraries returns active item and play totals grouped by library and type.
func (s *Service) ListLibraries(
	ctx context.Context, serverID string, window core.CatalogWindow,
) ([]core.CatalogLibrarySummary, error) {
	window = canonicalWindow(window, s.cache.ttl)
	key := catalogCacheKey{kind: cacheLibraries, serverID: serverID, window: window}
	value, generation, ok := s.cache.getLibraries(key)
	if ok {
		return value, nil
	}
	value, err := s.store.ListCatalogLibraries(ctx, serverID, window)
	if err == nil {
		value, err = s.filterLibraries(ctx, serverID, value)
	}
	if err == nil {
		s.cache.putLibraries(key, value, generation)
	}
	return value, err
}

// ListItems returns one bounded catalog item page.
func (s *Service) ListItems(
	ctx context.Context, query core.CatalogItemQuery,
) ([]core.CatalogItemStats, error) {
	if excluded, err := s.libraryExcluded(ctx, query.MediaServerID, query.LibraryID); err != nil || excluded {
		return nil, err
	}
	return s.store.ListCatalogItems(ctx, query)
}

// Item returns catalog metadata, descendants, and play totals for one item.
func (s *Service) Item(ctx context.Context, serverID, itemID string) (core.CatalogItemDetail, error) {
	item, err := s.store.GetCatalogItem(ctx, serverID, itemID)
	if err != nil {
		return core.CatalogItemDetail{}, err
	}
	excluded, err := s.libraryExcluded(ctx, serverID, item.Item.Item.LibraryID)
	if err != nil {
		return core.CatalogItemDetail{}, err
	}
	if excluded {
		return core.CatalogItemDetail{}, core.ErrNotFound
	}
	return item, nil
}

// Children returns one bounded page of a series' seasons or a season's
// episodes. Any other item has none.
func (s *Service) Children(ctx context.Context, query core.CatalogChildQuery) ([]core.CatalogItemStats, error) {
	parent, err := s.Item(ctx, query.MediaServerID, query.ParentID)
	if err != nil {
		return nil, err
	}
	item := parent.Item.Item
	if item.ItemType != core.CatalogTypeSeries && item.ItemType != core.CatalogTypeSeason {
		return []core.CatalogItemStats{}, nil
	}
	query.ParentType, query.Archived = item.ItemType, item.Archived
	return s.store.ListCatalogChildren(ctx, query)
}

// History returns one bounded item-or-descendant watch page.
func (s *Service) History(
	ctx context.Context, query core.CatalogHistoryQuery,
) ([]core.PlaybackWatch, error) {
	return s.store.ListCatalogHistory(ctx, query)
}

// Recent returns the most recently created active catalog items.
func (s *Service) Recent(
	ctx context.Context, serverID, libraryID string, limit int,
) ([]core.CatalogItemStats, error) {
	if excluded, err := s.libraryExcluded(ctx, serverID, libraryID); err != nil || excluded {
		return nil, err
	}
	return s.store.ListRecentCatalogItems(ctx, serverID, libraryID, limit)
}

// Genres returns active item and play totals grouped by genre.
func (s *Service) Genres(
	ctx context.Context, serverID, libraryID string, window core.CatalogWindow,
) ([]core.CatalogGenreSummary, error) {
	window = canonicalWindow(window, s.cache.ttl)
	if excluded, err := s.libraryExcluded(ctx, serverID, libraryID); err != nil || excluded {
		return nil, err
	}
	key := catalogCacheKey{kind: cacheGenres, serverID: serverID, libraryID: libraryID, window: window}
	value, generation, ok := s.cache.getGenres(key)
	if ok {
		return value, nil
	}
	value, err := s.store.ListCatalogGenres(ctx, serverID, libraryID, window)
	if err == nil {
		s.cache.putGenres(key, value, generation)
	}
	return value, err
}

// Stale returns active items without a play on or after the cutoff.
func (s *Service) Stale(
	ctx context.Context, query core.CatalogStaleQuery,
) ([]core.CatalogItemStats, error) {
	if excluded, err := s.libraryExcluded(ctx, query.MediaServerID, query.LibraryID); err != nil || excluded {
		return nil, err
	}
	return s.store.ListStaleCatalogItems(ctx, query)
}

// Growth returns how the number of titles in one library changed. A library that
// is left out has no buckets.
func (s *Service) Growth(ctx context.Context, query core.LibraryGrowthQuery) (core.LibraryGrowth, error) {
	excluded, err := s.libraryExcluded(ctx, query.Window.MediaServerID, query.LibraryID)
	if err != nil || excluded {
		return core.LibraryGrowth{Window: query.Window}, err
	}
	return s.store.ReadLibraryGrowth(ctx, query)
}

// Invalidate clears catalog aggregate caches after visibility settings change.
func (s *Service) Invalidate(serverID string) { s.cache.clear(serverID) }

func (s *Service) libraryExcluded(ctx context.Context, serverID, libraryID string) (bool, error) {
	if s.exclusions == nil || libraryID == "" {
		return false, nil
	}
	value, err := s.exclusions.GetExclusions(ctx, serverID)
	return value.ExcludesLibrary(libraryID), err
}

func (s *Service) filterLibraries(
	ctx context.Context, serverID string, values []core.CatalogLibrarySummary,
) ([]core.CatalogLibrarySummary, error) {
	if s.exclusions == nil {
		return values, nil
	}
	settings, err := s.exclusions.GetExclusions(ctx, serverID)
	if err != nil {
		return nil, err
	}
	filtered := make([]core.CatalogLibrarySummary, 0, len(values))
	for _, value := range values {
		if !settings.ExcludesLibrary(value.LibraryID) {
			filtered = append(filtered, value)
		}
	}
	return filtered, nil
}
