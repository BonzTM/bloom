package db_test

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func runCatalogBrowseTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	t.Run("item lists filter by scope and name", func(t *testing.T) {
		testCatalogItemFilters(t, pool, driver)
	})
	t.Run("a series lists its seasons and a season its episodes", func(t *testing.T) {
		testCatalogChildren(t, pool, driver)
	})
	t.Run("library summaries report viewers and the last play", func(t *testing.T) {
		testCatalogLibraryActivity(t, pool, driver)
	})
	t.Run("statistics titles name their catalog item", func(t *testing.T) {
		testStatsTitleItems(t, pool, driver)
	})
}

func testCatalogItemFilters(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Browse Filters")
	film := func(id, itemType, name string) core.LibraryItem {
		item := catalogSuiteItem(fixture.serverID, id, name, fixture.now)
		item.ItemType = itemType
		return item
	}
	fixture.sync(t, []core.LibraryItem{
		film("album", "MusicAlbum", "100% Hits"), film("track", "Audio", "100% Track"),
		film("artist", "MusicArtist", "100% Artist"), film("movie", "Movie", "1000 Nights_Out!"),
		film("accent", "Audio", "Élan Vital"),
	})
	base := core.CatalogItemQuery{
		MediaServerID: fixture.serverID, LibraryID: "library-1", Sort: core.CatalogSortName,
		Order: core.SortAscending, Limit: 100,
	}
	for _, test := range []struct {
		name, search, itemType string
		titles                 bool
		want                   []string
	}{
		{"titles", "", "", true, []string{"album", "movie", rollupSeriesID, "rollup-unwatched"}},
		{"any case", "HITS", "", false, []string{"album"}},
		// PostgreSQL agrees with SQLite here only because the name column is COLLATE "C".
		{"an accented capital matches itself", "Élan", "", false, []string{"accent"}},
		{"only ASCII letters fold", "élan", "", false, []string{}},
		{"percent is literal", "0%", "", false, []string{"artist", "album", "track"}},
		{"underscore is literal", "s_o", "", false, []string{"movie"}},
		{"escape is literal", "out!", "", false, []string{"movie"}},
		{"search within titles", "100%", "", true, []string{"album"}},
		{"search within a type", "episode-1", "Episode", true, []string{rollupFirstID, rollupOtherID}},
		{"no match", "nothing here", "", false, []string{}},
	} {
		query := base
		query.Name, query.ItemType, query.TitlesOnly = test.search, test.itemType, test.titles
		assertFilteredSorts(t, fixture.store, test.name, query, test.want)
	}
	base.Name = strings.Repeat("a", core.MaxCatalogSearchBytes+1)
	if _, err := fixture.store.ListCatalogItems(t.Context(), base); err == nil {
		t.Error("an oversized name search was accepted")
	}
	stale, err := fixture.store.ListStaleCatalogItems(t.Context(), core.CatalogStaleQuery{
		MediaServerID: fixture.serverID, LibraryID: "library-1", TitlesOnly: true, Before: fixture.now, Limit: 100,
	})
	if err != nil || len(stale) != 4 {
		t.Errorf("stale titles = %d, %v; want 4", len(stale), err)
	}
}

// assertFilteredSorts runs one filter through every sort and order, since each
// has its own statement, and pages through it one item at a time.
func assertFilteredSorts(
	t *testing.T, store core.LibraryCatalogStore, name string, query core.CatalogItemQuery, want []string,
) {
	t.Helper()
	if got := catalogItemIDs(t, store, query); !slices.Equal(got, want) {
		t.Errorf("%s = %v; want %v", name, got, want)
	}
	sorted := slices.Sorted(slices.Values(want))
	for _, sort := range []core.CatalogSort{
		core.CatalogSortName, core.CatalogSortDateAdded, core.CatalogSortPremiereDate,
		core.CatalogSortPlays, core.CatalogSortWatchTime, core.CatalogSortLastPlayed,
	} {
		for _, order := range []core.SortOrder{core.SortAscending, core.SortDescending} {
			query.Sort, query.Order = sort, order
			got := catalogItemIDs(t, store, query)
			slices.Sort(got)
			if !slices.Equal(got, sorted) {
				t.Errorf("%s by %s %s = %v; want %v", name, sort, order, got, sorted)
			}
		}
	}
}

