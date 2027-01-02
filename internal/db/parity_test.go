package db_test

import (
	"bytes"
	"context"
	"database/sql"
	"io/fs"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// TestMigrationDirectoriesMatch enforces ADR 0004 item 2 for SQL migrations:
// each schema step ships once per engine with the SAME name. Engine-neutral Go
// data migrations are registered separately through the provider.
func TestMigrationDirectoriesMatch(t *testing.T) {
	list := func(dir string) []string {
		entries, err := fs.ReadDir(db.MigrationsFS(), "migrations/"+dir)
		if err != nil {
			t.Fatalf("read %s migrations: %v", dir, err)
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		slices.Sort(names)
		return names
	}
	sqliteFiles, postgresFiles := list("sqlite"), list("postgres")
	if len(sqliteFiles) == 0 {
		t.Fatal("no sqlite migrations embedded")
	}
	if !slices.Equal(sqliteFiles, postgresFiles) {
		t.Fatalf("migration file lists differ:\n  sqlite:   %v\n  postgres: %v", sqliteFiles, postgresFiles)
	}
}

// TestGeneratedQuerierParity enforces ADR 0004 item 3: a query name that exists
// for one engine and not the other fails the build. The sqlc Querier
// interfaces are compared by method name.
func TestGeneratedQuerierParity(t *testing.T) {
	methods := func(typ reflect.Type) []string {
		names := make([]string, 0, typ.NumMethod())
		for m := range typ.Methods() {
			names = append(names, m.Name)
		}
		slices.Sort(names)
		return names
	}
	sq := methods(reflect.TypeFor[sqlite.Querier]())
	pg := methods(reflect.TypeFor[postgres.Querier]())
	if len(sq) == 0 {
		t.Fatal("sqlite Querier has no methods")
	}
	if !slices.Equal(sq, pg) {
		t.Fatalf("generated query sets differ:\n  sqlite:   %v\n  postgres: %v", sq, pg)
	}
}

// TestSQLiteEngineSuite runs the shared parity suite against an in-memory
// SQLite database on every `make verify`. MaxOpenConns is 1 and the lifetime is
// long because an in-memory database lives and dies with its connection.
func TestSQLiteEngineSuite(t *testing.T) {
	pool := openSQLiteMemory(t)
	runEngineSuite(t, pool, config.DriverSQLite)
	assertSQLiteSchema(t, pool)
}

func assertSQLiteSchema(t *testing.T, pool *sql.DB) {
	t.Helper()
	assertColumns(t, pool, sqliteColumns, expectedAccountColumns)
	assertColumns(t, pool, sqliteSessionColumns, expectedSessionColumns)
	assertColumns(t, pool, sqliteRoleColumns, expectedRoleColumns)
	assertColumns(t, pool, sqliteRolePermissionColumns, expectedRolePermissionColumns)
	assertColumns(t, pool, sqliteAccountRoleColumns, expectedAccountRoleColumns)
	assertColumns(t, pool, sqliteMediaServerColumns, expectedMediaServerColumns)
	assertColumns(t, pool, sqliteAccountMediaUserColumns, expectedAccountMediaUserColumns)
	assertColumns(t, pool, sqliteIdentityColumns, expectedIdentityColumns)
	assertColumns(t, pool, sqliteInviteColumns, expectedInviteColumns)
	assertColumns(t, pool, sqliteInviteLibraryColumns, expectedInviteLibraryColumns)
	assertColumns(t, pool, sqliteInviteRedemptionColumns, expectedInviteRedemptionColumns)
	assertColumns(t, pool, sqliteInviteProvisioningFailureColumns, expectedInviteProvisioningFailureColumns)
	assertColumns(t, pool, sqliteWatchColumns, expectedWatchColumns)
	assertColumns(t, pool, sqliteWatchSegmentColumns, expectedWatchSegmentColumns)
	assertColumns(t, pool, sqliteWatchPositionColumns, expectedWatchPositionColumns)
	assertColumns(t, pool, sqliteImportColumns, expectedImportColumns)
	assertColumns(t, pool, sqliteImportUploadColumns, expectedImportUploadColumns)
	assertColumns(t, pool, sqliteRequestColumns, expectedRequestColumns)
	assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
		return sqliteTableColumns(ctx, pool, "library_items")
	}, expectedLibraryItemColumns)
	assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
		return sqliteTableColumns(ctx, pool, "library_item_genres")
	}, expectedLibraryItemGenreColumns)
	assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
		return sqliteTableColumns(ctx, pool, "library_syncs")
	}, expectedLibrarySyncColumns)
	assertColumns(t, pool, func(ctx context.Context, pool *sql.DB) ([]string, error) {
		return sqliteTableColumns(ctx, pool, "media_server_exclusions")
	}, expectedExclusionColumns)
	assertCatalogIndexes(t, pool, sqliteTableIndexes)
}

