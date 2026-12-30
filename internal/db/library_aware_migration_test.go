package db_test

import (
	"testing"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
)

const (
	beforeLibraryAware = 33
	backfillServer     = "8a000000-0000-4000-8000-0000000000aa"
)

func TestLibraryAwareMigrationBackfillsExistingRows(t *testing.T) {
	pool := openSQLiteMemory(t)
	if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := db.MigrateDownTo(t.Context(), pool, config.DriverSQLite, beforeLibraryAware); err != nil {
		t.Fatalf("MigrateDownTo: %v", err)
	}
	const stamp = "2026-11-01T00:00:00.000000Z"
	execTestSQL(t, pool, `INSERT INTO media_servers
		(id, kind, name, name_key, base_url, allow_insecure, credential_ciphertext, created_at, updated_at)
		VALUES ($1, 'jellyfin', 'Backfill', 'backfill', 'https://b.test', 0, X'01', $2, $2)`, backfillServer, stamp)
	execTestSQL(t, pool, `INSERT INTO library_syncs (media_server_id, state, seen_count, started_at, finished_at)
		VALUES ($1, 'completed', 9, $2, $2)`, backfillServer, stamp)
	for index, name := range []string{"Standard", "Movies 4K", "Ultra HD"} {
		execTestSQL(t, pool, `INSERT INTO request_profiles
			(id, name, accepts_movies, accepts_series, download_manager_kind, download_manager_instance,
			 quality_profile, root_folder, created_at, updated_at)
			VALUES ($1, $2, 1, 0, 'radarr', 'main', '1', '/m', $3, $3)`, mustID(t), name, stamp)
		execTestSQL(t, pool, `INSERT INTO library_items
			(media_server_id, item_id, library_id, item_type, name, series_id, season_number, index_number, archived,
			 first_seen_at, last_seen_at, updated_at)
			VALUES ($1, $2, 'lib', 'Episode', $2, 'series', 1, $3, $4, $5, $5, $5)`,
			backfillServer, name, index+1, index/2, stamp)
	}
	if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate up again: %v", err)
	}
	for query, want := range map[string]int{
		"SELECT COUNT(*) FROM request_profiles WHERE separate_copy = 1":                       2,
		"SELECT COUNT(*) FROM request_profiles WHERE separate_copy = 1 AND name = 'Standard'": 0,
		"SELECT COUNT(*) FROM library_episode_files":                                          2,
		// The backfill counts placeholders too, so a full walk must follow at once.
		`SELECT COUNT(*) FROM library_syncs WHERE state = 'pending' AND cursor = '' AND seen_count = 0
			AND finished_at IS NULL AND completed_walk_started_at = '` + stamp + `'`: 1,
	} {
		var got int
		if err := pool.QueryRowContext(t.Context(), query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %d, %v; want %d", query, got, err, want)
		}
	}
}