func testCatalogChildren(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Browse Children")
	items := rollupItems(fixture.serverID, fixture.now)
	number := func(index int, value int32) { items[index].IndexNumber = &value }
	number(1, 2) // episode 1 of season 1 is numbered 2
	number(3, 0) // season 2 is the specials
	number(4, 1)
	fixture.sync(t, items)
	fixture.seedWatches(t)
	children := func(parentID, parentType string, limit int, after *core.CatalogChildPosition) []core.CatalogItemStats {
		t.Helper()
		page, err := fixture.store.ListCatalogChildren(t.Context(), core.CatalogChildQuery{
			MediaServerID: fixture.serverID, ParentID: parentID, ParentType: parentType, Limit: limit, After: after,
		})
		if err != nil {
			t.Fatalf("ListCatalogChildren(%s): %v", parentID, err)
		}
		return page
	}
	seasons := children(rollupSeriesID, core.CatalogTypeSeries, 1, nil)
	if len(seasons) != 1 || seasons[0].Item.ItemID != "rollup-season-2" || seasons[0].Plays != 1 {
		t.Fatalf("first season page = %+v; want the specials with 1 play", seasons)
	}
	position := seasons[0].Item.ChildPosition()
	// Season 1 has no number here, so it sorts last.
	seasons = children(rollupSeriesID, core.CatalogTypeSeries, 10, &position)
	if len(seasons) != 1 || seasons[0].Item.ItemID != rollupSeasonID || seasons[0].Plays != 2 {
		t.Fatalf("second season page = %+v", seasons)
	}
	position = seasons[0].Item.ChildPosition()
	if rest := children(rollupSeriesID, core.CatalogTypeSeries, 10, &position); len(rest) != 0 {
		t.Fatalf("page after the last season = %+v", rest)
	}
	episodes := children(rollupSeasonID, core.CatalogTypeSeason, 10, nil)
	if len(episodes) != 2 || episodes[0].Item.ItemID != rollupSecondID || episodes[1].Item.ItemID != rollupFirstID ||
		episodes[0].LastPlayedAt == nil {
		t.Fatalf("episodes = %+v; want number order with play times", episodes)
	}
	if _, err := fixture.store.ListCatalogChildren(t.Context(), core.CatalogChildQuery{
		MediaServerID: fixture.serverID, ParentID: rollupSeriesID, ParentType: "Movie", Limit: 10,
	}); err == nil {
		t.Error("children of a movie were accepted")
	}
}

func testCatalogLibraryActivity(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Browse Libraries")
	quiet := catalogSuiteItem(fixture.serverID, "quiet", "Quiet", fixture.now)
	quiet.LibraryID = "library-2"
	fixture.sync(t, append(rollupItems(fixture.serverID, fixture.now), quiet))
	fixture.seedWatches(t)
	assert := func(window core.CatalogWindow, wantUsers int64) {
		t.Helper()
		libraries, err := fixture.store.ListCatalogLibraries(t.Context(), fixture.serverID, window)
		if err != nil || len(libraries) != 2 {
			t.Fatalf("ListCatalogLibraries = %+v, %v", libraries, err)
		}
		if libraries[0].UniqueUsers != wantUsers || libraries[0].LastPlayedAt == nil ||
			!libraries[0].LastPlayedAt.Equal(fixture.now.Add(2*time.Hour)) {
			t.Errorf("library = %d viewers, last %v; want %d", libraries[0].UniqueUsers, libraries[0].LastPlayedAt, wantUsers)
		}
		var plays int64
		for _, count := range libraries[0].Types {
			plays += count.Plays
		}
		if window.Enabled == false && plays != 3 {
			t.Errorf("library plays across types = %d; want 3, each counted once", plays)
		}
		if libraries[1].UniqueUsers != 0 || libraries[1].LastPlayedAt != nil {
			t.Errorf("quiet library = %+v; want no activity", libraries[1])
		}
	}
	assert(core.CatalogWindow{}, 2)
	// The last play is older than this window and is still reported.
	assert(core.CatalogWindow{Enabled: true, Start: fixture.now.Add(24 * time.Hour), End: fixture.now.Add(48 * time.Hour)}, 0)
}