// expectedAccountColumns is the column set ADR 0004 item 2 requires both
// engines to expose for the accounts table.
var (
	expectedAccountColumns                   = []string{"created_at", "created_by_media_sign_in", "disabled", "id", "never_match_username", "password_hash", "session_generation", "username", "username_key"}
	expectedSessionColumns                   = []string{"account_id", "data", "expiry", "media_server_id", "media_user_id", "token"}
	expectedRoleColumns                      = []string{"auto_approve_requests", "built_in", "created_at", "description", "handle_problem_reports", "id", "make_backups", "manage_downloads", "manage_own_account", "manage_own_api_keys", "name", "search_releases"}
	expectedRolePermissionColumns            = []string{"permission", "role_id"}
	expectedAccountRoleColumns               = []string{"account_id", "role_id", "source"}
	expectedMediaServerColumns               = []string{"allow_insecure", "base_url", "created_at", "credential_ciphertext", "id", "kind", "match_usernames", "name", "name_key", "public_url", "sign_in_default_role_id", "sign_in_enabled", "sign_in_epoch", "signup_help", "updated_at"}
	expectedAccountMediaUserColumns          = []string{"account_id", "created_at", "holder_removed_at", "media_server_id", "media_user_id", "sign_in_authorized_at", "sign_in_confirmed_at", "sign_in_epoch", "sign_in_refused_at", "source", "suppressed_at", "updated_at", "username"}
	expectedIdentityColumns                  = []string{"account_id", "created_at", "issuer", "last_login_at", "mapped_roles", "provider", "subject", "username_claim"}
	expectedInviteColumns                    = []string{"account_duration_days", "allow_downloads", "allow_live_tv", "code_hash", "created_at", "created_by_account_id", "expires_at", "id", "label", "max_active_sessions", "max_uses", "media_server_id", "remote_bitrate_limit", "revoked_at", "updated_at", "use_count"}
	expectedInviteLibraryColumns             = []string{"invite_id", "library_id"}
	expectedInviteRedemptionColumns          = []string{"id", "invite_id", "media_server_id", "media_user_id", "redeemed_at", "username"}
	expectedInviteProvisioningFailureColumns = []string{"account_id", "attempts", "created_at", "id", "invite_id", "last_error", "lease_expires_at", "lease_token", "media_server_id", "media_user_id", "media_user_owned", "next_attempt_at", "reason", "terminal", "updated_at", "username"}
	expectedWatchColumns                     = []string{"active_seconds", "client", "created_at", "device_id", "device_name", "ended_at", "episode_number", "id", "import_origin_record_id", "import_provenance_guard", "import_record_id", "import_source", "item_id", "item_name", "item_type", "last_position_ms", "last_seen_at", "library_id", "library_name", "media_server_id", "media_user_id", "play_method", "runtime_ms", "season_number", "series_id", "series_name", "server_session_id", "source", "started_at", "state", "stream_audio_channels", "stream_audio_codec", "stream_bitrate", "stream_container", "stream_framerate_hundredths", "stream_height", "stream_is_audio_direct", "stream_is_video_direct", "stream_transcode_reasons", "stream_video_codec", "stream_width", "updated_at", "username"}
	expectedImportColumns                    = []string{"created_at", "cursor", "duplicate_count", "finished_at", "id", "imported_count", "last_error", "lease_expires_at", "lease_token", "media_server_id", "read_count", "requested_by", "skipped_count", "source", "started_at", "state", "unresolved_library_count", "updated_at"}
	expectedImportUploadColumns              = []string{"bytes", "chunk_index", "created_at", "id", "import_id"}
	expectedWatchSegmentColumns              = []string{"ended_at", "source", "started_at", "watch_id"}
	expectedWatchPositionColumns             = []string{"is_transition", "observed_at", "paused", "play_method", "position_ms", "source", "stream_audio_channels", "stream_audio_codec", "stream_bitrate", "stream_container", "stream_framerate_hundredths", "stream_height", "stream_is_audio_direct", "stream_is_video_direct", "stream_transcode_reasons", "stream_video_codec", "stream_width", "watch_id"}
	expectedRequestColumns                   = []string{"cancelled_at", "created_at", "decided_at", "decided_by_account_id", "decision_reason", "dispatch_anime", "dispatch_lease_expires_at", "dispatch_lease_token", "dispatch_quality_profile", "dispatch_root_folder", "dispatch_tags", "download_manager_id", "download_manager_item_id", "failure_reason", "id", "kind", "last_availability_check_at", "poster_path", "profile_id", "provider", "provider_id", "release_year", "requester_account_id", "status", "title", "updated_at"}
	expectedLibraryItemColumns               = []string{"archived", "community_rating", "date_created", "first_played_at", "first_seen_at", "genres", "index_number", "item_id", "item_type", "last_played_at", "last_seen_at", "library_id", "media_server_id", "name", "parent_id", "plays", "premiere_date", "primary_image_tag", "production_year", "runtime_ms", "season_id", "season_number", "series_id", "series_name", "tmdb_id", "unique_users", "updated_at", "watch_seconds"}
	expectedLibraryItemGenreColumns          = []string{"genre", "item_id", "media_server_id"}
	expectedLibrarySyncColumns               = []string{"archived_count", "completed_walk_started_at", "cursor", "finished_at", "last_error", "lease_expires_at", "lease_token", "media_server_id", "seen_count", "started_at", "state", "upserted_count"}
	expectedExclusionColumns                 = []string{"external_id", "kind", "media_server_id"}
)

