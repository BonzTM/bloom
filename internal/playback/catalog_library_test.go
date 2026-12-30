package playback

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

type fakeCatalog struct {
	libraries map[string]string
	err       error
}

func (f *fakeCatalog) ResolveImportLibrary(_ context.Context, serverID, itemID string) (string, bool, error) {
	id, found := f.libraries[serverID+"/"+itemID]
	return id, found, f.err
}

type fakeLister struct {
	libraries []core.Library
	err       error
	calls     int
}

func (f *fakeLister) Libraries(context.Context, string) ([]core.Library, error) {
	f.calls++
	return f.libraries, f.err
}

func newTestCatalogLibraries(catalog *fakeCatalog, lister *fakeLister) (*CatalogLibraries, *testutil.FakeClock) {
	clock := testutil.NewFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	return NewCatalogLibraries("server", catalog, lister, clock, slog.New(slog.DiscardHandler)), clock
}

func TestCatalogLibrariesResolvesNameAndCachesList(t *testing.T) {
	catalog := &fakeCatalog{libraries: map[string]string{"server/a": "movies", "server/b": "shows", "other/c": "music"}}
	lister := &fakeLister{libraries: []core.Library{{ID: "movies", Name: "Movies"}, {ID: "shows", Name: "Shows"}}}
	libraries, clock := newTestCatalogLibraries(catalog, lister)
	for item, want := range map[string]core.Library{"a": {ID: "movies", Name: "Movies"}, "b": {ID: "shows", Name: "Shows"}} {
		got, found, err := libraries.ResolveLibrary(t.Context(), item)
		if err != nil || !found || got != want {
			t.Fatalf("ResolveLibrary(%s) = %+v, %t, %v; want %+v", item, got, found, err, want)
		}
	}
	if _, found, err := libraries.ResolveLibrary(t.Context(), "c"); err != nil || found {
		t.Fatalf("item of another server resolved: %t, %v", found, err)
	}
	if lister.calls != 1 {
		t.Fatalf("library lists = %d, want 1", lister.calls)
	}
	clock.Advance(libraryNamesTTL)
	lister.libraries[0].Name = "Films"
	if got, _, err := libraries.ResolveLibrary(t.Context(), "a"); err != nil || got.Name != "Films" {
		t.Fatalf("after expiry = %+v, %v; want Films", got, err)
	}
}

func TestCatalogLibrariesKeepsIdentifierWhenListFails(t *testing.T) {
	catalog := &fakeCatalog{libraries: map[string]string{"server/a": "movies"}}
	lister := &fakeLister{err: errors.New("unavailable")}
	libraries, clock := newTestCatalogLibraries(catalog, lister)
	for range 3 {
		got, found, err := libraries.ResolveLibrary(t.Context(), "a")
		if err != nil || !found || got != (core.Library{ID: "movies"}) {
			t.Fatalf("ResolveLibrary = %+v, %t, %v; want the identifier only", got, found, err)
		}
	}
	if lister.calls != 1 {
		t.Fatalf("failed list was retried %d times in one retry window", lister.calls)
	}
	clock.Advance(libraryNamesRetryDelay)
	lister.err, lister.libraries = nil, []core.Library{{ID: "movies", Name: "Movies"}}
	if got, _, err := libraries.ResolveLibrary(t.Context(), "a"); err != nil || got.Name != "Movies" {
		t.Fatalf("after recovery = %+v, %v; want Movies", got, err)
	}
}

func TestCatalogLibrariesReturnsCatalogError(t *testing.T) {
	want := errors.New("database closed")
	libraries, _ := newTestCatalogLibraries(&fakeCatalog{err: want}, &fakeLister{})
	if _, found, err := libraries.ResolveLibrary(t.Context(), "a"); !errors.Is(err, want) || found {
		t.Fatalf("ResolveLibrary = %t, %v; want %v", found, err, want)
	}
}

type catalogSource struct {
	*sequenceSource
	*CatalogLibraries
}

// TestExclusionKeepsSessionsFromOtherLibraries guards against dropping every
// session on a server as soon as one library is excluded.
func TestExclusionKeepsSessionsFromOtherLibraries(t *testing.T) {
	catalog := &fakeCatalog{libraries: map[string]string{"server/kept": "shows", "server/hidden": "movies"}}
	libraries, _ := newTestCatalogLibraries(catalog, &fakeLister{err: errors.New("unavailable")})
	collector := &Collector{
		server: core.MediaServer{ID: "server"},
		deps: Dependencies{
			Source:     catalogSource{&sequenceSource{}, libraries},
			Exclusions: playbackExclusions{value: core.MediaServerExclusions{LibraryIDs: []string{"movies"}}},
		},
	}
	got, err := collector.filterExcludedSessions(t.Context(), []core.PlaybackSession{
		{ItemID: "kept"}, {ItemID: "hidden"}, {ItemID: "not-synchronized"},
	})
	if err != nil || len(got) != 1 || got[0].ItemID != "kept" {
		t.Fatalf("filtered = %+v, %v; want only the item from another library", got, err)
	}
}