func testStatsTitleItems(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Browse Stats")
	replaced := catalogSuiteItem(fixture.serverID, "zz-replaced-series", "Series", fixture.now)
	replaced.ItemType = "Series"
	movie := catalogSuiteItem(fixture.serverID, "stats-movie", "Film", fixture.now)
	movie.ItemType = "Movie"
	track := catalogSuiteItem(fixture.serverID, "stats-track", "Song", fixture.now)
	track.ItemType = "Audio"
	fixture.sync(t, []core.LibraryItem{replaced, movie, track})
	execTestSQL(t, pool, "UPDATE library_items SET archived=TRUE WHERE media_server_id=$1 AND item_id=$2",
		fixture.serverID, replaced.ItemID)
	episode := func(seriesID, name string) core.PlaybackMutation {
		mutation := fixture.watch(t, rollupFirstID, "user-1", -time.Hour)
		mutation.Watch.SeriesID, mutation.Watch.SeriesName = seriesID, name
		return mutation
	}
	film := func(itemID string) core.PlaybackMutation {
		mutation := fixture.watch(t, itemID, "user-1", -time.Hour)
		mutation.Watch.ItemType, mutation.Watch.SeriesName = "Movie", ""
		return mutation
	}
	song := func(itemID string) core.PlaybackMutation {
		mutation := film(itemID)
		mutation.Watch.ItemType = "Audio"
		return mutation
	}
	if err := fixture.playback.SaveWatches(t.Context(), []core.PlaybackMutation{
		song(track.ItemID), song("track-outside-catalog"),
		episode(rollupSeriesID, "Kept"), episode(replaced.ItemID, "Kept"),
		episode(replaced.ItemID, "Replaced"), episode("", "Unlinked"),
		film(movie.ItemID), film("movie-outside-catalog"),
	}); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	assertStatsTitleItems(t, pool, driver, fixture, core.StatsTitleSeries,
		map[string]string{"Kept": rollupSeriesID, "Replaced": replaced.ItemID, "Unlinked": ""})
	assertStatsTitleItems(t, pool, driver, fixture, core.StatsTitleMovie,
		map[string]string{movie.ItemID: movie.ItemID, "movie-outside-catalog": ""})
	assertStatsTitleItems(t, pool, driver, fixture, core.StatsTitleMusic,
		map[string]string{track.ItemID: track.ItemID, "track-outside-catalog": ""})
}

func assertStatsTitleItems(
	t *testing.T, pool *sql.DB, driver config.Driver, fixture rollupFixture,
	kind core.StatsTitleKind, want map[string]string,
) {
	t.Helper()
	reader, err := db.NewStatsReader(pool, driver)
	if err != nil {
		t.Fatalf("NewStatsReader: %v", err)
	}
	window, err := core.NewStatsWindow(2, fixture.serverID, "UTC", fixture.now)
	if err != nil {
		t.Fatalf("NewStatsWindow: %v", err)
	}
	for _, order := range []core.StatsTitleOrder{core.StatsTitleOrderPlays, core.StatsTitleOrderUniqueUsers} {
		result, readErr := reader.ReadStats(t.Context(), core.StatsQuery{
			Window: window, Report: core.StatsReportTitles, TitleKind: kind, TitleOrder: order,
		})
		if readErr != nil {
			t.Fatalf("ReadStats(%s/%s): %v", kind, order, readErr)
		}
		got := make(map[string]string, len(result.Titles))
		for _, title := range result.Titles {
			got[title.Key] = title.ItemID
		}
		if len(got) != len(want) {
			t.Errorf("%s/%s titles = %v; want %v", kind, order, got, want)
		}
		for key, itemID := range want {
			if got[key] != itemID {
				t.Errorf("%s/%s %s item = %q; want %q", kind, order, key, got[key], itemID)
			}
		}
	}
}
