package metadata

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	lookupResource = "lookup"
	// The bounds of one page of titles that nothing stored yet.
	lookupLimit  = 4
	lookupBudget = 3 * time.Second
)

// LookUpTitles reads titles by number, from the cache where it can. It returns
// what it got within its time budget. A title that is missing in the answer does
// not exist, or the provider did not say in time.
func (s *Service) LookUpTitles(
	ctx context.Context, keys []core.MetadataTitleKey,
) map[core.MetadataTitleKey]core.MetadataTitle {
	titles := make(map[core.MetadataTitleKey]core.MetadataTitle, len(keys))
	var missing []core.MetadataTitleKey
	for _, key := range keys {
		title, exists, cached := s.cachedTitle(key)
		switch {
		case !cached:
			missing = append(missing, key)
		case exists:
			titles[key] = title
		}
	}
	if len(missing) == 0 {
		return titles
	}
	if _, err := s.loadProvider(ctx, core.MetadataProviderTMDB); err != nil {
		if !errors.Is(err, core.ErrMetadataNotConfigured) {
			s.logger.WarnContext(ctx, "title lookup has no metadata provider", "error", err)
		}
		return titles
	}
	var mu sync.Mutex
	eachWithin(ctx, lookupBudget, lookupLimit, missing, func(ctx context.Context, key core.MetadataTitleKey) {
		title, err := s.loadTitle(ctx, key)
		if err != nil {
			return
		}
		mu.Lock()
		titles[key] = title
		mu.Unlock()
	})
	return titles
}

// TitleStates adds the caller's request state and the availability to titles.
func (s *Service) TitleStates(
	ctx context.Context, accountID string, titles []core.MetadataTitle,
) ([]core.MetadataDiscoverItem, error) {
	return s.withStates(ctx, accountID, titles)
}

// cachedTitle answers from what a title page or an earlier lookup left. It also
// remembers numbers that the provider does not know.
func (s *Service) cachedTitle(key core.MetadataTitleKey) (title core.MetadataTitle, exists, cached bool) {
	detail := cacheKey{provider: key.Provider, resource: detailResource, kind: key.Kind, id: key.ProviderID}
	if value, ok := s.cache.get(detail); ok {
		if key.Kind == core.MediaKindMovie {
			return value.movie.MetadataTitle, true, true
		}
		return value.seriesDetail.MetadataTitle, true, true
	}
	value, ok := s.cache.get(lookupKey(key))
	return value.title, value.title.Title != "", ok
}

func (s *Service) loadTitle(ctx context.Context, key core.MetadataTitleKey) (core.MetadataTitle, error) {
	var title core.MetadataTitle
	var err error
	if key.Kind == core.MediaKindMovie {
		title, err = s.Movie(ctx, key.ProviderID)
	} else {
		var series core.MetadataSeries
		series, err = s.Series(ctx, key.ProviderID, false)
		title = series.MetadataTitle
	}
	if err == nil || errors.Is(err, core.ErrNotFound) {
		s.cache.put(lookupKey(key), cacheValue{title: title})
	}
	return title, err
}

func lookupKey(key core.MetadataTitleKey) cacheKey {
	return cacheKey{provider: key.Provider, resource: lookupResource, kind: key.Kind, id: key.ProviderID}
}

// eachWithin runs work for every item, with a limit on how many run at once.
// Items that did not start within the budget are skipped.
func eachWithin[T any](
	ctx context.Context, budget time.Duration, limit int, items []T, work func(context.Context, T),
) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var running sync.WaitGroup
	slots := make(chan struct{}, limit)
	for _, item := range items {
		running.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() == nil {
				work(ctx, item)
			}
		})
	}
	running.Wait()
}