var expectedCatalogIndexes = map[string][]string{
	"library_item_genres": {"library_item_genres_summary_idx"},
	"library_syncs":       {"library_syncs_claim_idx"},
	"watches": {
		"watches_catalog_aggregate_idx", "watches_import_origin_record_idx", "watches_import_record_idx", "watches_key_idx",
		"watches_server_item_started_idx", "watches_server_library_started_idx",
		"watches_server_series_started_idx", "watches_server_started_idx", "watches_server_state_idx",
		"watches_server_user_started_idx", "watches_started_idx", "watches_userdata_import_record_idx",
	},
	"media_server_exclusions": {"media_server_exclusions_lookup_idx"},
	"library_items": {
		"library_items_archived_idx", "library_items_date_asc_idx", "library_items_date_desc_idx",
		"library_items_last_played_asc_idx", "library_items_last_played_desc_idx", "library_items_name_asc_idx",
		"library_items_name_desc_idx", "library_items_plays_asc_idx", "library_items_plays_desc_idx",
		"library_items_premiere_asc_idx", "library_items_premiere_desc_idx", "library_items_recently_added_idx",
		"library_items_season_idx", "library_items_series_idx", "library_items_stale_idx", "library_items_tmdb_idx",
		"library_items_type_date_asc_idx",
		"library_items_type_date_desc_idx", "library_items_type_last_played_asc_idx",
		"library_items_type_last_played_desc_idx", "library_items_type_name_asc_idx",
		"library_items_type_name_desc_idx", "library_items_type_plays_asc_idx", "library_items_type_plays_desc_idx",
		"library_items_type_premiere_asc_idx", "library_items_type_premiere_desc_idx",
		"library_items_type_watch_asc_idx", "library_items_type_watch_desc_idx",
		"library_items_watch_asc_idx", "library_items_watch_desc_idx",
	},
}

func openSQLiteMemory(t *testing.T) *sql.DB {
	t.Helper()
	pool, err := db.Open(context.Background(), config.DatabaseConfig{
		Driver:          config.DriverSQLite,
		DSN:             "file::memory:",
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: time.Hour,
		ConnMaxIdleTime: time.Hour,
	}, discardLogger())
	if err != nil {
		t.Fatalf("Open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func TestOpenSQLiteAddsForeignKeysWithoutLoggingDSN(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	const sensitiveDSN = "file:sqlite-sensitive-marker?mode=memory&cache=shared"
	pool, err := db.Open(context.Background(), config.DatabaseConfig{
		Driver:          config.DriverSQLite,
		DSN:             sensitiveDSN,
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: time.Hour,
		ConnMaxIdleTime: time.Hour,
	}, logger)
	if err != nil {
		t.Fatalf("Open sqlite without foreign-key pragma: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if !strings.Contains(logs.String(), `"level":"INFO"`) ||
		!strings.Contains(logs.String(), `"msg":"added SQLite foreign key pragma"`) {
		t.Fatalf("normalization log = %q, want info message", logs.String())
	}
	if strings.Contains(logs.String(), sensitiveDSN) || strings.Contains(logs.String(), "sqlite-sensitive-marker") {
		t.Fatalf("normalization log exposed DSN: %q", logs.String())
	}
}

func TestOpenSQLiteRejectsExplicitlyDisabledForeignKeys(t *testing.T) {
	_, err := db.Open(context.Background(), config.DatabaseConfig{
		Driver:          config.DriverSQLite,
		DSN:             "file::memory:?_pragma=foreign_keys(0)",
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: time.Hour,
		ConnMaxIdleTime: time.Hour,
	}, discardLogger())
	const want = "verify SQLite foreign keys: disabled; BLOOM_DB_DSN contains a foreign-key directive that disables foreign keys and must be enabled or removed"
	if err == nil || err.Error() != want {
		t.Fatalf("Open with explicitly disabled SQLite foreign keys error = %v, want %q", err, want)
	}
}

func TestSQLiteForeignKeysEnabledOnEveryConnection(t *testing.T) {
	pool, err := db.Open(context.Background(), config.DatabaseConfig{
		Driver:       config.DriverSQLite,
		DSN:          "file:foreign-key-pool?mode=memory&cache=shared",
		MaxOpenConns: 4, MaxIdleConns: 4,
		ConnMaxLifetime: time.Hour, ConnMaxIdleTime: time.Hour,
	}, discardLogger())
	if err != nil {
		t.Fatalf("Open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	connections := make([]*sql.Conn, 0, 4)
	t.Cleanup(func() {
		for _, conn := range connections {
			_ = conn.Close()
		}
	})
	for index := range 4 {
		conn, err := pool.Conn(context.Background())
		if err != nil {
			t.Fatalf("connection %d: %v", index, err)
		}
		connections = append(connections, conn)
		var enabled int
		if err := conn.QueryRowContext(context.Background(), "PRAGMA foreign_keys").Scan(&enabled); err != nil || enabled != 1 {
			t.Fatalf("connection %d foreign_keys = %d, %v; want 1", index, enabled, err)
		}
	}
}

// sqliteColumns lists the accounts columns via PRAGMA table_info.
func sqliteColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	rows, err := pool.QueryContext(ctx, "SELECT name FROM pragma_table_info('accounts') ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanStrings(rows)
}

func sqliteSessionColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	rows, err := pool.QueryContext(ctx, "SELECT name FROM pragma_table_info('sessions') ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanStrings(rows)
}

func sqliteInviteColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "invites")
}

func sqliteAccountMediaUserColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "account_media_users")
}

func sqliteRequestColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "requests")
}

func sqliteInviteLibraryColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "invite_libraries")
}

func sqliteInviteRedemptionColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "invite_redemptions")
}

func sqliteInviteProvisioningFailureColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "invite_provisioning_failures")
}

func sqliteRoleColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "roles")
}

func sqliteRolePermissionColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "role_permissions")
}

func sqliteAccountRoleColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "account_roles")
}

func sqliteMediaServerColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "media_servers")
}

func sqliteIdentityColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "account_identities")
}

func sqliteWatchColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "watches")
}

func sqliteWatchSegmentColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "watch_segments")
}

func sqliteWatchPositionColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "watch_positions")
}

func sqliteImportColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "imports")
}

func sqliteImportUploadColumns(ctx context.Context, pool *sql.DB) ([]string, error) {
	return sqliteTableColumns(ctx, pool, "import_uploads")
}

func sqliteTableColumns(ctx context.Context, pool *sql.DB, table string) ([]string, error) {
	rows, err := pool.QueryContext(ctx, "SELECT name FROM pragma_table_info($1) ORDER BY name", table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanStrings(rows)
}

func sqliteTableIndexes(ctx context.Context, pool *sql.DB, table string) ([]string, error) {
	rows, err := pool.QueryContext(ctx, "SELECT name FROM pragma_index_list($1) WHERE origin='c' ORDER BY name", table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanStrings(rows)
}

type indexLister func(context.Context, *sql.DB, string) ([]string, error)

func assertCatalogIndexes(t *testing.T, pool *sql.DB, list indexLister) {
	t.Helper()
	for table, want := range expectedCatalogIndexes {
		got, err := list(t.Context(), pool, table)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s indexes = %v, %v; want %v", table, got, err, want)
		}
	}
}

func scanStrings(rows *sql.Rows) ([]string, error) {
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

type columnLister func(ctx context.Context, pool *sql.DB) ([]string, error)

func assertColumns(t *testing.T, pool *sql.DB, list columnLister, want []string) {
	t.Helper()
	got, err := list(context.Background(), pool)
	if err != nil {
		t.Fatalf("list columns: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("accounts columns = %v, want %v", got, want)
	}
}

func TestOpenRejectsUnknownDriver(t *testing.T) {
	_, err := db.Open(
		context.Background(),
		config.DatabaseConfig{Driver: "mysql", DSN: "x", MaxOpenConns: 1},
		discardLogger(),
	)
	if err == nil {
		t.Fatal("Open(mysql) succeeded, want error")
	}
	if _, _, err := db.NewAccountStores(nil, "mysql"); err == nil {
		t.Fatal("NewAccountStores(mysql) succeeded, want error")
	}
	if _, _, err := db.NewMediaServerStores(nil, "mysql"); err == nil {
		t.Fatal("NewMediaServerStores(mysql) succeeded, want error")
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}
