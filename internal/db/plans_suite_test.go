package db_test

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
)

const (
	planServerID  = "87000000-0000-4000-8000-000000000001"
	planOtherID   = "87000000-0000-4000-8000-000000000002"
	planLibraryID = "movies"
	planSeriesID  = "series-1"
	planUserID    = "user-1"
)

func TestSQLitePlans(t *testing.T) { runPlanTests(t, openSQLiteMemory(t), config.DriverSQLite) }

// runPlanTests checks that the queries of the large tables go along their indexes. It needs
// a database of its own: a plan depends on all rows of a table, so what another test leaves
// there, or a moment of the cleaning of PostgreSQL, would decide with it.
func runPlanTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	if err := db.Migrate(t.Context(), pool, driver); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	seedPlans(t, pool, driver)
	for _, test := range []struct {
		name string
		run  func(*testing.T, *sql.DB, config.Driver)
	}{
		{"activity and timeline plans use keyset indexes", testActivityPlans},
		{"every catalog sort plan is index backed", testCatalogPlans},
		{"catalog detail and history plans seek target watches", testCatalogDetailHistoryPlans},
		{"recently added reads its partial index", testRecentlyAddedUsesIndex},
		{"catalog title items read their partial index", testCatalogTitleItemsUsesIndex},
		{"availability reads indexes", testAvailabilityUsesIndexes},
		{"peak streams read no more than the window", testPeakStreamsUsesIndexes},
	} {
		t.Run(test.name, func(t *testing.T) { test.run(t, pool, driver) })
	}
}

// seedPlans fills the large tables the same way each time, with few enough rows that
// PostgreSQL reads all of them for its statistics and not a random sample of 30,000.
// A person has far more watches than a page, and a title far fewer than the server.
func seedPlans(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	now := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	createCatalogServer(t, pool, driver, planServerID, "Plans", now)
	createCatalogServer(t, pool, driver, planOtherID, "Plans elsewhere", now)
	// Each ago(n) is n half hours before now.
	ago := func(halfHours string) string {
		if driver == config.DriverPostgres {
			return "(TIMESTAMPTZ '2026-09-28 00:00:00Z' - (" + halfHours + ") * INTERVAL '30 minutes')"
		}
		return "strftime('%Y-%m-%dT%H:%M:%S.000000Z', '2026-09-28', '-' || ((" + halfHours + ") * 30) || ' minutes')"
	}
	items := `INSERT INTO library_items (media_server_id, item_id, library_id, item_type, name, series_id, season_id, season_number, index_number,
    tmdb_id, date_created, premiere_date, plays, watch_seconds, last_played_at, first_seen_at, last_seen_at, updated_at)
SELECT %server, %id, %library, %type, 'Title ' || ((n * 7919) % 20000), %series, %season, %number, n % 20,
    %tmdb, ` + ago("n % 9000") + ", " + ago("n % 7000") + ", n % 500, n % 3000, " + ago("n % 5000") + ", " + ago("0") + ", " + ago("0") + ", " + ago("0") + " FROM n"
	usual := strings.NewReplacer("%server", "'"+planServerID+"'", "%series", "''", "%season", "''", "%number", "NULL", "%tmdb", "NULL")
	for _, kind := range []struct {
		count string
		with  []string
	}{
		{"9000", []string{"%id", "'movie-' || n", "%type", "'Movie'", "%library", "'movies'", "%tmdb", "n"}},
		{"200", []string{"%id", "'series-' || n", "%type", "'Series'", "%library", "'series'", "%tmdb", "n"}},
		{"400", []string{"%id", "'season-' || n", "%type", "'Season'", "%library", "'series'", "%series", "'series-' || (1 + (n - 1) / 2)", "%number", "1 + n % 2"}},
		{"8000", []string{"%id", "'episode-' || n", "%type", "'Episode'", "%library", "'series'", "%season", "'season-' || (1 + (n - 1) / 20)", "%series", "'series-' || (1 + (n - 1) / 40)", "%number", "1 + n % 2"}},
		{"4000", []string{"%server", "'" + planOtherID + "'", "%id", "'movie-' || n", "%type", "'Movie'", "%library", "'movies'", "%tmdb", "n"}},
	} {
		special := strings.NewReplacer(kind.with...).Replace(items)
		execPlanRows(t, pool, kind.count, usual.Replace(special))
	}
	execPlanRows(t, pool, "8000", `INSERT INTO library_episode_files (media_server_id, item_id, series_id, season_number, first_episode, last_episode)
SELECT '`+planServerID+`', 'episode-' || n, 'series-' || (1 + (n - 1) / 40), 1 + n % 2, n % 20, n % 20 FROM n`)
	// One of four is on the other server. One of two is an episode, and one of 2,000 still plays.
	execPlanRows(t, pool, "24000", `INSERT INTO watches (id, media_server_id, media_user_id, username, device_id, device_name, client, server_session_id,
    item_id, item_name, item_type, series_name, series_id, play_method, state, started_at, last_seen_at, ended_at, active_seconds, last_position_ms, source, created_at, updated_at)
SELECT 'watch-' || n, CASE WHEN n % 4 = 0 THEN '`+planOtherID+`' ELSE '`+planServerID+`' END, 'user-' || ((n / 4) % 20), 'name', 'device', 'Device', 'Client', 'session-' || n,
    CASE WHEN n % 2 = 0 THEN 'movie-' || (1 + n % 4000) ELSE 'episode-' || (1 + n % 8000) END, 'Title ' || n, 'Movie', '',
    CASE WHEN n % 2 = 0 THEN '' ELSE 'series-' || (1 + (n % 8000) / 40) END, 'direct_play', CASE WHEN n % 2000 = 0 THEN 'playing' ELSE 'stopped' END,
    `+ago("n")+", "+ago("n - 1")+", CASE WHEN n % 2000 = 0 THEN NULL ELSE "+ago("n - 1")+" END, 1800, 0, 'poll', "+ago("n")+", "+ago("n")+" FROM n")
	// One of 500 plays for 20 hours.
	execPlanRows(t, pool, "24000", `INSERT INTO watch_segments (watch_id, started_at, ended_at, source)
SELECT 'watch-' || n, `+ago("n")+", CASE WHEN n % 2000 = 0 THEN NULL WHEN n % 500 = 1 THEN "+ago("n - 40")+" ELSE "+ago("n - 1")+" END, 'poll' FROM n")
	for _, table := range []string{"library_items", "library_episode_files", "watches", "watch_segments"} {
		if driver == config.DriverPostgres {
			execTestSQL(t, pool, "ALTER TABLE "+table+" SET (autovacuum_enabled = false)")
			execTestSQL(t, pool, "VACUUM "+table)
		}
		execTestSQL(t, pool, "ANALYZE "+table)
	}
}

func execPlanRows(t *testing.T, pool *sql.DB, count, statement string) {
	t.Helper()
	execTestSQL(t, pool, "WITH RECURSIVE n(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM n WHERE n < "+count+") "+statement)
}
