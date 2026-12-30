package metadata

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	airedResource      = "aired"
	airedCacheCapacity = 4096
	airedCacheTTL      = 6 * time.Hour
	airedLoadLimit     = 4
	// airedLoadBudget bounds what one page waits for season facts. A series
	// still unread then is reported as partial, and the next view retries.
	airedLoadBudget = 1500 * time.Millisecond
)

// TitleStates reads the caller's own request state and the shared holdings of
// one bounded page of titles.
type TitleStates interface {
	core.MetadataRequestStateReader
	core.TitleHoldingsReader
	core.ProfileClaimReader
}

// withStates decorates titles in bounded lookups. Every list Bloom shows
// today fits in one.
func (s *Service) withStates(
	ctx context.Context, accountID string, titles []core.MetadataTitle,
) ([]core.MetadataDiscoverItem, error) {
	items := make([]core.MetadataDiscoverItem, 0, len(titles))
	for page := range slices.Chunk(titles, core.MaxTitleStates) {
		states, err := s.states.MetadataRequestStates(ctx, accountID, page)
		if err != nil {
			return nil, fmt.Errorf("load metadata request states: %w", err)
		}
		holdings, err := s.states.TitleHoldings(ctx, page)
		if err != nil {
			return nil, fmt.Errorf("load title holdings: %w", err)
		}
		seasons := s.heldSeriesSeasons(ctx, page, holdings)
		for _, title := range page {
			items = append(items, discoverItem(title, states, holdings, seasons))
		}
	}
	return items, nil
}

func discoverItem(
	title core.MetadataTitle, states map[core.MetadataTitleKey]core.RequestStatus,
	holdings map[core.MetadataTitleKey]core.TitleHoldings, seasons map[string][]core.MetadataSeason,
) core.MetadataDiscoverItem {
	key := core.MetadataKey(title)
	held := holdings[key]
	availability := held.MovieAvailability()
	if title.Kind == core.MediaKindSeries {
		availability = held.SeriesAvailability(seasons[title.ProviderID])
	}
	return core.MetadataDiscoverItem{
		MetadataTitle: title, RequestState: requestState(states, key), Availability: availability,
	}
}

func requestState(states map[core.MetadataTitleKey]core.RequestStatus, key core.MetadataTitleKey) core.MetadataRequestState {
	if status, ok := states[key]; ok {
		return core.MetadataRequestState(status)
	}
	return core.MetadataRequestNone
}

// titleClaims reads which profiles cannot request a title again.
func (s *Service) titleClaims(ctx context.Context, title core.MetadataTitle) ([]core.ProfileClaim, error) {
	claims, err := s.states.TitleProfileClaims(ctx, title)
	if err != nil {
		return nil, fmt.Errorf("load title profile claims: %w", err)
	}
	return claims, nil
}

// titleState reads one title's own request state and holdings.
func (s *Service) titleState(
	ctx context.Context, accountID string, title core.MetadataTitle,
) (core.MetadataRequestState, core.TitleHoldings, error) {
	titles := []core.MetadataTitle{title}
	states, err := s.states.MetadataRequestStates(ctx, accountID, titles)
	if err != nil {
		return "", core.TitleHoldings{}, fmt.Errorf("load metadata request state: %w", err)
	}
	holdings, err := s.states.TitleHoldings(ctx, titles)
	if err != nil {
		return "", core.TitleHoldings{}, fmt.Errorf("load title holdings: %w", err)
	}
	key := core.MetadataKey(title)
	return requestState(states, key), holdings[key], nil
}

// heldSeriesSeasons reads the aired-episode counts of the series on a page
// that the library holds; no other title needs them.
func (s *Service) heldSeriesSeasons(
	ctx context.Context, titles []core.MetadataTitle, holdings map[core.MetadataTitleKey]core.TitleHoldings,
) map[string][]core.MetadataSeason {
	seasons := map[string][]core.MetadataSeason{}
	var missing []string
	for _, title := range titles {
		if title.Kind != core.MediaKindSeries || !holdings[core.MetadataKey(title)].HoldsAnySeason() {
			continue
		}
		if value, ok := s.aired.get(airedKey(title.ProviderID)); ok {
			seasons[title.ProviderID] = value.series.Seasons
			continue
		}
		missing = append(missing, title.ProviderID)
	}
	s.loadSeasons(ctx, missing, seasons)
	return seasons
}

func (s *Service) loadSeasons(ctx context.Context, ids []string, seasons map[string][]core.MetadataSeason) {
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, airedLoadBudget)
	defer cancel()
	var mu sync.Mutex
	var loads sync.WaitGroup
	slots := make(chan struct{}, airedLoadLimit)
	for _, id := range ids {
		loads.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			series, err := s.Series(ctx, id, false)
			if err != nil {
				s.logger.DebugContext(ctx, "read aired episodes failed", "provider_id", id, "error", err)
				return
			}
			s.rememberAired(id, series.Seasons)
			mu.Lock()
			seasons[id] = series.Seasons
			mu.Unlock()
		})
	}
	loads.Wait()
}

func (s *Service) rememberAired(id string, seasons []core.MetadataSeason) {
	s.aired.put(airedKey(id), cacheValue{series: core.MetadataSeries{Seasons: seasons}})
}

func airedKey(id string) cacheKey {
	return cacheKey{provider: core.MetadataProviderTMDB, resource: airedResource, kind: core.MediaKindSeries, id: id}
}
