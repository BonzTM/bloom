package indexer_test

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// memorySearches follows the rules of the real store, which its own suite proves.
type memorySearches struct {
	mu       sync.Mutex
	searches map[string]core.ReleaseSearch
	results  map[string]map[int]core.StoredRelease
}

func (s *memorySearches) CreateReleaseSearch(_ context.Context, search core.ReleaseSearch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	running := 0
	for _, other := range s.searches {
		if other.AccountID == search.AccountID && other.EndsAt.After(search.CreatedAt) &&
			slices.ContainsFunc(other.Sites, func(site core.ReleaseSearchSite) bool { return site.State == core.ReleaseSearchRunning }) {
			running++
		}
	}
	if running >= core.MaxRunningReleaseSearches {
		return core.ErrTooManyReleaseSearches
	}
	search.Sites = slices.Clone(search.Sites)
	s.searches[search.ID], s.results[search.ID] = search, map[int]core.StoredRelease{}
	return nil
}

func (s *memorySearches) FinishReleaseSearchSite(_ context.Context, id string, site core.ReleaseSearchSite, results []core.StoredRelease) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored := &s.searches[id].Sites[site.Position]
	if stored.State != core.ReleaseSearchRunning {
		return nil
	}
	site.Found = len(results)
	*stored = site
	for index, result := range results {
		number := core.ReleaseNumber(site.Position, index)
		result.ID = core.ReleaseID(id, number)
		s.results[id][number] = result
	}
	return nil
}

func (s *memorySearches) ForgetReleaseSearches(_ context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, search := range s.searches {
		if !search.CreatedAt.After(now.Add(-core.ReleaseLifetime)) {
			s.results[id] = nil
		}
		if !search.CreatedAt.After(now.Add(-core.ReleaseSearchMemory)) {
			delete(s.searches, id)
		}
	}
	return nil
}

func (s *memorySearches) GetReleaseSearch(_ context.Context, id string) (core.ReleaseSearch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	search, ok := s.searches[id]
	if !ok {
		return search, core.ErrNotFound
	}
	search.Sites = slices.Clone(search.Sites)
	return search, nil
}

func (s *memorySearches) ListReleases(_ context.Context, id string, _ *core.ReleaseCursor, _ int) ([]core.StoredRelease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	releases := make([]core.StoredRelease, 0, len(s.results[id]))
	for _, number := range slices.Sorted(maps.Keys(s.results[id])) {
		releases = append(releases, s.results[id][number])
	}
	return releases, nil
}

func (s *memorySearches) GetRelease(_ context.Context, id string, number int) (core.StoredRelease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, ok := s.results[id][number]
	if !ok {
		return release, core.ErrNotFound
	}
	return release, nil
}
