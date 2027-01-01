package catalog

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

func TestServiceCachesAggregateReadsAndReturnsCopies(t *testing.T) {
	t.Parallel()
	clock := testutil.NewFakeClock(time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC))
	store := &fakeCatalogStore{
		libraries: []core.CatalogLibrarySummary{{LibraryID: "library", Types: []core.CatalogTypeCount{{ItemType: "Movie", Items: 1}}}},
		genres:    []core.CatalogGenreSummary{{Genre: "Drama", Items: 1}},
	}
	service, err := NewService(store, catalogServerStub{}, nil, clock, time.Minute)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	window := core.CatalogWindow{Enabled: true, Start: clock.Now().Add(-24 * time.Hour), End: clock.Now()}

	first, err := service.ListLibraries(context.Background(), catalogWorkerServerID, window)
	if err != nil {
		t.Fatalf("first ListLibraries: %v", err)
	}
	first[0].Types[0].Items = 99
	second, err := service.ListLibraries(context.Background(), catalogWorkerServerID, window)
	if err != nil || store.libraryCalls != 1 || second[0].Types[0].Items != 1 {
		t.Fatalf("cached libraries = %+v, calls = %d, err = %v", second, store.libraryCalls, err)
	}

	if _, err = service.Genres(context.Background(), catalogWorkerServerID, "library", window); err != nil {
		t.Fatalf("first Genres: %v", err)
	}
	if _, err = service.Genres(context.Background(), catalogWorkerServerID, "library", window); err != nil {
		t.Fatalf("second Genres: %v", err)
	}
	if store.genreCalls != 1 {
		t.Fatalf("genre calls = %d, want 1", store.genreCalls)
	}
}

type catalogServerStub struct{ err error }

func (s catalogServerStub) Get(context.Context, string) (core.MediaServerConnection, error) {
	return core.MediaServerConnection{}, s.err
}

func TestRequestSyncRejectsUnknownServerBeforePersistence(t *testing.T) {
	t.Parallel()
	store := &fakeCatalogStore{}
	service, err := NewService(store, catalogServerStub{err: core.ErrNotFound}, nil,
		testutil.NewFakeClock(time.Now()), time.Minute)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if _, err := service.RequestSync(t.Context(), catalogWorkerServerID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("RequestSync = %v, want ErrNotFound", err)
	}
	if store.requested {
		t.Fatal("RequestLibrarySync was called for an unknown server")
	}
}

func TestServiceFiltersExcludedLibraries(t *testing.T) {
	clock := testutil.NewFakeClock(time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC))
	store := &fakeCatalogStore{libraries: []core.CatalogLibrarySummary{
		{LibraryID: "included"}, {LibraryID: "excluded"},
	}}
	service, err := NewService(store, catalogServerStub{}, nil, clock, time.Minute,
		catalogServiceExclusions{value: core.MediaServerExclusions{
			MediaServerID: catalogWorkerServerID, LibraryIDs: []string{"excluded"},
		}})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	libraries, err := service.ListLibraries(t.Context(), catalogWorkerServerID, core.CatalogWindow{})
	if err != nil || len(libraries) != 1 || libraries[0].LibraryID != "included" {
		t.Fatalf("libraries = %+v, %v", libraries, err)
	}
	items, err := service.ListItems(t.Context(), core.CatalogItemQuery{
		MediaServerID: catalogWorkerServerID, LibraryID: "excluded",
		Sort: core.CatalogSortName, Order: core.SortAscending, Limit: 10,
	})
	if err != nil || len(items) != 0 {
		t.Fatalf("excluded items = %+v, %v", items, err)
	}
}

func TestServiceGrowthHidesExcludedLibraries(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	service, err := NewService(&fakeCatalogStore{}, catalogServerStub{}, nil, testutil.NewFakeClock(now), time.Minute,
		catalogServiceExclusions{value: core.MediaServerExclusions{
			MediaServerID: catalogWorkerServerID, LibraryIDs: []string{"excluded"},
		}})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	window, err := core.NewStatsWindow(3, catalogWorkerServerID, "UTC", now)
	if err != nil {
		t.Fatalf("NewStatsWindow: %v", err)
	}
	for library, want := range map[string]int{"included": 3, "excluded": 0} {
		growth, growthErr := service.Growth(t.Context(), core.LibraryGrowthQuery{Window: window.WholeDays(), LibraryID: library})
		if growthErr != nil || len(growth.Buckets) != want || growth.Window.Days != 3 {
			t.Errorf("%s growth = %d buckets, %v; want %d", library, len(growth.Buckets), growthErr, want)
		}
	}
}

func TestServiceChildrenFollowTheParent(t *testing.T) {
	t.Parallel()
	store := &fakeCatalogStore{}
	service, err := NewService(store, catalogServerStub{}, nil, testutil.NewFakeClock(time.Now()), time.Minute,
		catalogServiceExclusions{value: core.MediaServerExclusions{
			MediaServerID: catalogWorkerServerID, LibraryIDs: []string{"excluded"},
		}})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	query := core.CatalogChildQuery{MediaServerID: catalogWorkerServerID, ParentID: "parent", Limit: 10}
	parent := func(itemType, libraryID string) {
		store.detail = core.CatalogItemDetail{Item: core.CatalogItemStats{Item: core.LibraryItem{
			ItemID: "parent", ItemType: itemType, LibraryID: libraryID, Archived: true,
		}}}
	}
	parent(core.CatalogTypeSeason, "included")
	items, err := service.Children(t.Context(), query)
	if err != nil || len(items) != 1 || len(store.childQueries) != 1 ||
		store.childQueries[0].ParentType != core.CatalogTypeSeason || !store.childQueries[0].Archived {
		t.Fatalf("season children = %+v, %v, queries %+v", items, err, store.childQueries)
	}
	parent("Movie", "included")
	if items, err = service.Children(t.Context(), query); err != nil || items == nil || len(items) != 0 {
		t.Fatalf("movie children = %+v, %v; want an empty page", items, err)
	}
	parent(core.CatalogTypeSeries, "excluded")
	if _, err = service.Children(t.Context(), query); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("excluded library = %v; want ErrNotFound", err)
	}
	store.detailErr = core.ErrNotFound
	if _, err = service.Children(t.Context(), query); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown parent = %v; want ErrNotFound", err)
	}
	if len(store.childQueries) != 1 {
		t.Fatalf("store read children %d times; want 1", len(store.childQueries))
	}
}

type catalogServiceExclusions struct{ value core.MediaServerExclusions }

func (e catalogServiceExclusions) GetExclusions(context.Context, string) (core.MediaServerExclusions, error) {
	return e.value, nil
}
