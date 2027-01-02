package db_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/pressly/goose/v3"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	inviteapp "github.com/BonzTM/bloom/internal/invite"
	"github.com/BonzTM/bloom/internal/testutil"
)

// runEngineSuite is the ONE parity suite both engines must pass (ADR 0004
// item 6): migrate up, down to zero, up again, then exercise every
// core.AccountStore method against the freshly migrated schema. The SQLite
// test runs it in-memory on every `make verify`; the PostgreSQL test runs it
// under the integration build tag against a live server.
func runEngineSuite(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	prepareEngineSuite(t, pool, driver)
	store, localIdentities, err := db.NewAccountStores(pool, driver)
	if err != nil {
		t.Fatalf("NewAccountStores: %v", err)
	}
	authorizer, roles, adminStore := newAuthorizationTestStores(t, pool, driver)
	clock := testutil.NewFakeClock(time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC))
	sessionStore, err := db.NewSessionStore(pool, driver, &sessionCleanupMetrics{}, slog.New(slog.DiscardHandler), clock)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	runAccountEngineTests(t, pool, driver, store, localIdentities, sessionStore, clock)
	t.Run("OIDC flow claim is atomic", func(t *testing.T) {
		testOIDCFlowClaim(t, pool, sessionStore, clock)
	})
	t.Run("configured role lookup", func(t *testing.T) { testConfiguredRoleLookup(t, roles) })
	runAuthorizationEngineTests(t, pool, driver, store, adminStore, authorizer, roles)
	t.Run("OIDC identity provisioning and role sync", func(t *testing.T) {
		testOIDCIdentityStore(t, pool, driver, store, adminStore, authorizer)
	})
	runMediaServerEngineTests(t, pool, driver)
	runSignupHelpEngineTests(t, pool, driver)
	runAccountMediaUserEngineTests(t, pool, driver, store)
	runMediaUserExpiryEngineTests(t, pool, driver)
	runPasswordResetEngineTests(t, pool, driver, store)
	runInviteEngineTests(t, pool, driver, store)
	runMediaUserLockEngineTests(t, pool, driver, store)
	runUnknownServerEngineTests(t, pool, driver, store)
	runPlaybackEngineTests(t, pool, driver)
	runActivityEngineTests(t, pool, driver)
	runImportEngineTests(t, pool, driver)
	runBloomExportEngineTests(t, pool, driver)
	runImportIdentityEngineTests(t, pool, driver)
	runWatchDeletionEngineTests(t, pool, driver)
	runStatsEngineTests(t, pool, driver)
	runPeakStreamsEngineTests(t, pool, driver)
	runCatalogEngineTests(t, pool, driver)
	runLibraryGrowthEngineTests(t, pool, driver)
	runRecentlyAddedEngineTests(t, pool, driver)
	runCatalogTitleEngineTests(t, pool, driver)
	runAdditiveColumnCompatibilityTests(t, pool, driver)
	runDownloadManagerEngineTests(t, pool, driver)
	runConnectionHealthEngineTests(t, pool, driver)
	runModuleSwitchEngineTests(t, pool, driver)
	runDownloadClientEngineTests(t, pool, driver)
	runDownloadEngineTests(t, pool, driver)
	runIndexerSiteEngineTests(t, pool, driver)
	runDefinitionSiteEngineTests(t, pool, driver)
	runIndexerHelperEngineTests(t, pool, driver)
	runReleaseSearchEngineTests(t, pool, driver, store)
	runAlertEngineTests(t, pool, driver)
	runMetadataProviderEngineTests(t, pool, driver)
	runRequestEngineTests(t, pool, driver, store)
	runTitleAvailabilityEngineTests(t, pool, driver, store)
	runStaleDispatchEngineTests(t, pool, driver, store)
	runTrailEngineTests(t, pool, driver, store)
	runNotificationEngineTests(t, pool, driver, store)
	runFollowedTitleEngineTests(t, pool, driver, store)
	runAccountContactEngineTests(t, pool, driver, store)
	runProblemReportEngineTests(t, pool, driver, store)
	runCalendarEngineTests(t, pool, driver, store)
	runDefinitionEngineTests(t, pool, driver)
	runDefinitionLoaderEngineTests(t, pool, driver)
	t.Run("administrative account reads", func(t *testing.T) {
		testAccountAdminReads(t, pool, driver, store, adminStore)
	})
}

func testOIDCFlowClaim(t *testing.T, pool *sql.DB, sessions scs.CtxStore, clock *testutil.FakeClock) {
	t.Helper()
	flows, err := db.NewOIDCFlowStore(pool)
	if err != nil {
		t.Fatalf("NewOIDCFlowStore: %v", err)
	}
	const token = "single-use-flow"
	if err := sessions.CommitCtx(t.Context(), storedSessionToken(token), []byte("flow"), clock.Now().Add(time.Hour)); err != nil {
		t.Fatalf("seed OIDC flow: %v", err)
	}
	ready := make(chan struct{}, 2)
	start := make(chan struct{})
	results := make(chan bool, 2)
	for range 2 {
		go func() {
			ready <- struct{}{}
			<-start
			claimed, claimErr := flows.ClaimOIDCFlow(t.Context(), token)
			if claimErr != nil {
				t.Errorf("ClaimOIDCFlow: %v", claimErr)
			}
			results <- claimed
		}()
	}
	<-ready
	<-ready
	close(start)
	claims := 0
	for range 2 {
		if <-results {
			claims++
		}
	}
	if claims != 1 {
		t.Fatalf("successful flow claims = %d, want 1", claims)
	}
}

func prepareEngineSuite(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	t.Run("username migration", func(t *testing.T) {
		testUsernameMigration(t, pool, driver)
	})
	t.Run("role migration preserves existing role-less accounts", func(t *testing.T) {
		testRoleMigrationNotice(t, pool, driver)
	})
	t.Run("role source migration preserves manual provenance", func(t *testing.T) {
		testRoleSourceMigrationRoundTrip(t, pool, driver)
	})
	t.Run("history import migration backfills legacy provenance", func(t *testing.T) {
		testHistoryImportMigrationBackfill(t, pool, driver)
	})
	t.Run("library catalog migration preserves version 23 data", func(t *testing.T) {
		testLibraryCatalogMigrationUpgrade(t, pool, driver)
	})
	t.Run("statistics backup source migration preserves rows and foreign keys", func(t *testing.T) {
		testStatisticsBackupSourceMigration(t, pool, driver)
	})
	t.Run("import origin migration backfills and rolls down", func(t *testing.T) {
		testImportOriginMigration(t, pool, driver)
	})
	t.Run("activity exclusions migration restores rollups on rollback", func(t *testing.T) {
		testActivityExclusionsMigration(t, pool, driver)
	})
	t.Run("descendant rollup migration corrects existing series", func(t *testing.T) {
		testDescendantRollupMigration(t, pool, driver)
	})
	t.Run("notification preferences migration collapses recipient deliveries", func(t *testing.T) {
		testNotificationPreferencesMigration(t, pool, driver)
	})

	// up / down / up: forward, reverse, and re-apply all succeed.
	if err := db.Migrate(context.Background(), pool, driver); err != nil {
		t.Fatalf("Migrate (first up): %v", err)
	}
	assertUsernameMigrationVersions(t, pool, 3)
	if err := db.MigrateDownAll(context.Background(), pool, driver); err != nil {
		t.Fatalf("MigrateDownAll: %v", err)
	}
	assertUsernameMigrationVersions(t, pool, 0)
	if err := db.Migrate(context.Background(), pool, driver); err != nil {
		t.Fatalf("Migrate (second up): %v", err)
	}
	assertUsernameMigrationVersions(t, pool, 3)
}

func testNotificationPreferencesMigration(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare notification preferences migration: %v", err)
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 27); err != nil {
		t.Fatalf("roll back notification preferences migration: %v", err)
	}
	accounts, _, err := db.NewAccountStores(pool, driver)
	if err != nil {
		t.Fatalf("NewAccountStores: %v", err)
	}
	at := core.NormalizeTime(time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC))
	requester := requestTestAccount(t, accounts, at, "migration-requester")
	follower := requestTestAccount(t, accounts, at, "migration-follower")
	roleID := seedLegacyNotificationRole(t, pool, driver, at)
	channelID, eventID, firstDeliveryID := seedLegacyNotificationDelivery(t, pool, driver, requester.ID, at)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("apply notification preferences migration: %v", err)
	}
	assertRolePermission(t, pool, roleID, core.PermissionNotificationsManageOwn, false)
	legacyDeliveryID := seedLegacyNotificationOutbox(t, pool, driver, eventID, channelID, at.Add(2*time.Second))
	assertLegacyNotificationDelivery(t, pool, driver, channelID, legacyDeliveryID)
	secondDeliveryID := mustID(t)
	seedSecondNotificationRecipient(t, pool, driver, eventID, channelID, follower.ID, secondDeliveryID, at)
	wantID := firstDeliveryID
	if follower.ID < requester.ID {
		wantID = secondDeliveryID
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 27); err != nil {
		t.Fatalf("roll down populated notification preferences migration: %v", err)
	}
	assertRolePermission(t, pool, roleID, core.PermissionNotificationsManageOwn, false)
	assertRetainedNotificationDelivery(t, pool, eventID, channelID, wantID)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("re-apply notification preferences migration: %v", err)
	}
	assertRolePermission(t, pool, roleID, core.PermissionNotificationsManageOwn, false)
	assertRetainedNotificationDelivery(t, pool, eventID, channelID, wantID)
	execTestSQL(t, pool, "DELETE FROM notification_events WHERE id=$1", eventID)
	execTestSQL(t, pool, "DELETE FROM notification_channels WHERE id=$1", channelID)
	execTestSQL(t, pool, "DELETE FROM accounts WHERE id IN ($1,$2)", requester.ID, follower.ID)
	execTestSQL(t, pool, "DELETE FROM roles WHERE id=$1", roleID)
	if err := db.MigrateDownAll(ctx, pool, driver); err != nil {
		t.Fatalf("clean notification preferences migration fixture: %v", err)
	}
}

func seedLegacyNotificationRole(t *testing.T, pool *sql.DB, driver config.Driver, at time.Time) string {
	t.Helper()
	roleID := mustID(t)
	execTestSQL(t, pool, `INSERT INTO roles (id,name,description,built_in,created_at)
        VALUES ($1,$2,'Legacy notification role',FALSE,$3)`,
		roleID, "legacy-notification-"+roleID, migrationTimestamp(driver, at))
	execTestSQL(t, pool, "INSERT INTO role_permissions (role_id,permission) VALUES ($1,'requests.read.own')", roleID)
	return roleID
}

func assertRolePermission(
	t *testing.T, pool *sql.DB, roleID string, permission core.Permission, want bool,
) {
	t.Helper()
	var count int
	if err := pool.QueryRowContext(t.Context(),
		"SELECT COUNT(*) FROM role_permissions WHERE role_id=$1 AND permission=$2",
		roleID, string(permission)).Scan(&count); err != nil {
		t.Fatalf("count role permission: %v", err)
	}
	if got := count == 1; got != want {
		t.Fatalf("role %s permission %s present = %t, want %t", roleID, permission, got, want)
	}
}

func assertLegacyNotificationDelivery(
	t *testing.T, pool *sql.DB, driver config.Driver, channelID, deliveryID string,
) {
	t.Helper()
	var recipient sql.NullString
	if err := pool.QueryRowContext(t.Context(),
		"SELECT recipient_account_id FROM notification_outbox WHERE id=$1", deliveryID).Scan(&recipient); err != nil {
		t.Fatalf("read legacy recipient: %v", err)
	}
	if recipient.Valid {
		t.Fatalf("legacy recipient = %q, want NULL", recipient.String)
	}
	_, _, _, _, reader, _, err := db.NewNotificationStores(pool, driver)
	if err != nil {
		t.Fatalf("NewNotificationStores: %v", err)
	}
	deliveries, err := reader.ListNotificationDeliveries(t.Context(), channelID, nil, 10)
	if err != nil {
		t.Fatalf("ListNotificationDeliveries: %v", err)
	}
	for _, delivery := range deliveries {
		if delivery.ID == deliveryID && delivery.RecipientID == "" {
			return
		}
	}
	t.Fatalf("legacy deliveries = %+v, want unaddressed delivery %s", deliveries, deliveryID)
}

func seedLegacyNotificationDelivery(
	t *testing.T, pool *sql.DB, driver config.Driver, requesterID string, at time.Time,
) (string, string, string) {
	t.Helper()
	_, writer, _, _, _, _, err := db.NewNotificationStores(pool, driver)
	if err != nil {
		t.Fatalf("NewNotificationStores: %v", err)
	}
	channel := notificationRecord(t, "Migration channel "+mustID(t), true, core.RequestEventCreated, at)
	if err := writer.CreateNotificationChannel(t.Context(), channel); err != nil {
		t.Fatalf("CreateNotificationChannel: %v", err)
	}
	eventID, requestID := mustID(t), mustID(t)
	stamp := migrationTimestamp(driver, at)
	execTestSQL(t, pool, `INSERT INTO notification_events
        (id,event_type,request_id,requester_id,actor_id,media_kind,title,request_status,reason,event_sequence,occurred_at,fanned_at,created_at)
        VALUES ($1,'created',$2,$3,'system','movie','Migration','pending','',0,$4,$4,$4)`,
		eventID, requestID, requesterID, stamp)
	deliveryID := seedLegacyNotificationOutbox(t, pool, driver, eventID, channel.ID, at)
	return channel.ID, eventID, deliveryID
}

func seedLegacyNotificationOutbox(
	t *testing.T, pool *sql.DB, driver config.Driver, eventID, channelID string, at time.Time,
) string {
	t.Helper()
	deliveryID := mustID(t)
	execTestSQL(t, pool, `INSERT INTO notification_outbox
        (id,event_id,channel_id,channel_kind,event_type,payload_json,status,attempts,next_attempt_at,lease_token,lease_expires_at,last_error,sent_at,created_at,updated_at)
        VALUES ($1,$2,$3,'webhook','created','{}','pending',0,$4,'',NULL,'',NULL,$4,$4)`,
		deliveryID, eventID, channelID, migrationTimestamp(driver, at))
	return deliveryID
}

func seedSecondNotificationRecipient(
	t *testing.T, pool *sql.DB, driver config.Driver,
	eventID, channelID, accountID, deliveryID string, at time.Time,
) {
	t.Helper()
	stamp := migrationTimestamp(driver, at.Add(time.Second))
	execTestSQL(t, pool,
		"INSERT INTO notification_event_recipients (event_id,account_id) VALUES ($1,$2)", eventID, accountID)
	execTestSQL(t, pool, `INSERT INTO notification_outbox
        (id,event_id,channel_id,recipient_account_id,channel_kind,event_type,payload_json,status,attempts,next_attempt_at,lease_token,lease_expires_at,last_error,sent_at,created_at,updated_at)
        VALUES ($1,$2,$3,$4,'webhook','created','{}','pending',0,$5,'',NULL,'',NULL,$5,$5)`,
		deliveryID, eventID, channelID, accountID, stamp)
}

func assertRetainedNotificationDelivery(t *testing.T, pool *sql.DB, eventID, channelID, wantID string) {
	t.Helper()
	var gotID string
	err := pool.QueryRowContext(t.Context(),
		"SELECT id FROM notification_outbox WHERE event_id=$1 AND channel_id=$2", eventID, channelID).Scan(&gotID)
	if err != nil || gotID != wantID {
		t.Fatalf("retained delivery = %q, %v; want %q", gotID, err, wantID)
	}
}

func migrationTimestamp(driver config.Driver, value time.Time) any {
	if driver == config.DriverSQLite {
		return value.Format("2006-01-02T15:04:05.000000Z")
	}
	return value
}

func testActivityExclusionsMigration(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare activity exclusions migration: %v", err)
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 26); err != nil {
		t.Fatalf("roll back activity exclusions migration: %v", err)
	}
	accountID, serverID := mustID(t), mustID(t)
	now := migrationCreatedAt(driver)
	seedCatalogUpgradeOwner(t, pool, accountID, serverID, now)
	seedCatalogUpgradeWatches(t, pool, serverID, now)
	execTestSQL(t, pool, `INSERT INTO library_items
	    (media_server_id,item_id,library_id,item_type,name,genres,first_seen_at,last_seen_at,updated_at)
	    VALUES ($1,'collected-item','excluded-library','Movie','Collected','[]',$2,$2,$2)`, serverID, now)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("apply activity exclusions migration: %v", err)
	}
	store, err := db.NewExclusionStore(pool, driver)
	if err != nil {
		t.Fatalf("NewExclusionStore: %v", err)
	}
	if err = store.ReplaceExclusions(ctx, core.MediaServerExclusions{
		MediaServerID: serverID, LibraryIDs: []string{"excluded-library"},
	}); err != nil {
		t.Fatalf("seed exclusion: %v", err)
	}
	assertMigrationRollup(t, pool, serverID, 0, 0, 0)
	if err = db.MigrateDownTo(ctx, pool, driver, 26); err != nil {
		t.Fatalf("roll down activity exclusions migration: %v", err)
	}
	assertMigrationRollup(t, pool, serverID, 1, 42, 1)
	if err = db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("re-apply activity exclusions migration: %v", err)
	}
	assertMigrationRollup(t, pool, serverID, 1, 42, 1)
	execTestSQL(t, pool, "DELETE FROM media_servers WHERE id=$1", serverID)
	if err = db.MigrateDownAll(ctx, pool, driver); err != nil {
		t.Fatalf("clean activity exclusions migration fixture: %v", err)
	}
}

func assertMigrationRollup(
	t *testing.T, pool *sql.DB, serverID string, plays, seconds, users int64,
) {
	t.Helper()
	var gotPlays, gotSeconds, gotUsers, firstSet, lastSet int64
	err := pool.QueryRowContext(t.Context(), `SELECT plays,watch_seconds,unique_users,
	    CASE WHEN first_played_at IS NULL THEN 0 ELSE 1 END,
	    CASE WHEN last_played_at IS NULL THEN 0 ELSE 1 END
	    FROM library_items WHERE media_server_id=$1 AND item_id='collected-item'`, serverID).
		Scan(&gotPlays, &gotSeconds, &gotUsers, &firstSet, &lastSet)
	wantTimeSet := min(plays, int64(1))
	if err != nil || gotPlays != plays || gotSeconds != seconds || gotUsers != users ||
		firstSet != wantTimeSet || lastSet != wantTimeSet {
		t.Fatalf("migration rollup = %d/%d/%d time=%d/%d, %v; want %d/%d/%d time=%d/%d",
			gotPlays, gotSeconds, gotUsers, firstSet, lastSet, err,
			plays, seconds, users, wantTimeSet, wantTimeSet)
	}
}

func testImportOriginMigration(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare import origin migration: %v", err)
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 25); err != nil {
		t.Fatalf("roll back import origin migration: %v", err)
	}
	serverID, watchID, boundaryID, oversizedID := seedImportOriginMigrationRows(t, pool, driver)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("apply import origin migration: %v", err)
	}
	assertImportOriginBackfill(t, pool, watchID, boundaryID, oversizedID)
	if err := db.MigrateDownTo(ctx, pool, driver, 25); err != nil {
		t.Fatalf("roll down import origin migration: %v", err)
	}
	assertImportOriginDown(t, pool, watchID)
	execTestSQL(t, pool, "DELETE FROM media_servers WHERE id = $1", serverID)
	if err := db.MigrateDownAll(ctx, pool, driver); err != nil {
		t.Fatalf("clean import origin migration fixture: %v", err)
	}
}

func seedImportOriginMigrationRows(
	t *testing.T, pool *sql.DB, driver config.Driver,
) (string, string, string, string) {
	t.Helper()
	accountID, serverID := mustID(t), mustID(t)
	watchID, boundaryID, oversizedID := mustID(t), mustID(t), mustID(t)
	now := migrationCreatedAt(driver)
	seedCatalogUpgradeOwner(t, pool, accountID, serverID, now)
	seedImportOriginMigrationWatch(t, pool, watchID, serverID, now, "plugin:77")
	seedImportOriginMigrationWatch(t, pool, boundaryID, serverID, now, "plugin:"+strings.Repeat("b", 128))
	seedImportOriginMigrationWatch(t, pool, oversizedID, serverID, now, "plugin:"+strings.Repeat("o", 129))
	return serverID, watchID, boundaryID, oversizedID
}

func seedImportOriginMigrationWatch(t *testing.T, pool *sql.DB, watchID, serverID string, now any, marker string) {
	t.Helper()
	execTestSQL(t, pool, `INSERT INTO watches
        (id,media_server_id,media_user_id,username,device_id,device_name,client,server_session_id,
         item_id,item_name,item_type,series_name,play_method,state,started_at,last_seen_at,ended_at,
         active_seconds,last_position_ms,source,created_at,updated_at,import_source,import_record_id)
        VALUES ($1,$2,'user','User','','','','','item','Title','Movie','','unknown','stopped',
	                $3,$3,$3,1,1,'import',$3,$3,'jellystat',$4)`, watchID, serverID, now, marker)
}

func assertImportOriginBackfill(t *testing.T, pool *sql.DB, watchID, boundaryID, oversizedID string) {
	t.Helper()
	var recordID, originID string
	err := pool.QueryRowContext(t.Context(), `SELECT import_record_id, import_origin_record_id
        FROM watches WHERE id = $1`, watchID).Scan(&recordID, &originID)
	if err != nil || recordID != "plugin:77" || originID != "77" {
		t.Fatalf("origin backfill = %q/%q, %v", recordID, originID, err)
	}
	assertImportOriginValue(t, pool, boundaryID, strings.Repeat("b", 128))
	assertImportOriginValue(t, pool, oversizedID, "")
	if _, err := pool.ExecContext(t.Context(), `UPDATE watches
        SET import_origin_record_id = $1 WHERE id = $2`, strings.Repeat("x", 129), watchID); err == nil {
		t.Fatal("migration accepted an origin record id over 128 bytes")
	}
}

func assertImportOriginValue(t *testing.T, pool *sql.DB, watchID, want string) {
	t.Helper()
	var originID sql.NullString
	err := pool.QueryRowContext(t.Context(),
		"SELECT import_origin_record_id FROM watches WHERE id = $1", watchID,
	).Scan(&originID)
	if err != nil || originID.Valid != (want != "") || originID.String != want {
		t.Fatalf("origin value = %+v, %v; want %q", originID, err, want)
	}
}

func assertImportOriginDown(t *testing.T, pool *sql.DB, watchID string) {
	t.Helper()
	var recordID string
	if err := pool.QueryRowContext(t.Context(),
		"SELECT import_record_id FROM watches WHERE id = $1", watchID,
	).Scan(&recordID); err != nil || recordID != "plugin:77" {
		t.Fatalf("rolled-down record id = %q, %v", recordID, err)
	}
	if err := pool.QueryRowContext(t.Context(),
		"SELECT import_origin_record_id FROM watches WHERE id = $1", watchID,
	).Scan(new(string)); err == nil {
		t.Fatal("import_origin_record_id remains after migration down")
	}
}

func testLibraryCatalogMigrationUpgrade(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare catalog migration: %v", err)
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 23); err != nil {
		t.Fatalf("roll back catalog migration: %v", err)
	}
	accountID, serverID := mustID(t), mustID(t)
	now := migrationCreatedAt(driver)
	seedCatalogUpgradeOwner(t, pool, accountID, serverID, now)
	seedCatalogUpgradeWatches(t, pool, serverID, now)
	seedCatalogUpgradeImports(t, pool, accountID, serverID, now)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("apply catalog migration: %v", err)
	}
	assertCatalogUpgradeRows(t, pool, serverID)
	assertCatalogWidenedConstraints(t, pool, accountID, serverID, now)
	if err := db.MigrateDownAll(ctx, pool, driver); err != nil {
		t.Fatalf("clean catalog migration fixture: %v", err)
	}
}

func seedCatalogUpgradeOwner(t *testing.T, pool *sql.DB, accountID, serverID string, now any) {
	t.Helper()
	execTestSQL(t, pool, "INSERT INTO accounts (id,username,username_key,created_at) VALUES ($1,$2,$2,$3)",
		accountID, "catalog-upgrade-"+accountID, now)
	execTestSQL(t, pool, `INSERT INTO media_servers
        (id,kind,name,name_key,base_url,credential_ciphertext,allow_insecure,created_at,updated_at)
        VALUES ($1,'jellyfin',$2,$2,'https://catalog-upgrade.example.test',$3,FALSE,$4,$4)`,
		serverID, "Catalog "+serverID, []byte("ciphertext"), now)
}

func seedCatalogUpgradeWatches(t *testing.T, pool *sql.DB, serverID string, now any) {
	t.Helper()
	const columns = `(id,media_server_id,media_user_id,username,device_id,device_name,client,
        server_session_id,item_id,item_name,item_type,series_name,play_method,state,started_at,
        last_seen_at,ended_at,active_seconds,last_position_ms,source,created_at,updated_at,
        import_source,import_record_id)`
	values := `VALUES ($1,$2,'user','User','','TV','Web',$3,$4,$5,'Movie','','direct_play','stopped',
        $6,$6,$6,42,1000,$7,$6,$6,$8,$9)`
	execTestSQL(t, pool, "INSERT INTO watches "+columns+" "+values,
		mustID(t), serverID, "collected-session", "collected-item", "Collected", now, "poll", nil, nil)
	execTestSQL(t, pool, "INSERT INTO watches "+columns+" "+values,
		mustID(t), serverID, "", "imported-item", "Imported", now, "import", "playback_reporting", "record-1")
}

func seedCatalogUpgradeImports(t *testing.T, pool *sql.DB, accountID, serverID string, now any) {
	t.Helper()
	query := `INSERT INTO imports
        (id,media_server_id,source,state,cursor,read_count,imported_count,skipped_count,
         duplicate_count,last_error,lease_token,lease_expires_at,requested_by,created_at,started_at,finished_at,updated_at)
        VALUES ($1,$2,$3,$4,$5,7,5,1,1,'',$6,$7,$8,$9,$10,$11,$9)`
	execTestSQL(t, pool, query, mustID(t), serverID, "playback_reporting", "running", "cursor-7",
		"lease", now, accountID, now, now, nil)
	execTestSQL(t, pool, query, mustID(t), serverID, "bloom_export", "completed", "cursor-9",
		"", nil, accountID, now, now, now)
}

func assertCatalogUpgradeRows(t *testing.T, pool *sql.DB, serverID string) {
	t.Helper()
	var watches, imports int
	if err := pool.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM watches WHERE media_server_id=$1 AND
        ((item_name='Collected' AND source='poll' AND active_seconds=42 AND import_source IS NULL) OR
         (item_name='Imported' AND source='import' AND active_seconds=42 AND
          import_source='playback_reporting' AND import_record_id='record-1'))`, serverID,
	).Scan(&watches); err != nil || watches != 2 {
		t.Fatalf("preserved watches = %d, %v", watches, err)
	}
	if err := pool.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM imports WHERE media_server_id=$1 AND read_count=7 AND imported_count=5 AND
        skipped_count=1 AND duplicate_count=1 AND
        ((source='playback_reporting' AND state='running' AND cursor='cursor-7' AND lease_token='lease') OR
         (source='bloom_export' AND state='completed' AND cursor='cursor-9' AND lease_token=''))`, serverID,
	).Scan(&imports); err != nil || imports != 2 {
		t.Fatalf("preserved imports = %d, %v", imports, err)
	}
}

func assertCatalogWidenedConstraints(t *testing.T, pool *sql.DB, accountID, serverID string, now any) {
	t.Helper()
	execTestSQL(t, pool, `INSERT INTO imports
        (id,media_server_id,source,state,requested_by,created_at,updated_at)
        VALUES ($1,$2,'jellyfin_userdata','completed',$3,$4,$4)`, mustID(t), serverID, accountID, now)
	execTestSQL(t, pool, `INSERT INTO watches
        (id,media_server_id,media_user_id,username,device_id,device_name,client,server_session_id,
         item_id,item_name,item_type,series_name,play_method,state,started_at,last_seen_at,ended_at,
         active_seconds,last_position_ms,source,created_at,updated_at,import_source,import_record_id)
        VALUES ($1,$2,'user-2','User','','','','','item-2','Synthetic','Movie','','unknown','stopped',
                $3,$3,$3,1,1,'import',$3,$3,'jellyfin_userdata','item-2')`, mustID(t), serverID, now)
}

func testStatisticsBackupSourceMigration(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare statistics backup source migration: %v", err)
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 24); err != nil {
		t.Fatalf("roll back statistics backup source migration: %v", err)
	}
	accountID, serverID, importID, watchID, uploadID := mustID(t), mustID(t), mustID(t), mustID(t), mustID(t)
	now := migrationCreatedAt(driver)
	seedStatisticsBackupMigrationRows(t, pool, accountID, serverID, importID, watchID, uploadID, now)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("apply statistics backup source migration: %v", err)
	}
	assertStatisticsBackupMigrationRowsPreserved(t, pool, importID, watchID, uploadID)
	execTestSQL(t, pool, "DELETE FROM media_servers WHERE id = $1", serverID)
	assertMigrationRowsCascaded(t, pool, importID, watchID, uploadID)
	if err := db.MigrateDownAll(ctx, pool, driver); err != nil {
		t.Fatalf("clean statistics backup migration fixture: %v", err)
	}
}

func seedStatisticsBackupMigrationRows(
	t *testing.T, pool *sql.DB, accountID, serverID, importID, watchID, uploadID string, now any,
) {
	t.Helper()
	execTestSQL(t, pool,
		"INSERT INTO accounts (id, username, username_key, created_at) VALUES ($1, $2, $2, $3)",
		accountID, "backup-migration-"+accountID, now)
	execTestSQL(t, pool, `INSERT INTO media_servers
        (id, kind, name, name_key, base_url, credential_ciphertext, allow_insecure, created_at, updated_at)
        VALUES ($1, 'jellyfin', $2, $2, 'https://backup-migration.example.test', $3, FALSE, $4, $4)`,
		serverID, "statistics backup "+serverID, []byte("ciphertext"), now)
	execTestSQL(t, pool, `INSERT INTO imports
        (id, media_server_id, source, state, cursor, requested_by, created_at, updated_at)
		VALUES ($1, $2, 'jellyfin_userdata', 'pending', '', $3, $4, $4)`, importID, serverID, accountID, now)
	execTestSQL(t, pool, `INSERT INTO import_uploads (id, import_id, chunk_index, bytes, created_at)
        VALUES ($1, $2, 0, $3, $4)`, uploadID, importID, []byte("chunk"), now)
	execTestSQL(t, pool, `INSERT INTO watches
        (id, media_server_id, media_user_id, username, device_id, device_name, client,
		 server_session_id, item_id, item_name, item_type, series_id, series_name, play_method,
         state, started_at, last_seen_at, ended_at, active_seconds, last_position_ms,
         source, created_at, updated_at, import_source, import_record_id)
		VALUES ($1, $2, 'user', 'User', '', 'TV', 'Web', '', 'item', 'Title', 'Movie', 'series-1', '',
		        'direct_play', 'stopped', $3, $3, $3, 1, 1, 'import', $3, $3, 'jellyfin_userdata', 'item')`,
		watchID, serverID, now)
}

func assertStatisticsBackupMigrationRowsPreserved(t *testing.T, pool *sql.DB, ids ...string) {
	t.Helper()
	for index, table := range []string{"imports", "watches", "import_uploads"} {
		var count int
		if err := pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table+" WHERE id = $1", ids[index]).Scan(&count); err != nil || count != 1 {
			t.Fatalf("preserved %s rows = %d, %v", table, count, err)
		}
	}
	var source, seriesID, importSource string
	if err := pool.QueryRowContext(t.Context(), "SELECT source FROM imports WHERE id = $1", ids[0]).Scan(&source); err != nil ||
		source != "jellyfin_userdata" {
		t.Fatalf("preserved import source = %q, %v", source, err)
	}
	if err := pool.QueryRowContext(t.Context(),
		"SELECT series_id, import_source FROM watches WHERE id = $1", ids[1],
	).Scan(&seriesID, &importSource); err != nil || seriesID != "series-1" || importSource != "jellyfin_userdata" {
		t.Fatalf("preserved watch series/source = %q/%q, %v", seriesID, importSource, err)
	}
}

func assertMigrationRowsCascaded(t *testing.T, pool *sql.DB, ids ...string) {
	t.Helper()
	for index, table := range []string{"imports", "watches", "import_uploads"} {
		var count int
		if err := pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table+" WHERE id = $1", ids[index]).Scan(&count); err != nil || count != 0 {
			t.Fatalf("cascaded %s rows = %d, %v", table, count, err)
		}
	}
}

func testHistoryImportMigrationBackfill(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare history import migration: %v", err)
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 20); err != nil {
		t.Fatalf("roll back history import migration: %v", err)
	}
	now := migrationCreatedAt(driver)
	accountID, serverID, watchID := mustID(t), mustID(t), mustID(t)
	username := "history-import-" + mustID(t)
	execTestSQL(t, pool,
		"INSERT INTO accounts (id, username, username_key, created_at) VALUES ($1, $2, $2, $3)",
		accountID, username, now)
	execTestSQL(t, pool, `INSERT INTO media_servers
        (id, kind, name, name_key, base_url, credential_ciphertext, allow_insecure, created_at, updated_at)
        VALUES ($1, 'jellyfin', $2, $2, 'https://history-import.example.test', $3, FALSE, $4, $4)`,
		serverID, "History "+serverID, []byte("ciphertext"), now)
	execTestSQL(t, pool, `INSERT INTO watches
        (id, media_server_id, media_user_id, username, device_id, device_name, client,
         server_session_id, item_id, item_name, item_type, series_name, play_method,
         state, started_at, last_seen_at, ended_at, active_seconds, last_position_ms,
         source, created_at, updated_at)
        VALUES ($1, $2, 'user', 'User', '', 'TV', 'Web', '', 'item', 'Title', 'Movie', '',
                'direct_play', 'stopped', $3, $3, $3, 1, 1, 'import', $3, $3)`,
		watchID, serverID, now)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("apply history import migration: %v", err)
	}
	var source, recordID string
	if err := pool.QueryRowContext(ctx,
		"SELECT import_source, import_record_id FROM watches WHERE id = $1", watchID,
	).Scan(&source, &recordID); err != nil || source != "bloom_export" || recordID != watchID {
		t.Fatalf("backfilled provenance = %q/%q, %v", source, recordID, err)
	}
	if err := db.MigrateDownAll(ctx, pool, driver); err != nil {
		t.Fatalf("clean history import migration fixture: %v", err)
	}
}

func runAccountEngineTests(
	t *testing.T, pool *sql.DB, driver config.Driver, store core.AccountStore,
	localIdentities core.LocalIdentityStore, sessionStore scs.CtxStore, clock *testutil.FakeClock,
) {
	t.Helper()
	t.Run("create and get round-trip", func(t *testing.T) { testCreateGet(t, store) })
	t.Run("duplicate id", func(t *testing.T) { testDuplicateID(t, store) })
	t.Run("duplicate username", func(t *testing.T) { testDuplicateUsername(t, store) })
	t.Run("PRECIS username identity", func(t *testing.T) { testPRECISUsernameIdentity(t, store) })
	t.Run("raw username constraints", func(t *testing.T) { testRawUsernameConstraints(t, pool, driver) })
	t.Run("not found", func(t *testing.T) { testNotFound(t, store) })
	t.Run("timestamp normalized to utc microseconds", func(t *testing.T) { testTimestampNormalization(t, store) })
	t.Run("session store round-trip", func(t *testing.T) { testSessionStore(t, pool, driver, sessionStore, clock) })
	t.Run("stale session commits cannot recreate deleted tokens", func(t *testing.T) {
		testStaleSessionCommits(t, pool, sessionStore)
	})
	t.Run("password hash update", func(t *testing.T) { testPasswordHashUpdate(t, store, localIdentities) })
	t.Run("password hash length constraint", func(t *testing.T) { testPasswordHashLengthConstraint(t, store) })
}

func runInviteEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	ctx := context.Background()
	now := core.NormalizeTime(time.Date(2026, 9, 23, 15, 0, 0, 123456789, time.UTC))
	account := core.Account{ID: mustID(t), Username: "inviter-" + mustID(t), CreatedAt: now}
	if err := accounts.CreateAccount(ctx, account); err != nil {
		t.Fatalf("create invite owner: %v", err)
	}
	server := mediaServerRecord(t, "Invite target", "https://invites.example.test", now)
	_, mediaWriter, storeErr := db.NewMediaServerStores(pool, driver)
	if storeErr != nil {
		t.Fatalf("NewMediaServerStores: %v", storeErr)
	}
	if err := mediaWriter.CreateMediaServer(ctx, server); err != nil {
		t.Fatalf("create invite media server: %v", err)
	}
	reader, store, storeErr := db.NewInviteStores(pool, driver)
	if storeErr != nil {
		t.Fatalf("NewInviteStores: %v", storeErr)
	}
	t.Run("round trip status and revocation", func(t *testing.T) {
		testInviteRoundTrip(t, reader, store, account.ID, server.ID, now)
	})
	t.Run("signed-in redemption links atomically and keeps conflicts", func(t *testing.T) {
		testInviteAccountLink(t, pool, driver, store, account.ID, server.ID, now)
	})
	t.Run("timed invites schedule the end of access", func(t *testing.T) {
		testInviteAccountDuration(t, pool, driver, store, account.ID, server.ID, now)
	})
	t.Run("redemption rejects unsafe media user ids", func(t *testing.T) {
		testInviteRejectsUnsafeMediaUserIDs(t, reader, store, account.ID, server.ID, now)
	})
	t.Run("concurrent last use", func(t *testing.T) {
		testConcurrentInviteLastUse(t, reader, store, account.ID, server.ID, now)
	})
	t.Run("expiry is checked after lock", func(t *testing.T) {
		testInviteExpiryAtLock(t, store, account.ID, server.ID, now)
	})
	t.Run("provisioning failure is durable", func(t *testing.T) {
		testInviteProvisioningFailure(t, pool, reader, store, account.ID, server.ID, now)
	})
	t.Run("provisioning failure claim survives worker crash", func(t *testing.T) {
		testInviteProvisioningFailureCrashRecovery(t, store, account.ID, server.ID, now)
	})
	t.Run("provisioning failure dismissal respects live lease", func(t *testing.T) {
		testInviteProvisioningFailureDismissalLease(t, store, account.ID, server.ID, now)
	})
	t.Run("ambiguous provisioning uses stable identity or becomes terminal", func(t *testing.T) {
		testInviteAmbiguousIdentityBranches(t, pool, store, account.ID, server.ID, now)
	})
	t.Run("provisioning failure blocks a waiting acceptance", func(t *testing.T) {
		testInviteProvisioningFailureBlocksWaiter(t, pool, reader, store, account.ID, server.ID, now)
	})
	t.Run("provisioning failure insert error rolls back without commit proof", func(t *testing.T) {
		testInviteProvisioningFailureInsertError(t, pool, reader, store, account.ID, server.ID, now)
	})
	t.Run("provisioning failure ambiguous commit retry is idempotent", func(t *testing.T) {
		testInviteProvisioningFailureAmbiguousCommit(t, pool, store, account.ID, server.ID, now)
	})
	// Earlier than every record above, so that none of those is due.
	signups := signupFixture{
		pool: pool, driver: driver, reader: reader, store: store, accountID: account.ID, serverID: server.ID, now: now.Add(-time.Hour),
	}
	runInviteSignupTests(t, signups)
	runInviteRecoveryTests(t, signups)
}

func testInviteRejectsUnsafeMediaUserIDs(
	t *testing.T, reader core.InviteReader, store core.InviteStore,
	accountID, serverID string, now time.Time,
) {
	t.Helper()
	invalidIDs := []string{"control\x00id", string([]byte{0xff})}
	for index, mediaUserID := range invalidIDs {
		invite, hash := createInviteFixture(t, store, accountID, serverID,
			fmt.Sprintf("Invalid media user %d", index), now.Add(time.Duration(index+40)*time.Second))
		redeem := func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
			return core.InviteRedemption{
				ID: mustID(t), InviteID: invite.ID, AccountID: accountID, MediaServerID: serverID,
				MediaUserID: mediaUserID, Username: "invite-user", RedeemedAt: now.Add(time.Minute),
			}, nil
		}
		created, err := store.RedeemInvite(t.Context(), inviteSignup(hash), testutil.NewFakeClock(now.Add(time.Minute)), redeem)
		if created || !errors.Is(err, core.ErrInvalidArgument) {
			t.Fatalf("RedeemInvite invalid id %d = %t, %v", index, created, err)
		}
		stored, getErr := reader.GetInvite(t.Context(), invite.ID)
		if getErr != nil || stored.UseCount != 0 {
			t.Fatalf("invite after invalid id %d = %+v, %v", index, stored, getErr)
		}
	}
}

func testInviteAccountLink(
	t *testing.T, pool *sql.DB, driver config.Driver, store core.InviteStore,
	accountID, serverID string, now time.Time,
) {
	t.Helper()
	linkReader, _, err := db.NewAccountMediaUserStores(pool, driver)
	if err != nil {
		t.Fatalf("NewAccountMediaUserStores: %v", err)
	}
	for index := range 2 {
		invite, hash := createInviteFixture(t, store, accountID, serverID,
			fmt.Sprintf("Linked redemption %d", index), now.Add(time.Duration(index+20)*time.Second))
		mediaUserID := fmt.Sprintf("media-user-%d", index)
		redeem := func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
			return core.InviteRedemption{
				ID: mustID(t), InviteID: invite.ID, AccountID: accountID, MediaServerID: serverID,
				MediaUserID: mediaUserID, Username: fmt.Sprintf("invite-user-%d", index), RedeemedAt: now.Add(time.Minute),
			}, nil
		}
		created, redeemErr := store.RedeemInvite(t.Context(), inviteSignup(hash), testutil.NewFakeClock(now.Add(time.Minute)), redeem)
		if redeemErr != nil || created != (index == 0) {
			t.Fatalf("RedeemInvite %d = %t, %v", index, created, redeemErr)
		}
	}
	link, err := linkReader.GetAccountMediaUser(t.Context(), accountID, serverID)
	if err != nil || link.MediaUserID != "media-user-0" || link.Source != core.AccountMediaUserSourceInvite {
		t.Fatalf("invite link = %+v, %v", link, err)
	}
}

func testInviteRoundTrip(
	t *testing.T, reader core.InviteReader, store core.InviteStore, accountID, serverID string, now time.Time,
) {
	t.Helper()
	code, hash, codeErr := core.NewInviteCode()
	if codeErr != nil || code == "" {
		t.Fatalf("NewInviteCode = %q, %v", code, codeErr)
	}
	expires, uses := now.Add(time.Hour), 2
	days := 30
	invite := core.Invite{
		ID: mustID(t), MediaServerID: serverID, CreatedBy: accountID, Label: "Friends",
		ExpiresAt: &expires, MaxUses: &uses, LibraryIDs: []string{"11111111-1111-4111-8111-111111111111"},
		Limits: core.MediaUserLimits{
			AllowDownloads: new(false), AllowLiveTV: new(true),
			MaxActiveSessions: new(0), RemoteBitrateLimit: new(int64(8_000_000)),
		},
		AccountDays: &days,
		CreatedAt:   now, UpdatedAt: now,
	}
	if err := store.CreateInvite(context.Background(), invite, hash); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	lookup, err := reader.GetInviteByCodeHash(context.Background(), hash)
	got := lookup.Invite
	if err != nil || !lookup.Matches(hash) || !reflect.DeepEqual(got, invite) || got.Status(now) != core.InviteActive {
		t.Fatalf("GetInviteByCodeHash = %+v, %v; want %+v", got, err, invite)
	}
	page, err := reader.ListInvites(context.Background(), nil, 1)
	if err != nil || len(page) != 1 || page[0].ID != invite.ID {
		t.Fatalf("ListInvites = %+v, %v", page, err)
	}
	revoked, err := store.RevokeInvite(context.Background(), invite.ID, now.Add(time.Minute))
	if err != nil || revoked.Status(now.Add(time.Minute)) != core.InviteRevoked {
		t.Fatalf("RevokeInvite = %+v, %v", revoked, err)
	}
}

func testConcurrentInviteLastUse(
	t *testing.T, reader core.InviteReader, store core.InviteStore, accountID, serverID string, now time.Time,
) {
	t.Helper()
	_, hash, codeErr := core.NewInviteCode()
	if codeErr != nil {
		t.Fatal(codeErr)
	}
	uses := 1
	invite := core.Invite{
		ID: mustID(t), MediaServerID: serverID, CreatedBy: accountID, Label: "Single use",
		MaxUses: &uses, CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second),
	}
	if err := store.CreateInvite(context.Background(), invite, hash); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	results := make(chan error, 2)
	var callbacks atomic.Int32
	redemptionID, mediaUserID := mustID(t), mustID(t)
	redeem := func(_ context.Context, locked core.Invite, _ core.InviteUserLock) (core.InviteRedemption, error) {
		if locked.ID == "" {
			return core.InviteRedemption{}, core.ErrInvalidArgument
		}
		if callbacks.Add(1) == 1 {
			close(entered)
			<-release
		}
		return core.InviteRedemption{
			ID: redemptionID, InviteID: locked.ID, MediaServerID: locked.MediaServerID,
			MediaUserID: mediaUserID, Username: "invite-user", RedeemedAt: now.Add(2 * time.Second),
		}, nil
	}
	clock := testutil.NewFakeClock(now.Add(2 * time.Second))
	go func() {
		_, err := store.RedeemInvite(context.Background(), inviteSignup(hash), clock, redeem)
		results <- err
	}()
	<-entered
	go func() {
		_, err := store.RedeemInvite(context.Background(), inviteSignup(hash), clock, redeem)
		results <- err
	}()
	close(release)
	first, second := <-results, <-results
	if (first == nil) == (second == nil) || (!errors.Is(first, core.ErrInviteUnavailable) && !errors.Is(second, core.ErrInviteUnavailable)) {
		t.Fatalf("concurrent results = (%v, %v), want one success and one unavailable", first, second)
	}
	if callbacks.Load() != 1 {
		t.Fatalf("redemption callbacks = %d, want 1", callbacks.Load())
	}
	got, err := reader.GetInvite(context.Background(), invite.ID)
	if err != nil || got.UseCount != 1 || got.Status(now.Add(2*time.Second)) != core.InviteExhausted {
		t.Fatalf("redeemed invite = %+v, %v", got, err)
	}
}

func testInviteExpiryAtLock(
	t *testing.T, store core.InviteStore, accountID, serverID string, now time.Time,
) {
	t.Helper()
	_, hash, codeErr := core.NewInviteCode()
	if codeErr != nil {
		t.Fatal(codeErr)
	}
	expires := now.Add(2 * time.Minute)
	invite := core.Invite{
		ID: mustID(t), MediaServerID: serverID, CreatedBy: accountID, Label: "Expiry race",
		ExpiresAt: &expires, CreatedAt: now.Add(2 * time.Second), UpdatedAt: now.Add(2 * time.Second),
	}
	if err := store.CreateInvite(t.Context(), invite, hash); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	clock := testutil.NewFakeClock(expires.Add(-time.Microsecond))
	entered, release := make(chan struct{}), make(chan struct{})
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	secondStarted := make(chan struct{})
	firstRedeem := redemptionCallback(t, now, entered, release)
	secondRedeem := redemptionCallback(t, now, nil, nil)
	go func() {
		_, err := store.RedeemInvite(t.Context(), inviteSignup(hash), clock, firstRedeem)
		firstDone <- err
	}()
	<-entered
	go func() {
		close(secondStarted)
		_, err := store.RedeemInvite(t.Context(), inviteSignup(hash), clock, secondRedeem)
		secondDone <- err
	}()
	<-secondStarted
	clock.Set(expires)
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatalf("first redemption: %v", err)
	}
	if err := <-secondDone; !errors.Is(err, core.ErrInviteUnavailable) {
		t.Fatalf("second redemption = %v, want unavailable", err)
	}
}

func redemptionCallback(
	t *testing.T, now time.Time, entered chan<- struct{}, release <-chan struct{},
) core.InviteRedeemFunc {
	t.Helper()
	redemptionID, mediaUserID := mustID(t), mustID(t)
	return func(_ context.Context, locked core.Invite, _ core.InviteUserLock) (core.InviteRedemption, error) {
		if entered != nil {
			close(entered)
			<-release
		}
		return core.InviteRedemption{
			ID: redemptionID, InviteID: locked.ID, MediaServerID: locked.MediaServerID,
			MediaUserID: mediaUserID, Username: "expiry-user", RedeemedAt: now.Add(time.Minute),
		}, nil
	}
}

func testInviteProvisioningFailure(
	t *testing.T, pool *sql.DB, reader core.InviteReader, store core.InviteStore,
	accountID, serverID string, now time.Time,
) {
	t.Helper()
	failure := core.InviteProvisioningFailure{
		ID: mustID(t), InviteID: mustID(t), MediaServerID: serverID, MediaUserID: mustID(t),
		MediaUserOwned: true, Username: "cleanup-user", Reason: core.InviteProvisioningCleanupFailed,
		CreatedAt: now.Add(3 * time.Second), UpdatedAt: now.Add(3 * time.Second),
	}
	_, hash, codeErr := core.NewInviteCode()
	if codeErr != nil {
		t.Fatal(codeErr)
	}
	invite := core.Invite{
		ID: failure.InviteID, MediaServerID: serverID, CreatedBy: accountID, Label: "Cleanup",
		CreatedAt: now.Add(3 * time.Second), UpdatedAt: now.Add(3 * time.Second),
	}
	if err := store.CreateInvite(t.Context(), invite, hash); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if err := store.RecordInviteProvisioningFailure(t.Context(), failure); err != nil {
		t.Fatalf("RecordInviteProvisioningFailure: %v", err)
	}
	var gotID, gotUserID, gotUsername, gotReason string
	var gotOwned bool
	query := "SELECT invite_id, media_user_id, media_user_owned, username, reason FROM invite_provisioning_failures WHERE id = $1"
	if err := pool.QueryRowContext(t.Context(), query, failure.ID).Scan(
		&gotID, &gotUserID, &gotOwned, &gotUsername, &gotReason,
	); err != nil {
		t.Fatalf("select provisioning failure: %v", err)
	}
	if gotID != failure.InviteID || gotUserID != failure.MediaUserID || !gotOwned ||
		gotUsername != failure.Username || gotReason != string(failure.Reason) {
		t.Fatalf("stored failure = (%q, %q, %t, %q, %q), want %+v",
			gotID, gotUserID, gotOwned, gotUsername, gotReason, failure)
	}
	lookup, err := reader.GetInviteByCodeHash(t.Context(), hash)
	if err != nil || !lookup.Blocked {
		t.Fatalf("invite with pending cleanup lookup = %+v, %v; want blocked", lookup, err)
	}
	failures, ok := store.(core.InviteProvisioningFailureStore)
	if !ok {
		t.Fatal("invite store lacks provisioning failure support")
	}
	if err := failures.DismissInviteProvisioningFailure(t.Context(), failure.ID, now.Add(4*time.Second)); err != nil {
		t.Fatalf("dismiss durable failure fixture: %v", err)
	}
	assertPreReconciliationFailureDefaultsSafe(t, pool, failures, failure, now.Add(4*time.Second))
}

func assertPreReconciliationFailureDefaultsSafe(
	t *testing.T, pool *sql.DB, failures core.InviteProvisioningFailureStore,
	fixture core.InviteProvisioningFailure, at time.Time,
) {
	t.Helper()
	id := mustID(t)
	stamp := at.Format(time.RFC3339Nano)
	_, err := pool.ExecContext(t.Context(), `INSERT INTO invite_provisioning_failures
        (id, invite_id, media_server_id, media_user_id, username, reason, created_at, updated_at)
        VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, id, fixture.InviteID, fixture.MediaServerID,
		fixture.MediaUserID, fixture.Username, string(core.InviteProvisioningCreateAmbiguous), stamp)
	if err != nil {
		t.Fatalf("insert pre-reconciliation failure shape: %v", err)
	}
	var owned, terminal bool
	var lastError string
	if err := pool.QueryRowContext(t.Context(),
		"SELECT media_user_owned, terminal, last_error FROM invite_provisioning_failures WHERE id = $1", id,
	).Scan(&owned, &terminal, &lastError); err != nil {
		t.Fatalf("read pre-reconciliation failure defaults: %v", err)
	}
	if owned || !terminal || lastError != core.InviteManualResolutionError {
		t.Fatalf("pre-reconciliation defaults owned=%t terminal=%t error=%q", owned, terminal, lastError)
	}
	if err := failures.DismissInviteProvisioningFailure(t.Context(), id, at); err != nil {
		t.Fatalf("dismiss pre-reconciliation failure fixture: %v", err)
	}
}

func testInviteProvisioningFailureCrashRecovery(
	t *testing.T, store core.InviteStore, accountID, serverID string, now time.Time,
) {
	t.Helper()
	failures, ok := store.(core.InviteProvisioningFailureStore)
	if !ok {
		t.Fatal("invite store lacks provisioning failure lease support")
	}
	invite, _ := createInviteFixture(t, store, accountID, serverID, "Crash recovery", now.Add(20*time.Second))
	failure := provisioningFailureFixture(t, invite, now.Add(20*time.Second))
	if err := store.RecordInviteProvisioningFailure(t.Context(), failure); err != nil {
		t.Fatalf("record provisioning failure: %v", err)
	}
	firstAt := now.Add(21 * time.Second)
	first := core.InviteProvisioningLease{Token: mustID(t), ExpiresAt: firstAt.Add(30 * time.Second)}
	claimed, claimErr := failures.ClaimInviteProvisioningFailure(t.Context(), first, firstAt)
	if claimErr != nil || claimed.Attempts != 1 {
		t.Fatalf("first claim = %+v, %v", claimed, claimErr)
	}
	second := core.InviteProvisioningLease{Token: mustID(t), ExpiresAt: first.ExpiresAt.Add(31 * time.Second)}
	if _, err := failures.ClaimInviteProvisioningFailure(t.Context(), second, firstAt.Add(time.Second)); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("claim before lease expiry = %v, want not found", err)
	}
	reclaimed, reclaimErr := failures.ClaimInviteProvisioningFailure(t.Context(), second, first.ExpiresAt.Add(time.Second))
	if reclaimErr != nil || reclaimed.ID != failure.ID || reclaimed.Attempts != 2 {
		t.Fatalf("reclaim after crash = %+v, %v", reclaimed, reclaimErr)
	}
	postponedAt := first.ExpiresAt.Add(2 * time.Second)
	if err := failures.PostponeInviteProvisioningFailure(t.Context(), failure.ID, first.Token, "busy", postponedAt, postponedAt); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("postpone with the lease of another worker = %v, want not found", err)
	}
	if err := failures.PostponeInviteProvisioningFailure(t.Context(), failure.ID, second.Token, "busy", postponedAt, postponedAt); err != nil {
		t.Fatalf("postpone: %v", err)
	}
	third := core.InviteProvisioningLease{Token: mustID(t), ExpiresAt: second.ExpiresAt}
	reclaimed, reclaimErr = failures.ClaimInviteProvisioningFailure(t.Context(), third, postponedAt)
	if reclaimErr != nil || reclaimed.Attempts != 2 || reclaimed.LastError != "busy" {
		t.Fatalf("claim after a postponed attempt = %+v, %v, want the same attempt again", reclaimed, reclaimErr)
	}
	for expected := 3; expected <= core.MaxInviteProvisioningAttempts; expected++ {
		claimAt := first.ExpiresAt.Add(time.Duration(expected) * time.Second)
		if err := failures.RescheduleInviteProvisioningFailure(
			t.Context(), failure.ID, reclaimed.LeaseToken, "retry", claimAt, claimAt, false,
		); err != nil {
			t.Fatalf("reschedule attempt %d: %v", expected, err)
		}
		lease := core.InviteProvisioningLease{Token: mustID(t), ExpiresAt: claimAt.Add(30 * time.Second)}
		reclaimed, reclaimErr = failures.ClaimInviteProvisioningFailure(t.Context(), lease, claimAt)
		if reclaimErr != nil || reclaimed.Attempts != expected {
			t.Fatalf("claim attempt %d = %+v, %v", expected, reclaimed, reclaimErr)
		}
	}
	if !reclaimed.Terminal {
		t.Fatal("eighth claim was not atomically marked terminal")
	}
	afterFinal := core.InviteProvisioningLease{Token: mustID(t), ExpiresAt: second.ExpiresAt.Add(time.Minute)}
	if _, err := failures.ClaimInviteProvisioningFailure(t.Context(), afterFinal, second.ExpiresAt.Add(time.Second)); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("claim after terminal crash = %v, want not found", err)
	}
	dismissAt := reclaimed.LeaseExpiresAt.Add(time.Microsecond)
	if err := failures.DismissInviteProvisioningFailure(t.Context(), failure.ID, dismissAt); err != nil {
		t.Fatalf("dismiss crash fixture: %v", err)
	}
}

func testInviteProvisioningFailureDismissalLease(
	t *testing.T, store core.InviteStore, accountID, serverID string, now time.Time,
) {
	t.Helper()
	failures, ok := store.(core.InviteProvisioningFailureStore)
	if !ok {
		t.Fatal("invite store lacks provisioning failure lease support")
	}
	invite, _ := createInviteFixture(t, store, accountID, serverID, "Dismissal lease", now.Add(30*time.Second))
	failure := provisioningFailureFixture(t, invite, now.Add(30*time.Second))
	if err := store.RecordInviteProvisioningFailure(t.Context(), failure); err != nil {
		t.Fatalf("record provisioning failure: %v", err)
	}
	claimAt := now.Add(31 * time.Second)
	lease := core.InviteProvisioningLease{Token: mustID(t), ExpiresAt: claimAt.Add(30 * time.Second)}
	claimed, err := failures.ClaimInviteProvisioningFailure(t.Context(), lease, claimAt)
	if err != nil {
		t.Fatalf("claim provisioning failure: %v", err)
	}
	if err := failures.DismissInviteProvisioningFailure(t.Context(), failure.ID, claimAt); !errors.Is(err, core.ErrInviteProvisioningFailureLeased) {
		t.Fatalf("dismiss live lease = %v", err)
	}
	if err := failures.CompleteInviteProvisioningCleanup(t.Context(), failure.ID, claimed.LeaseToken); err != nil {
		t.Fatalf("complete after refused dismissal: %v", err)
	}
}

type inviteReconcileProvisioner struct {
	user        core.MediaUser
	found       bool
	policyUsers []string
	policy      core.MediaUserPolicyChange
	nameLookups int
}

func (*inviteReconcileProvisioner) CreateUser(context.Context, string, string) (core.MediaUser, error) {
	return core.MediaUser{}, errors.New("unexpected create")
}

func (p *inviteReconcileProvisioner) UpdateUserPolicy(_ context.Context, userID string, change core.MediaUserPolicyChange) error {
	p.policyUsers = append(p.policyUsers, userID)
	p.policy = change
	return nil
}

func (*inviteReconcileProvisioner) DeleteUser(context.Context, string) error { return nil }

func (p *inviteReconcileProvisioner) FindUserByName(context.Context, string) (core.MediaUser, bool, error) {
	p.nameLookups++
	return core.MediaUser{ID: mustStaticID(), Name: "replacement"}, true, nil
}

func (p *inviteReconcileProvisioner) FindUserByID(context.Context, string) (core.MediaUser, bool, error) {
	return p.user, p.found, nil
}

type inviteReconcileAcquirer struct {
	provisioner *inviteReconcileProvisioner
	acquired    int
}

func (a *inviteReconcileAcquirer) AcquireUserProvisioner(
	context.Context, string,
) (core.MediaUserProvisioner, func(), error) {
	a.acquired++
	return a.provisioner, func() {}, nil
}

type inviteReconcileMetrics struct{}

func (inviteReconcileMetrics) ObserveInviteReconciliation(string, string) {}
func (inviteReconcileMetrics) SetInviteProvisioningBacklog(int64)         {}

func testInviteAmbiguousIdentityBranches(
	t *testing.T, pool *sql.DB, store core.InviteStore, accountID, serverID string, now time.Time,
) {
	t.Helper()
	failures, ok := store.(core.InviteProvisioningFailureStore)
	if !ok {
		t.Fatal("invite store lacks provisioning failure lease support")
	}
	stableInvite, _ := createInviteFixture(t, store, accountID, serverID, "Stable identity", now.Add(40*time.Second))
	stable := provisioningFailureFixture(t, stableInvite, now.Add(40*time.Second))
	stable.Reason = core.InviteProvisioningCreateAmbiguous
	if err := store.RecordInviteProvisioningFailure(t.Context(), stable); err != nil {
		t.Fatalf("record stable identity failure: %v", err)
	}
	provisioner := &inviteReconcileProvisioner{
		user: core.MediaUser{ID: stable.MediaUserID, Name: stable.Username}, found: true,
	}
	runInviteReconcilerPass(t, failures, provisioner, now.Add(41*time.Second))
	assertStableIdentityRedemption(t, pool, stableInvite.ID, stable.MediaUserID, provisioner)

	missingInvite, _ := createInviteFixture(t, store, accountID, serverID, "Missing identity", now.Add(42*time.Second))
	missing := provisioningFailureFixture(t, missingInvite, now.Add(42*time.Second))
	missing.MediaUserID, missing.MediaUserOwned = "", false
	missing.Reason, missing.Terminal = core.InviteProvisioningCreateAmbiguous, true
	missing.LastError = core.InviteManualResolutionError
	if err := store.RecordInviteProvisioningFailure(t.Context(), missing); err != nil {
		t.Fatalf("record missing identity failure: %v", err)
	}
	acquirer := runInviteReconcilerPass(t, failures, provisioner, now.Add(43*time.Second))
	assertTerminalIdentityFailure(t, pool, missing.ID, acquirer, provisioner)
}

func runInviteReconcilerPass(
	t *testing.T, store core.InviteProvisioningFailureStore, provisioner *inviteReconcileProvisioner, now time.Time,
) *inviteReconcileAcquirer {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	acquirer := &inviteReconcileAcquirer{provisioner: provisioner}
	worker, err := inviteapp.NewReconciler(inviteapp.ReconcilerConfig{Interval: time.Second}, inviteapp.ReconcilerDependencies{
		Store: store, Provisioners: acquirer, Locks: testutil.NewUserLocks(), Clock: testutil.NewFakeClock(now), Metrics: inviteReconcileMetrics{},
		Logger: slog.New(slog.DiscardHandler), Wait: func(context.Context, time.Duration) error {
			cancel()
			return context.Canceled
		},
	})
	if err != nil {
		t.Fatalf("NewReconciler: %v", err)
	}
	if err := worker.Run(ctx); err != nil {
		t.Fatalf("Run reconciler pass: %v", err)
	}
	return acquirer
}

func assertStableIdentityRedemption(
	t *testing.T, pool *sql.DB, inviteID, mediaUserID string, provisioner *inviteReconcileProvisioner,
) {
	t.Helper()
	var storedID string
	if err := pool.QueryRowContext(t.Context(),
		"SELECT media_user_id FROM invite_redemptions WHERE invite_id = $1", inviteID,
	).Scan(&storedID); err != nil {
		t.Fatalf("read stable identity redemption: %v", err)
	}
	if storedID != mediaUserID || !slices.Equal(provisioner.policyUsers, []string{mediaUserID}) || provisioner.nameLookups != 0 {
		t.Fatalf("stored id=%q policies=%v name lookups=%d", storedID, provisioner.policyUsers, provisioner.nameLookups)
	}
}

func assertTerminalIdentityFailure(
	t *testing.T, pool *sql.DB, failureID string, acquirer *inviteReconcileAcquirer,
	provisioner *inviteReconcileProvisioner,
) {
	t.Helper()
	var terminal, owned bool
	var lastError, leaseToken string
	if err := pool.QueryRowContext(t.Context(),
		"SELECT terminal, media_user_owned, last_error, lease_token FROM invite_provisioning_failures WHERE id = $1", failureID,
	).Scan(&terminal, &owned, &lastError, &leaseToken); err != nil {
		t.Fatalf("read terminal identity failure: %v", err)
	}
	if !terminal || owned || lastError != core.InviteManualResolutionError || leaseToken != "" ||
		acquirer.acquired != 0 || provisioner.nameLookups != 0 {
		t.Fatalf("terminal=%t owned=%t error=%q lease=%q acquired=%d name lookups=%d",
			terminal, owned, lastError, leaseToken, acquirer.acquired, provisioner.nameLookups)
	}
}

func mustStaticID() string { return "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" }

func testInviteProvisioningFailureBlocksWaiter(
	t *testing.T, pool *sql.DB, reader core.InviteReader, store core.InviteStore,
	accountID, serverID string, now time.Time,
) {
	t.Helper()
	invite, hash := createInviteFixture(t, store, accountID, serverID, "Failure race", now.Add(4*time.Second))
	entered, release := make(chan struct{}), make(chan struct{})
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	secondStarted := make(chan struct{})
	var callbacks atomic.Int32
	cause := errors.New("provisioning failed")
	failureID, mediaUserID := mustID(t), mustID(t)
	signup := inviteSignup(hash)
	signup.ID = failureID
	redeem := func(_ context.Context, locked core.Invite, _ core.InviteUserLock) (core.InviteRedemption, error) {
		if callbacks.Add(1) != 1 {
			return core.InviteRedemption{InviteID: locked.ID}, errors.New("unexpected second provisioning callback")
		}
		close(entered)
		<-release
		failure := core.InviteProvisioningFailure{
			ID: failureID, InviteID: locked.ID, MediaServerID: locked.MediaServerID,
			MediaUserID: mediaUserID, MediaUserOwned: true, Username: "cleanup-user",
			Reason:    core.InviteProvisioningCleanupFailed,
			CreatedAt: now.Add(5 * time.Second), UpdatedAt: now.Add(5 * time.Second),
		}
		return core.InviteRedemption{}, &core.InviteProvisioningError{Failure: failure, Err: cause}
	}
	clock := testutil.NewFakeClock(now.Add(5 * time.Second))
	go func() { _, err := store.RedeemInvite(t.Context(), signup, clock, redeem); firstDone <- err }()
	<-entered
	go func() {
		close(secondStarted)
		_, err := store.RedeemInvite(t.Context(), signup, clock, redeem)
		secondDone <- err
	}()
	<-secondStarted
	close(release)
	firstErr := <-firstDone
	committed, committedOK := errors.AsType[*core.InviteProvisioningError](firstErr)
	if !errors.Is(firstErr, cause) || !committedOK || committed == nil || committed.Failure.ID != failureID {
		t.Fatalf("first acceptance = %v, want committed provisioning failure %q", firstErr, failureID)
	}
	if err := <-secondDone; !errors.Is(err, core.ErrInviteUnavailable) {
		t.Fatalf("waiting acceptance = %v, want unavailable", err)
	}
	if callbacks.Load() != 1 {
		t.Fatalf("provisioning callbacks = %d, want 1", callbacks.Load())
	}
	assertFailedInviteOutcome(t, pool, reader, invite.ID, 1)
}

func testInviteProvisioningFailureInsertError(
	t *testing.T, pool *sql.DB, reader core.InviteReader, store core.InviteStore,
	accountID, serverID string, now time.Time,
) {
	t.Helper()
	target, hash := createInviteFixture(t, store, accountID, serverID, "Failure insert", now.Add(8*time.Second))
	cause := errors.New("provisioning failed")
	redeem := func(_ context.Context, locked core.Invite, _ core.InviteUserLock) (core.InviteRedemption, error) {
		failure := provisioningFailureFixture(t, locked, now.Add(9*time.Second))
		failure.MediaServerID = mustID(t)
		return core.InviteRedemption{}, &core.InviteProvisioningError{Failure: failure, Err: cause}
	}
	_, err := store.RedeemInvite(t.Context(), inviteSignup(hash), testutil.NewFakeClock(now.Add(9*time.Second)), redeem)
	if !errors.Is(err, core.ErrInviteProvisioningFailureRecord) || !errors.Is(err, cause) {
		t.Fatalf("acceptance error = %v, want provisioning and record failures", err)
	}
	if committed, ok := errors.AsType[*core.InviteProvisioningError](err); ok && committed != nil {
		t.Fatalf("acceptance error falsely proves committed failure: %v", err)
	}
	if _, err := reader.GetInviteByCodeHash(t.Context(), hash); err != nil {
		t.Fatalf("target invite lookup after failed record insert: %v", err)
	}
	assertFailedInviteOutcome(t, pool, reader, target.ID, 0)
}

func testInviteProvisioningFailureAmbiguousCommit(
	t *testing.T, pool *sql.DB, store core.InviteStore, accountID, serverID string, now time.Time,
) {
	t.Helper()
	invite, _ := createInviteFixture(t, store, accountID, serverID, "Ambiguous failure commit", now.Add(10*time.Second))
	failure := provisioningFailureFixture(t, invite, now.Add(11*time.Second))
	// Model a committed write whose successful result did not reach the caller.
	if err := store.RecordInviteProvisioningFailure(t.Context(), failure); err != nil {
		t.Fatalf("initial provisioning failure write: %v", err)
	}
	if err := store.RecordInviteProvisioningFailure(t.Context(), failure); err != nil {
		t.Fatalf("retry after ambiguous commit: %v", err)
	}
	var count int
	if err := pool.QueryRowContext(t.Context(),
		"SELECT COUNT(*) FROM invite_provisioning_failures WHERE id = $1", failure.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count retried provisioning failure: %v", err)
	}
	if count != 1 {
		t.Fatalf("provisioning failures after ambiguous retry = %d, want 1", count)
	}
}

func createInviteFixture(
	t *testing.T, store core.InviteStore, accountID, serverID, label string, now time.Time,
) (core.Invite, [sha256.Size]byte) {
	t.Helper()
	_, hash, err := core.NewInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	invite := core.Invite{
		ID: mustID(t), MediaServerID: serverID, CreatedBy: accountID, Label: label,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateInvite(t.Context(), invite, hash); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	return invite, hash
}

func provisioningFailureFixture(t *testing.T, invite core.Invite, now time.Time) core.InviteProvisioningFailure {
	t.Helper()
	return core.InviteProvisioningFailure{
		ID: mustID(t), InviteID: invite.ID, MediaServerID: invite.MediaServerID,
		MediaUserID: mustID(t), MediaUserOwned: true, Username: "cleanup-user",
		Reason:    core.InviteProvisioningCleanupFailed,
		CreatedAt: now, UpdatedAt: now,
	}
}

func assertFailedInviteOutcome(
	t *testing.T, pool *sql.DB, reader core.InviteReader, inviteID string, wantFailures int32,
) {
	t.Helper()
	invite, err := reader.GetInvite(t.Context(), inviteID)
	if err != nil || invite.UseCount != 0 {
		t.Fatalf("invite after provisioning failure = %+v, %v", invite, err)
	}
	var redemptions, failures int32
	if err := pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM invite_redemptions WHERE invite_id = $1", inviteID).Scan(&redemptions); err != nil {
		t.Fatalf("count invite redemptions: %v", err)
	}
	if err := pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM invite_provisioning_failures WHERE invite_id = $1", inviteID).Scan(&failures); err != nil {
		t.Fatalf("count invite provisioning failures: %v", err)
	}
	if redemptions != 0 || failures != wantFailures {
		t.Fatalf("redemptions=%d failures=%d, want 0, %d", redemptions, failures, wantFailures)
	}
}

func runMediaServerEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	reader, writer, err := db.NewMediaServerStores(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	now := core.NormalizeTime(time.Date(2026, 9, 23, 12, 0, 0, 123456789, time.FixedZone("west", -4*60*60)))
	first := core.MediaServerRecord{
		ID: mustID(t), Kind: core.MediaServerKindJellyfin, Name: "Alpha", BaseURL: "https://alpha.example.test",
		CreatedAt: now, UpdatedAt: now, CredentialCiphertext: []byte{1, 2, 3},
	}
	second := core.MediaServerRecord{
		ID: mustID(t), Kind: core.MediaServerKindJellyfin, Name: "Beta", BaseURL: "http://beta.example.test:8096/jellyfin",
		AllowInsecure: true, CreatedAt: now, UpdatedAt: now, CredentialCiphertext: []byte{4, 5, 6},
	}
	accented := mediaServerRecord(t, "\u00c9clair", "https://accented.example.test", now)
	lowercase := mediaServerRecord(t, "zebra", "https://lowercase.example.test", now)
	for _, record := range []core.MediaServerRecord{accented, lowercase, second, first} {
		if createErr := writer.CreateMediaServer(context.Background(), record); createErr != nil {
			t.Fatalf("CreateMediaServer(%s): %v", record.Name, createErr)
		}
	}
	got, err := reader.GetMediaServer(context.Background(), first.ID)
	if err != nil || !reflect.DeepEqual(got, first) {
		t.Fatalf("GetMediaServer = %+v, %v; want %+v", got, err, first)
	}
	page, err := reader.ListMediaServers(context.Background(), "", 1)
	if err != nil || len(page) != 1 || page[0].Name != "Alpha" {
		t.Fatalf("ListMediaServers first page = %+v, %v", page, err)
	}
	page, err = reader.ListMediaServers(context.Background(), core.MediaServerNameKey("Alpha"), 4)
	if err != nil || !reflect.DeepEqual(mediaServerNames(page), []string{"Beta", "zebra", "\u00c9clair"}) {
		t.Fatalf("ListMediaServers after Alpha = %+v, %v", page, err)
	}
	duplicate := second
	duplicate.ID = mustID(t)
	if err := writer.CreateMediaServer(context.Background(), duplicate); !errors.Is(err, core.ErrAlreadyExists) {
		t.Fatalf("duplicate name = %v, want ErrAlreadyExists", err)
	}
	canonicalDuplicate := mediaServerRecord(t, "E\u0301CLAIR", "https://duplicate.example.test", now)
	if err := writer.CreateMediaServer(context.Background(), canonicalDuplicate); !errors.Is(err, core.ErrAlreadyExists) {
		t.Fatalf("canonical-equivalent name = %v, want ErrAlreadyExists", err)
	}
	if err := writer.DeleteMediaServer(context.Background(), first.ID); err != nil {
		t.Fatalf("DeleteMediaServer: %v", err)
	}
	if _, err := reader.GetMediaServer(context.Background(), first.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetMediaServer after delete = %v, want ErrNotFound", err)
	}
}

func mediaServerRecord(t *testing.T, name, baseURL string, now time.Time) core.MediaServerRecord {
	t.Helper()
	return core.MediaServerRecord{
		ID: mustID(t), Kind: core.MediaServerKindJellyfin, Name: name, BaseURL: baseURL,
		CreatedAt: now, UpdatedAt: now, CredentialCiphertext: []byte(name),
	}
}

func mediaServerNames(servers []core.MediaServer) []string {
	names := make([]string, 0, len(servers))
	for _, server := range servers {
		names = append(names, server.Name)
	}
	return names
}

func testOIDCIdentityStore(
	t *testing.T,
	pool *sql.DB,
	driver config.Driver,
	accounts core.AccountStore,
	admins core.AdminAccountStore,
	authorizer core.Authorizer,
) {
	t.Helper()
	fixture := prepareOIDCIdentityFixture(t, pool, driver, accounts)
	assertAccountPermissions(t, authorizer, fixture.created.Account.ID, ownerPermissions())
	assigned, err := admins.GrantRole(context.Background(), fixture.created.Account.ID, "owner")
	if err != nil || !assigned {
		t.Fatalf("overlapping manual owner role = %v, %v; want a distinct manual grant", assigned, err)
	}
	fixture.signIn.MappedRoles = nil
	fixture.signIn.Now = fixture.now.Add(time.Minute)
	existing, err := fixture.store.SignInOIDC(context.Background(), fixture.signIn)
	if err != nil || existing.Provisioned || existing.Account.ID != fixture.created.Account.ID {
		t.Fatalf("existing sign-in = %+v, %v", existing, err)
	}
	if len(existing.AddedRoles) != 0 || !slices.Equal(existing.RemovedRoles, []string{"owner"}) {
		t.Fatalf("reconciliation role delta = added %v removed %v", existing.AddedRoles, existing.RemovedRoles)
	}
	assertAccountPermissions(t, authorizer, fixture.created.Account.ID, ownerPermissions())
	assertOIDCIdentityRow(t, pool, fixture.created.Account.ID, fixture.signIn.Issuer, fixture.signIn.Subject, "Alice Example", "[]")
	testOIDCOtherIssuer(t, fixture.store, fixture.signIn, fixture.created.Account.ID, fixture.now)
}

type oidcIdentityFixture struct {
	store   core.OIDCAccountStore
	signIn  core.OIDCSignIn
	created core.OIDCSignInResult
	now     time.Time
}

func prepareOIDCIdentityFixture(
	t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore,
) oidcIdentityFixture {
	t.Helper()
	oidcStore, err := db.NewOIDCAccountStore(pool, driver)
	if err != nil {
		t.Fatalf("NewOIDCAccountStore: %v", err)
	}
	now := authorizationFixtureTime()
	assertOIDCProvisioningDisabled(t, oidcStore, now)
	createOIDCUsernameCollision(t, accounts, now)
	signIn := core.OIDCSignIn{
		Provider: "oidc", Issuer: "https://id.example", Subject: "subject-alice", UsernameClaim: "Alice Example",
		MappedRoles: []string{"owner"}, DefaultRole: "member", AutoProvision: true,
		Now: now,
	}
	testOIDCMissingRoleErrors(t, oidcStore, signIn)
	created, err := oidcStore.SignInOIDC(context.Background(), signIn)
	if err != nil || !created.Provisioned || created.Account.Username == "alice-example" {
		t.Fatalf("provision = %+v, %v", created, err)
	}
	if !slices.Equal(created.AddedRoles, []string{"owner"}) || len(created.RemovedRoles) != 0 {
		t.Fatalf("provision role delta = added %v removed %v", created.AddedRoles, created.RemovedRoles)
	}
	wantUsername, usernameErr := core.OIDCUsername(signIn.UsernameClaim, signIn.Issuer+"\x00"+signIn.Subject, 1)
	if usernameErr != nil || created.Account.Username != wantUsername {
		t.Fatalf("collision username = %q, %v; want %q", created.Account.Username, usernameErr, wantUsername)
	}
	return oidcIdentityFixture{store: oidcStore, signIn: signIn, created: created, now: now}
}

func assertOIDCProvisioningDisabled(t *testing.T, store core.OIDCAccountStore, now time.Time) {
	t.Helper()
	rejected := core.OIDCSignIn{
		Provider: "oidc", Issuer: "https://id.example", Subject: "rejected", UsernameClaim: "rejected-user", Now: now,
	}
	if _, err := store.SignInOIDC(context.Background(), rejected); !errors.Is(err, core.ErrOIDCProvisioningDisabled) {
		t.Fatalf("disabled provisioning = %v, want ErrOIDCProvisioningDisabled", err)
	}
}

func createOIDCUsernameCollision(t *testing.T, accounts core.AccountStore, now time.Time) {
	t.Helper()
	collision := core.Account{ID: mustID(t), Username: "alice-example", CreatedAt: now}
	if err := accounts.CreateAccount(context.Background(), collision); err != nil {
		t.Fatalf("create username collision: %v", err)
	}
}

func testConfiguredRoleLookup(t *testing.T, roles core.RoleReader) {
	t.Helper()
	for _, testCase := range []struct {
		name string
		want bool
	}{
		{name: "owner", want: true},
		{name: "member", want: true},
		{name: "missing-role", want: false},
	} {
		got, err := roles.RoleExists(context.Background(), testCase.name)
		if err != nil || got != testCase.want {
			t.Fatalf("RoleExists(%q) = %v, %v; want %v", testCase.name, got, err, testCase.want)
		}
	}
}

func testOIDCMissingRoleErrors(t *testing.T, store core.OIDCAccountStore, base core.OIDCSignIn) {
	t.Helper()
	tests := []struct {
		name   string
		mutate func(*core.OIDCSignIn)
	}{
		{name: "default", mutate: func(signIn *core.OIDCSignIn) {
			signIn.Subject = "missing-default-role"
			signIn.MappedRoles = nil
			signIn.DefaultRole = "missing-role"
		}},
		{name: "mapped", mutate: func(signIn *core.OIDCSignIn) {
			signIn.Subject = "missing-mapped-role"
			signIn.MappedRoles = []string{"missing-role"}
		}},
	}
	for _, testCase := range tests {
		t.Run("missing "+testCase.name+" role", func(t *testing.T) {
			signIn := base
			testCase.mutate(&signIn)
			_, err := store.SignInOIDC(context.Background(), signIn)
			if err == nil || errors.Is(err, core.ErrNotFound) {
				t.Fatalf("SignInOIDC error = %v, want opaque internal error", err)
			}
		})
	}
}

func testOIDCOtherIssuer(
	t *testing.T, oidcStore core.OIDCAccountStore, signIn core.OIDCSignIn, firstAccountID string, now time.Time,
) {
	t.Helper()
	otherIssuer := signIn
	otherIssuer.Issuer = "https://other-id.example"
	otherIssuer.MappedRoles = []string{"member"}
	otherIssuer.Now = now.Add(2 * time.Minute)
	other, otherErr := oidcStore.SignInOIDC(context.Background(), otherIssuer)
	if otherErr != nil || !other.Provisioned || other.Account.ID == firstAccountID {
		t.Fatalf("same subject under another issuer = %+v, %v; want distinct provisioned account", other, otherErr)
	}
}

func assertOIDCIdentityRow(t *testing.T, pool *sql.DB, accountID, issuer, subject, usernameClaim, mappedRoles string) {
	t.Helper()
	var gotAccount, gotSubject, gotUsernameClaim, gotRoles string
	err := pool.QueryRowContext(context.Background(),
		"SELECT account_id, subject, username_claim, mapped_roles FROM account_identities WHERE issuer = $1 AND subject = $2",
		issuer, subject,
	).Scan(&gotAccount, &gotSubject, &gotUsernameClaim, &gotRoles)
	if err != nil || gotAccount != accountID || gotSubject != subject ||
		gotUsernameClaim != usernameClaim || gotRoles != mappedRoles {
		t.Fatalf("OIDC identity row = %q %q %q %q, %v", gotAccount, gotSubject, gotUsernameClaim, gotRoles, err)
	}
}

func runAuthorizationEngineTests(
	t *testing.T,
	pool *sql.DB,
	driver config.Driver,
	store core.AccountStore,
	adminStore core.AdminAccountStore,
	authorizer core.Authorizer,
	roles core.RoleReader,
) {
	t.Helper()
	t.Run("built-in role authorization", func(t *testing.T) {
		testBuiltInRoleAuthorization(t, store, adminStore, authorizer, roles)
	})
	t.Run("stored notification permission remains accepted", func(t *testing.T) {
		testStoredNotificationPermission(t, pool, driver, store, authorizer)
	})
	t.Run("role foreign keys and cascades", func(t *testing.T) {
		testRoleForeignKeysAndCascades(t, pool, driver, store)
	})
	t.Run("foreign key schema contract", func(t *testing.T) { testForeignKeySchema(t, pool, driver) })
}

func testStoredNotificationPermission(
	t *testing.T,
	pool *sql.DB,
	driver config.Driver,
	accounts core.AccountStore,
	authorizer core.Authorizer,
) {
	t.Helper()
	account := core.Account{
		ID: mustID(t), Username: "stored-notification-" + mustID(t), CreatedAt: authorizationFixtureTime(),
	}
	if err := accounts.CreateAccount(t.Context(), account); err != nil {
		t.Fatalf("create stored-permission account: %v", err)
	}
	roleID := mustID(t)
	roleName := "stored-notification-" + roleID
	execTestSQL(t, pool, `INSERT INTO roles (id,name,description,built_in,created_at)
        VALUES ($1,$2,'Forward-compatible notification role',FALSE,$3)`,
		roleID, roleName, migrationTimestamp(driver, account.CreatedAt))
	execTestSQL(t, pool, "INSERT INTO role_permissions (role_id,permission) VALUES ($1,$2)",
		roleID, string(core.PermissionNotificationsManageOwn))
	execTestSQL(t, pool, "INSERT INTO account_roles (account_id,role_id,source) VALUES ($1,$2,'manual')",
		account.ID, roleID)
	want := []core.Permission{core.PermissionAccountManageOwn, core.PermissionNotificationsManageOwn}
	assertAccountPermissions(t, authorizer, account.ID, want)
	assertAuthorizationSnapshot(t, authorizer, account.ID, []string{roleName}, want)
	execTestSQL(t, pool, "DELETE FROM accounts WHERE id=$1", account.ID)
	execTestSQL(t, pool, "DELETE FROM roles WHERE id=$1", roleID)
}

func newAuthorizationTestStores(
	t *testing.T,
	pool *sql.DB,
	driver config.Driver,
) (core.Authorizer, core.RoleReader, core.AdminAccountStore) {
	t.Helper()
	authorizer, roles, err := db.NewAuthorizationStores(pool, driver)
	if err != nil {
		t.Fatalf("NewAuthorizationStores: %v", err)
	}
	adminStore, err := db.NewAdminAccountStore(pool, driver)
	if err != nil {
		t.Fatalf("NewAdminAccountStore: %v", err)
	}
	return authorizer, roles, adminStore
}

func testRoleMigrationNotice(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare role migration: %v", err)
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 5); err != nil {
		t.Fatalf("roll back role migration: %v", err)
	}
	store, _, err := db.NewAccountStores(pool, driver)
	if err != nil {
		t.Fatalf("NewAccountStores: %v", err)
	}
	account := core.Account{ID: mustID(t), Username: "legacy-" + mustID(t), CreatedAt: authorizationFixtureTime()}
	if err := store.CreateAccount(ctx, account); err != nil {
		t.Fatalf("create legacy role-less account: %v", err)
	}
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	if err := db.MigrateWithLogger(ctx, pool, driver, logger); err != nil {
		t.Fatalf("apply role migration: %v", err)
	}
	if !strings.Contains(logs.String(), "existing accounts were left without roles") {
		t.Fatalf("migration notice = %q", logs.String())
	}
	var assignments int
	if err := pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM account_roles WHERE account_id = $1", account.ID).Scan(&assignments); err != nil {
		t.Fatalf("count legacy role assignments: %v", err)
	}
	if assignments != 0 {
		t.Fatalf("legacy account received %d guessed roles", assignments)
	}
	logs.Reset()
	if err := db.MigrateWithLogger(ctx, pool, driver, logger); err != nil {
		t.Fatalf("idempotent role migration: %v", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("already-applied migration logged notice: %q", logs.String())
	}
	assertSeedCount(t, pool, "roles", 2)
	assertSeedCount(t, pool, "role_permissions", 13)
	if _, err := pool.ExecContext(ctx, "DELETE FROM accounts WHERE id = $1", account.ID); err != nil {
		t.Fatalf("delete legacy role-less account: %v", err)
	}
	if err := db.MigrateDownAll(ctx, pool, driver); err != nil {
		t.Fatalf("clean role migration fixture: %v", err)
	}
}

func testRoleSourceMigrationRoundTrip(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare role source migration: %v", err)
	}
	accountID := mustID(t)
	username := "role-source-" + mustID(t)
	createdAt := migrationCreatedAt(driver)
	if _, err := pool.ExecContext(ctx,
		"INSERT INTO accounts (id, username, username_key, created_at) VALUES ($1, $2, $2, $3)",
		accountID, username, createdAt,
	); err != nil {
		t.Fatalf("create role source fixture account: %v", err)
	}
	var roleID string
	if err := pool.QueryRowContext(ctx, "SELECT id FROM roles WHERE name = 'owner'").Scan(&roleID); err != nil {
		t.Fatalf("select owner role: %v", err)
	}
	for _, source := range []string{"manual", "oidc"} {
		if _, err := pool.ExecContext(ctx,
			"INSERT INTO account_roles (account_id, role_id, source) VALUES ($1, $2, $3)",
			accountID, roleID, source,
		); err != nil {
			t.Fatalf("insert %s role source: %v", source, err)
		}
	}
	if err := db.MigrateDownTo(ctx, pool, driver, 8); err != nil {
		t.Fatalf("roll back role source migration: %v", err)
	}
	assertRowCount(t, pool, "SELECT COUNT(*) FROM account_roles WHERE account_id = $1", accountID, 1)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("re-apply role source migration: %v", err)
	}
	var source string
	if err := pool.QueryRowContext(ctx,
		"SELECT source FROM account_roles WHERE account_id = $1 AND role_id = $2", accountID, roleID,
	).Scan(&source); err != nil || source != "manual" {
		t.Fatalf("restored role source = %q, %v; want manual", source, err)
	}
	if _, err := pool.ExecContext(ctx, "DELETE FROM accounts WHERE id = $1", accountID); err != nil {
		t.Fatalf("delete role source fixture: %v", err)
	}
}

func assertSeedCount(t *testing.T, pool *sql.DB, table string, want int) {
	t.Helper()
	query := map[string]string{
		"roles":            "SELECT COUNT(*) FROM roles",
		"role_permissions": "SELECT COUNT(*) FROM role_permissions",
	}[table]
	var got int
	if err := pool.QueryRowContext(context.Background(), query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s seed count = %d, %v; want %d", table, got, err, want)
	}
}

func testBuiltInRoleAuthorization(
	t *testing.T,
	accounts core.AccountStore,
	admins core.AdminAccountStore,
	authorizer core.Authorizer,
	roles core.RoleReader,
) {
	t.Helper()
	ctx := context.Background()
	owner := core.Account{ID: mustID(t), Username: "owner-" + mustID(t), CreatedAt: authorizationFixtureTime()}
	member := core.Account{ID: mustID(t), Username: "member-" + mustID(t), CreatedAt: authorizationFixtureTime()}
	roleless := core.Account{ID: mustID(t), Username: "roleless-" + mustID(t), CreatedAt: authorizationFixtureTime()}
	if err := admins.CreateAccountWithRole(ctx, owner, "owner"); err != nil {
		t.Fatalf("create owner: %v", err)
	}
	if err := admins.CreateAccountWithRole(ctx, member, "member"); err != nil {
		t.Fatalf("create member: %v", err)
	}
	if err := accounts.CreateAccount(ctx, roleless); err != nil {
		t.Fatalf("create role-less account: %v", err)
	}
	failed := core.Account{ID: mustID(t), Username: "failed-" + mustID(t), CreatedAt: authorizationFixtureTime()}
	if err := admins.CreateAccountWithRole(ctx, failed, "missing-role"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("create with missing role = %v, want ErrNotFound", err)
	}
	if _, err := accounts.GetAccount(ctx, failed.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("failed role assignment persisted account: %v", err)
	}
	wantOwner := ownerPermissions()
	assertBuiltInPermissions(t, authorizer, owner.ID, member.ID, roleless.ID, wantOwner)
	assertSeededRoles(t, roles, wantOwner)
	assertRolePagination(t, roles)
	assertRoleGrant(t, admins, roleless.ID)
}

func ownerPermissions() []core.Permission {
	wantOwner := make([]core.Permission, 0, len(core.PermissionCatalog()))
	for _, definition := range core.PermissionCatalog() {
		wantOwner = append(wantOwner, definition.ID)
	}
	slices.Sort(wantOwner)
	return wantOwner
}

func authorizationFixtureTime() time.Time {
	return time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
}

func assertBuiltInPermissions(
	t *testing.T,
	authorizer core.Authorizer,
	ownerID, memberID, rolelessID string,
	wantOwner []core.Permission,
) {
	t.Helper()
	assertAccountPermissions(t, authorizer, ownerID, wantOwner)
	assertAccountPermissions(t, authorizer, memberID, []core.Permission{
		core.PermissionAccountManageOwn, core.PermissionNotificationsManageOwn, core.PermissionRequestsCreate,
		core.PermissionRequestsReadOwn, core.PermissionStatsReadOwn,
	})
	assertAccountPermissions(t, authorizer, rolelessID, nil)
	assertAuthorizationSnapshot(t, authorizer, ownerID, []string{"owner"}, wantOwner)
	assertAuthorizationSnapshot(t, authorizer, memberID, []string{"member"}, []core.Permission{
		core.PermissionAccountManageOwn, core.PermissionNotificationsManageOwn, core.PermissionRequestsCreate,
		core.PermissionRequestsReadOwn, core.PermissionStatsReadOwn,
	})
	assertAuthorizationSnapshot(t, authorizer, rolelessID, nil, nil)
}

func assertAuthorizationSnapshot(
	t *testing.T,
	authorizer core.Authorizer,
	accountID string,
	wantRoles []string,
	wantPermissions []core.Permission,
) {
	t.Helper()
	got, err := authorizer.Snapshot(context.Background(), accountID)
	if err != nil {
		t.Fatalf("Snapshot(%q): %v", accountID, err)
	}
	if len(wantRoles) == 0 {
		wantRoles = []string{}
	}
	if len(wantPermissions) == 0 {
		wantPermissions = []core.Permission{}
	}
	if !slices.Equal(got.RoleNames, wantRoles) || !slices.Equal(got.Permissions, wantPermissions) {
		t.Fatalf("Snapshot(%q) = %+v, want roles %v permissions %v",
			accountID, got, wantRoles, wantPermissions)
	}
}

func assertSeededRoles(t *testing.T, roles core.RoleReader, wantOwner []core.Permission) {
	t.Helper()
	listed, err := roles.ListRoles(context.Background(), "", 10)
	if err != nil {
		t.Fatalf("ListRoles: %v", err)
	}
	wantRoles := []core.Role{
		{
			ID: "00000000-0000-4000-8000-000000000002", Name: "member",
			Description: "Access to owned data and creating requests.", BuiltIn: true,
			CreatedAt: time.Unix(0, 0).UTC(),
			Permissions: []core.Permission{
				core.PermissionAccountManageOwn, core.PermissionNotificationsManageOwn, core.PermissionRequestsCreate,
				core.PermissionRequestsReadOwn, core.PermissionStatsReadOwn,
			},
		},
		{
			ID: "00000000-0000-4000-8000-000000000001", Name: "owner",
			Description: "Full access to every Bloom permission.", BuiltIn: true,
			CreatedAt: time.Unix(0, 0).UTC(), Permissions: wantOwner,
		},
	}
	if !reflect.DeepEqual(listed, wantRoles) {
		t.Fatalf("roles = %+v, want %+v", listed, wantRoles)
	}
}

func assertRolePagination(t *testing.T, roles core.RoleReader) {
	t.Helper()
	firstPage, err := roles.ListRoles(context.Background(), "", 1)
	if err != nil || len(firstPage) != 1 || firstPage[0].Name != "member" {
		t.Fatalf("first role page = %+v, %v", firstPage, err)
	}
	secondPage, err := roles.ListRoles(context.Background(), firstPage[0].Name, 1)
	if err != nil || len(secondPage) != 1 || secondPage[0].Name != "owner" {
		t.Fatalf("second role page = %+v, %v", secondPage, err)
	}
}

func assertRoleGrant(t *testing.T, admins core.AdminAccountStore, rolelessID string) {
	t.Helper()
	assigned, err := admins.GrantRole(context.Background(), rolelessID, "member")
	if err != nil || !assigned {
		t.Fatalf("GrantRole(first) = %v, %v; want assigned", assigned, err)
	}
	assigned, err = admins.GrantRole(context.Background(), rolelessID, "member")
	if err != nil || assigned {
		t.Fatalf("GrantRole(idempotent) = %v, %v; want already held", assigned, err)
	}
	if _, err := admins.GrantRole(context.Background(), mustID(t), "member"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GrantRole(unknown account) = %v, want ErrNotFound", err)
	}
	if _, err := admins.GrantRole(context.Background(), rolelessID, "missing-role"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GrantRole(unknown role) = %v, want ErrNotFound", err)
	}
}

func assertAccountPermissions(t *testing.T, authorizer core.Authorizer, accountID string, want []core.Permission) {
	t.Helper()
	got, err := authorizer.Permissions(context.Background(), accountID)
	if err != nil {
		t.Fatalf("Permissions(%q): %v", accountID, err)
	}
	if len(want) == 0 {
		want = []core.Permission{}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Permissions(%q) = %v, want %v", accountID, got, want)
	}
}

func testRoleForeignKeysAndCascades(
	t *testing.T,
	pool *sql.DB,
	driver config.Driver,
	accounts core.AccountStore,
) {
	t.Helper()
	ctx := context.Background()
	account := core.Account{ID: mustID(t), Username: "fk-" + mustID(t), CreatedAt: authorizationFixtureTime()}
	if err := accounts.CreateAccount(ctx, account); err != nil {
		t.Fatalf("create foreign-key account: %v", err)
	}
	ownerRoleID := "00000000-0000-4000-8000-000000000001"
	assertConstraintFailure(t, pool,
		"INSERT INTO account_roles (account_id, role_id) VALUES ($1, $2)", mustID(t), ownerRoleID)
	assertConstraintFailure(t, pool,
		"INSERT INTO account_roles (account_id, role_id) VALUES ($1, $2)", account.ID, mustID(t))
	assertConstraintFailure(t, pool,
		"INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", mustID(t), "users.read")

	if _, err := pool.ExecContext(ctx,
		"INSERT INTO account_roles (account_id, role_id) VALUES ($1, $2)", account.ID, ownerRoleID); err != nil {
		t.Fatalf("assign role for account cascade: %v", err)
	}
	if _, err := pool.ExecContext(ctx, "DELETE FROM accounts WHERE id = $1", account.ID); err != nil {
		t.Fatalf("delete account for cascade: %v", err)
	}
	assertRowCount(t, pool, "SELECT COUNT(*) FROM account_roles WHERE account_id = $1", account.ID, 0)

	testRoleDeleteCascade(t, pool, driver, accounts)
}

func testRoleDeleteCascade(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	ctx := context.Background()
	roleID := mustID(t)
	account := core.Account{ID: mustID(t), Username: "cascade-" + mustID(t), CreatedAt: authorizationFixtureTime()}
	if err := accounts.CreateAccount(ctx, account); err != nil {
		t.Fatalf("create role-cascade account: %v", err)
	}
	if _, err := pool.ExecContext(ctx,
		"INSERT INTO roles (id, name, description, built_in, created_at) VALUES ($1, $2, $3, $4, $5)",
		roleID, "cascade-"+roleID, "cascade fixture", false, migrationCreatedAt(driver)); err != nil {
		t.Fatalf("create role cascade fixture: %v", err)
	}
	if _, err := pool.ExecContext(ctx,
		"INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, "users.read"); err != nil {
		t.Fatalf("create permission cascade fixture: %v", err)
	}
	if _, err := pool.ExecContext(ctx,
		"INSERT INTO account_roles (account_id, role_id) VALUES ($1, $2)", account.ID, roleID); err != nil {
		t.Fatalf("create assignment cascade fixture: %v", err)
	}
	if _, err := pool.ExecContext(ctx, "DELETE FROM roles WHERE id = $1", roleID); err != nil {
		t.Fatalf("delete role for cascade: %v", err)
	}
	assertRowCount(t, pool, "SELECT COUNT(*) FROM role_permissions WHERE role_id = $1", roleID, 0)
	assertRowCount(t, pool, "SELECT COUNT(*) FROM account_roles WHERE role_id = $1", roleID, 0)
}

func assertConstraintFailure(t *testing.T, pool *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := pool.ExecContext(context.Background(), query, args...); err == nil {
		t.Fatalf("constraint query succeeded: %s", query)
	}
}

func assertRowCount(t *testing.T, pool *sql.DB, query string, arg any, want int) {
	t.Helper()
	var got int
	if err := pool.QueryRowContext(context.Background(), query, arg).Scan(&got); err != nil || got != want {
		t.Fatalf("row count = %d, %v; want %d", got, err, want)
	}
}

func testForeignKeySchema(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	query := `SELECT m.name, fk."from", fk."table", fk."to", fk.on_delete
FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) fk
WHERE m.type = 'table' ORDER BY m.name, fk."from"`
	if driver == config.DriverPostgres {
		query = `SELECT tc.table_name, kcu.column_name, ccu.table_name, ccu.column_name, rc.delete_rule
FROM information_schema.table_constraints tc
JOIN information_schema.key_column_usage kcu ON tc.constraint_name = kcu.constraint_name AND tc.constraint_schema = kcu.constraint_schema
JOIN information_schema.referential_constraints rc ON tc.constraint_name = rc.constraint_name AND tc.constraint_schema = rc.constraint_schema
JOIN information_schema.key_column_usage ccu ON rc.unique_constraint_name = ccu.constraint_name AND rc.unique_constraint_schema = ccu.constraint_schema
  AND ccu.ordinal_position = kcu.position_in_unique_constraint
WHERE tc.constraint_type = 'FOREIGN KEY' AND tc.table_schema = current_schema()
ORDER BY tc.table_name, kcu.column_name`
	}
	rows, err := pool.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatalf("list foreign keys: %v", err)
	}
	defer func() { _ = rows.Close() }()
	got := make([]string, 0, len(expectedForeignKeys()))
	for rows.Next() {
		var table, column, target, targetColumn, action string
		if err := rows.Scan(&table, &column, &target, &targetColumn, &action); err != nil {
			t.Fatalf("scan foreign key: %v", err)
		}
		got = append(got, strings.Join([]string{table, column, target, targetColumn, action}, ":"))
	}
	want := expectedForeignKeys()
	if err := rows.Err(); err != nil || !slices.Equal(got, want) {
		t.Fatalf("foreign keys = %v, %v; want %v (accounts and sessions define none)", got, err, want)
	}
}

func expectedForeignKeys() []string {
	return []string{
		"account_contacts:account_id:accounts:id:CASCADE",
		"account_email_confirmations:account_id:accounts:id:CASCADE",
		"account_identities:account_id:accounts:id:CASCADE",
		"account_media_match_blocks:account_id:accounts:id:CASCADE",
		"account_media_match_blocks:media_server_id:media_servers:id:CASCADE",
		"account_media_users:account_id:accounts:id:CASCADE",
		"account_media_users:media_server_id:media_servers:id:CASCADE",
		"account_notification_preferences:account_id:accounts:id:CASCADE",
		"account_request_quotas:account_id:accounts:id:CASCADE",
		"account_roles:account_id:accounts:id:CASCADE",
		"account_roles:role_id:roles:id:CASCADE",
		"alert_channels:alert_id:alerts:id:CASCADE",
		"alert_channels:channel_id:notification_channels:id:CASCADE",
		"api_keys:account_id:accounts:id:CASCADE", "blocked_releases:account_id:accounts:id:SET NULL",
		"calendar_dates:kind:calendar_titles:kind:CASCADE",
		"calendar_dates:provider:calendar_titles:provider:CASCADE",
		"calendar_dates:provider_id:calendar_titles:provider_id:CASCADE",
		"definition_source:current_set_id:definition_sets:id:RESTRICT",
		"definition_source:previous_set_id:definition_sets:id:RESTRICT",
		"definitions:set_id:definition_sets:id:CASCADE",
		"deleted_watches:media_server_id:media_servers:id:CASCADE",
		"downloads:account_id:accounts:id:SET NULL",
		"import_uploads:import_id:imports:id:CASCADE",
		"imports:media_server_id:media_servers:id:CASCADE",
		"imports:requested_by:accounts:id:RESTRICT",
		"indexer_site_definitions:site_id:indexer_sites:id:CASCADE",
		"indexer_site_logins:site_id:indexer_sites:id:CASCADE",
		"indexer_site_passes:site_id:indexer_sites:id:CASCADE",
		"indexer_site_sessions:site_id:indexer_sites:id:CASCADE",
		"indexer_site_uses:site_id:indexer_sites:id:CASCADE",
		"invite_libraries:invite_id:invites:id:CASCADE",
		"invite_provisioning_failures:account_id:accounts:id:SET NULL",
		"invite_provisioning_failures:invite_id:invites:id:RESTRICT",
		"invite_provisioning_failures:media_server_id:media_servers:id:RESTRICT",
		"invite_redemptions:invite_id:invites:id:RESTRICT",
		"invite_redemptions:media_server_id:media_servers:id:RESTRICT",
		"invites:created_by_account_id:accounts:id:RESTRICT",
		"invites:media_server_id:media_servers:id:RESTRICT",
		"library_episode_files:media_server_id:media_servers:id:CASCADE",
		"library_item_genres:media_server_id:media_servers:id:CASCADE",
		"library_items:media_server_id:media_servers:id:CASCADE",
		"library_syncs:media_server_id:media_servers:id:CASCADE",
		"library_title_records:media_server_id:media_servers:id:CASCADE",
		"library_title_stays:media_server_id:media_servers:id:CASCADE",
		"media_server_exclusions:media_server_id:media_servers:id:CASCADE",
		"media_user_expiries:media_server_id:media_servers:id:CASCADE",
		"media_user_locks:media_server_id:media_servers:id:CASCADE",
		"media_user_password_resets:created_by_account_id:accounts:id:CASCADE",
		"media_user_password_resets:media_server_id:media_servers:id:CASCADE",
		"notification_channel_subscriptions:channel_id:notification_channels:id:CASCADE",
		"notification_event_recipients:account_id:accounts:id:CASCADE",
		"notification_event_recipients:event_id:notification_events:id:CASCADE",
		"notification_messages:channel_id:notification_channels:id:CASCADE",
		"notification_messages:recipient_account_id:accounts:id:CASCADE",
		"notification_outbox:channel_id:notification_channels:id:CASCADE",
		"notification_outbox:event_id:notification_events:id:CASCADE",
		"playback_notification_emissions:watch_id:watches:id:CASCADE",
		"problem_report_comments:author_id:accounts:id:SET NULL",
		"problem_report_comments:report_id:problem_reports:id:CASCADE",
		"problem_reports:reporter_id:accounts:id:CASCADE",
		"release_results:search_id:release_searches:id:CASCADE",
		"release_search_sites:search_id:release_searches:id:CASCADE",
		"release_searches:account_id:accounts:id:CASCADE",
		"request_profile_tags:profile_id:request_profiles:id:CASCADE",
		"request_seasons:request_id:requests:id:CASCADE",
		"requests:decided_by_account_id:accounts:id:RESTRICT",
		"requests:profile_id:request_profiles:id:RESTRICT",
		"requests:requester_account_id:accounts:id:RESTRICT",
		"role_permissions:role_id:roles:id:CASCADE",
		"role_request_quotas:role_id:roles:id:CASCADE",
		"title_availability_subscriptions:account_id:accounts:id:CASCADE",
		"title_subscription_kinds:account_id:title_availability_subscriptions:account_id:CASCADE",
		"title_subscription_kinds:provider:title_availability_subscriptions:provider:CASCADE",
		"title_subscription_kinds:provider_id:title_availability_subscriptions:provider_id:CASCADE",
		"trail_steps:request_id:requests:id:CASCADE",
		"watch_positions:watch_id:watches:id:CASCADE",
		"watch_segments:watch_id:watches:id:CASCADE",
		"watches:media_server_id:media_servers:id:CASCADE",
	}
}

func testUsernameMigration(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	t.Run("canonicalizes and restores display values", func(t *testing.T) {
		testUsernameMigrationRoundTrip(t, pool, driver)
	})
	t.Run("rejects PRECIS key collisions atomically", func(t *testing.T) {
		testUsernameMigrationCollision(t, pool, driver)
	})
	t.Run("rejects the shared invalid username set", func(t *testing.T) {
		testUsernameMigrationRejections(t, pool, driver)
	})
	t.Run("rolls data back when version recording fails", func(t *testing.T) {
		testUsernameMigrationVersionFailure(t, pool, driver)
	})
	if err := db.MigrateDownAll(context.Background(), pool, driver); err != nil {
		t.Fatalf("clean up username migration fixture: %v", err)
	}
}

func testUsernameMigrationRoundTrip(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	prepareUsernameMigration(t, pool, driver)
	legacy := map[string]string{
		mustID(t): "ＡLICE", mustID(t): "Σigma", mustID(t): "ςigma",
		mustID(t): "Straße", mustID(t): "STRASSE",
	}
	for id, username := range legacy {
		insertLegacyAccount(t, pool, driver, id, username)
	}
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("canonical username migration: %v", err)
	}
	assertCanonicalUsernameMigration(t, pool, driver, legacy)
	if err := db.MigrateDownTo(ctx, pool, driver, 2); err != nil {
		t.Fatalf("roll back username migration: %v", err)
	}
	for id, original := range legacy {
		if got := rawUsername(t, pool, id); got != original {
			t.Fatalf("restored username = %q, want %q", got, original)
		}
	}
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("re-apply canonical username migration: %v", err)
	}
	assertCanonicalUsernameMigration(t, pool, driver, legacy)
}

func assertCanonicalUsernameMigration(t *testing.T, pool *sql.DB, driver config.Driver, legacy map[string]string) {
	t.Helper()
	assertMigrationVersion(t, pool, newestMigration(t))
	assertUsernameMigrationVersions(t, pool, 3)
	for id, original := range legacy {
		want, err := core.UsernameKey(original)
		if err != nil {
			t.Fatalf("UsernameKey(%q): %v", original, err)
		}
		username, key := rawUsernameIdentity(t, pool, id)
		if username != want || key != want {
			t.Fatalf("migrated identity = (%q, %q), want (%q, %q)", username, key, want, want)
		}
	}
	assertUsernameMigrationBackups(t, pool, legacy)
	assertCanonicalUsernameConstraints(t, pool, driver, legacy)
}

func assertUsernameMigrationBackups(t *testing.T, pool *sql.DB, legacy map[string]string) {
	t.Helper()
	var count int
	if err := pool.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM account_username_migration_backup",
	).Scan(&count); err != nil || count != len(legacy) {
		t.Fatalf("username backup count = %d, %v; want %d", count, err, len(legacy))
	}
	for id, original := range legacy {
		var got string
		err := pool.QueryRowContext(context.Background(),
			"SELECT original_username FROM account_username_migration_backup WHERE account_id = $1", id,
		).Scan(&got)
		if err != nil || got != original {
			t.Fatalf("username backup = %q, %v; want %q", got, err, original)
		}
	}
}

func assertCanonicalUsernameConstraints(t *testing.T, pool *sql.DB, driver config.Driver, legacy map[string]string) {
	t.Helper()
	created := migrationCreatedAt(driver)
	for id, original := range legacy {
		key, err := core.UsernameKey(original)
		if err != nil {
			t.Fatalf("UsernameKey(%q): %v", original, err)
		}
		assertRawUsernameInsertFails(t, pool, mustID(t), "unique-display-"+id, key, created)
		assertRawUsernameInsertFails(t, pool, mustID(t), key, "unique-key-"+id, created)
		break
	}
	assertRawUsernameInsertFails(t, pool, mustID(t), "missing-key", nil, created)
}

func assertRawUsernameInsertFails(t *testing.T, pool *sql.DB, id, username string, key, created any) {
	t.Helper()
	_, err := pool.ExecContext(context.Background(),
		"INSERT INTO accounts (id, username, username_key, created_at) VALUES ($1, $2, $3, $4)",
		id, username, key, created,
	)
	if err == nil {
		t.Fatalf("raw username insert (%q, %v) bypassed canonical constraints", username, key)
	}
}

func testUsernameMigrationCollision(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	prepareUsernameMigration(t, pool, driver)
	firstID := mustID(t)
	secondID := mustID(t)
	insertLegacyAccount(t, pool, driver, firstID, "ＡLICE")
	insertLegacyAccount(t, pool, driver, secondID, "Alice")
	if err := db.Migrate(ctx, pool, driver); err == nil || !strings.Contains(err.Error(), "canonical username collision") {
		t.Fatalf("colliding username migration = %v, want clear collision error", err)
	}
	if first, second := rawUsername(t, pool, firstID), rawUsername(t, pool, secondID); first != "ＡLICE" || second != "Alice" {
		t.Fatalf("failed migration changed usernames to %q and %q", first, second)
	}
	assertMigrationVersion(t, pool, 3)
	assertUsernameMigrationUnchanged(t, pool, firstID)
	assertUsernameMigrationUnchanged(t, pool, secondID)
}

func testUsernameMigrationRejections(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	prepareUsernameMigration(t, pool, driver)
	invalid := [...]string{"ali²ce", "שalice", "alice smith", "-alice"}
	for _, username := range invalid {
		if _, err := pool.ExecContext(ctx, "DELETE FROM accounts"); err != nil {
			t.Fatalf("clear migration accounts: %v", err)
		}
		id := mustID(t)
		insertLegacyAccount(t, pool, driver, id, username)
		if err := db.Migrate(ctx, pool, driver); err == nil {
			t.Errorf("migration accepted invalid username %q", username)
		}
		assertMigrationVersion(t, pool, 3)
		assertUsernameMigrationUnchanged(t, pool, id)
		if got := rawUsername(t, pool, id); got != username {
			t.Errorf("failed migration changed username %q to %q", username, got)
		}
	}
}

func testUsernameMigrationVersionFailure(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	prepareUsernameMigration(t, pool, driver)
	id := mustID(t)
	insertLegacyAccount(t, pool, driver, id, "ÉLODIE")
	removeFailure := installVersionFailure(t, pool, driver)
	if err := db.Migrate(ctx, pool, driver); err == nil {
		t.Fatal("migration succeeded when version recording was forced to fail")
	}
	assertMigrationVersion(t, pool, 3)
	assertUsernameMigrationUnchanged(t, pool, id)
	if got := rawUsername(t, pool, id); got != "ÉLODIE" {
		t.Fatalf("failed migration changed username to %q", got)
	}
	removeFailure()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("migration after removing version failure: %v", err)
	}
	assertMigrationVersion(t, pool, newestMigration(t))
	if username, key := rawUsernameIdentity(t, pool, id); username != "élodie" || key != "élodie" {
		t.Fatalf("committed identity = (%q, %q), want (élodie, élodie)", username, key)
	}
}

func prepareUsernameMigration(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.MigrateDownTo(ctx, pool, driver, 2); err != nil {
		t.Fatalf("migrate down to version 2: %v", err)
	}
	if _, err := migrationProvider(t, pool, driver).UpTo(ctx, 3); err != nil {
		t.Fatalf("apply username expansion: %v", err)
	}
	if _, err := pool.ExecContext(ctx, "DELETE FROM accounts"); err != nil {
		t.Fatalf("clear migration accounts: %v", err)
	}
}

func migrationProvider(t *testing.T, pool *sql.DB, driver config.Driver) *goose.Provider {
	t.Helper()
	sub, err := fs.Sub(db.MigrationsFS(), "migrations/"+string(driver))
	if err != nil {
		t.Fatalf("migration filesystem: %v", err)
	}
	dialect := goose.DialectSQLite3
	if driver == config.DriverPostgres {
		dialect = goose.DialectPostgres
	}
	provider, err := goose.NewProvider(dialect, pool, sub)
	if err != nil {
		t.Fatalf("migration provider: %v", err)
	}
	return provider
}

func insertLegacyAccount(t *testing.T, pool *sql.DB, driver config.Driver, id, username string) {
	t.Helper()
	if _, err := pool.ExecContext(context.Background(),
		"INSERT INTO accounts (id, username, created_at) VALUES ($1, $2, $3)", id, username, migrationCreatedAt(driver),
	); err != nil {
		t.Fatalf("insert legacy account %q: %v", username, err)
	}
}

func migrationCreatedAt(driver config.Driver) any {
	createdAt := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	if driver == config.DriverSQLite {
		return createdAt.Format("2006-01-02T15:04:05.000000Z")
	}
	return createdAt
}

func rawUsername(t *testing.T, pool *sql.DB, id string) string {
	t.Helper()
	var username string
	if err := pool.QueryRowContext(context.Background(), "SELECT username FROM accounts WHERE id = $1", id).Scan(&username); err != nil {
		t.Fatalf("select raw username: %v", err)
	}
	return username
}

func rawUsernameIdentity(t *testing.T, pool *sql.DB, id string) (string, string) {
	t.Helper()
	var username, key string
	err := pool.QueryRowContext(context.Background(),
		"SELECT username, username_key FROM accounts WHERE id = $1", id,
	).Scan(&username, &key)
	if err != nil {
		t.Fatalf("select raw username identity: %v", err)
	}
	return username, key
}

// newestMigration is the number of the last file, so a new migration does not change this test.
func newestMigration(t *testing.T) int64 {
	t.Helper()
	files, err := filepath.Glob("migrations/sqlite/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("migrations: %d files, %v", len(files), err)
	}
	number, _, _ := strings.Cut(filepath.Base(slices.Max(files)), "_")
	newest, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return newest
}

func assertMigrationVersion(t *testing.T, pool *sql.DB, want int64) {
	t.Helper()
	var got int64
	err := pool.QueryRowContext(context.Background(),
		"SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = TRUE",
	).Scan(&got)
	if err != nil || got != want {
		t.Fatalf("migration version = %d, %v; want %d", got, err, want)
	}
}

func assertUsernameMigrationVersions(t *testing.T, pool *sql.DB, want int) {
	t.Helper()
	var got int
	err := pool.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM goose_db_version WHERE is_applied = TRUE AND version_id IN (3, 4, 5)",
	).Scan(&got)
	if err != nil || got != want {
		t.Fatalf("applied username migration versions = %d, %v; want %d", got, err, want)
	}
}

func assertUsernameMigrationUnchanged(t *testing.T, pool *sql.DB, id string) {
	t.Helper()
	var key sql.NullString
	if err := pool.QueryRowContext(context.Background(), "SELECT username_key FROM accounts WHERE id = $1", id).Scan(&key); err != nil {
		t.Fatalf("select username key: %v", err)
	}
	if key.Valid {
		t.Errorf("failed migration stored username key %q", key.String)
	}
	var backups int
	if err := pool.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM account_username_migration_backup").Scan(&backups); err != nil {
		t.Fatalf("count username backups: %v", err)
	}
	if backups != 0 {
		t.Errorf("failed migration stored %d username backups", backups)
	}
}

func installVersionFailure(t *testing.T, pool *sql.DB, driver config.Driver) func() {
	t.Helper()
	if driver == config.DriverSQLite {
		execTestSQL(t, pool, `CREATE TRIGGER fail_migration_version BEFORE INSERT ON goose_db_version
WHEN NEW.version_id = 4 BEGIN SELECT RAISE(FAIL, 'version insert failed'); END`)
		return func() { execTestSQL(t, pool, "DROP TRIGGER fail_migration_version") }
	}
	execTestSQL(t, pool, `CREATE FUNCTION fail_migration_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.version_id = 4 THEN RAISE EXCEPTION 'version insert failed'; END IF;
  RETURN NEW;
END $$`)
	execTestSQL(t, pool, `CREATE TRIGGER fail_migration_version BEFORE INSERT ON goose_db_version
FOR EACH ROW EXECUTE FUNCTION fail_migration_version()`)
	return func() {
		execTestSQL(t, pool, "DROP TRIGGER fail_migration_version ON goose_db_version")
		execTestSQL(t, pool, "DROP FUNCTION fail_migration_version()")
	}
}

func execTestSQL(t *testing.T, pool *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := pool.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("execute test SQL: %v", err)
	}
}

type sessionCleanupMetrics struct {
	failures atomic.Int64
}

func (m *sessionCleanupMetrics) IncSessionCleanupFailure() { m.failures.Add(1) }

func testPasswordHashUpdate(t *testing.T, store core.AccountStore, identities core.LocalIdentityStore) {
	t.Helper()
	id := mustID(t)
	account := core.Account{ID: id, Username: "rehash-" + id, PasswordHash: new("old"), CreatedAt: time.Now()}
	if err := store.CreateAccount(context.Background(), account); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if err := identities.UpdateAccountPasswordHash(context.Background(), id, "old", "new"); err != nil {
		t.Fatalf("UpdateAccountPasswordHash: %v", err)
	}
	got, err := store.GetAccount(context.Background(), id)
	if err != nil || got.PasswordHash == nil || *got.PasswordHash != "new" {
		t.Fatalf("GetAccount after update = %+v, %v", got, err)
	}
	// A slow sign-in verified "old" before someone changed the password. Its hash
	// upgrade must not bring the old password back.
	if err = identities.UpdateAccountPasswordHash(context.Background(), id, "old", "old-upgraded"); err != nil {
		t.Fatalf("late UpdateAccountPasswordHash: %v", err)
	}
	if got, err = store.GetAccount(context.Background(), id); err != nil || *got.PasswordHash != "new" {
		t.Fatalf("a late hash upgrade restored the old password: %+v, %v", got, err)
	}
}

func testPasswordHashLengthConstraint(t *testing.T, store core.AccountStore) {
	t.Helper()
	id := mustID(t)
	hash := strings.Repeat("x", core.MaxPasswordHashBytes+1)
	err := store.CreateAccount(context.Background(), core.Account{
		ID: id, Username: "long-hash-" + id, PasswordHash: &hash, CreatedAt: time.Now(),
	})
	if err == nil {
		t.Fatal("CreateAccount accepted oversized password hash")
	}
}

func testSessionStore(
	t *testing.T,
	pool *sql.DB,
	driver config.Driver,
	store scs.CtxStore,
	clock *testutil.FakeClock,
) {
	t.Helper()
	want := []byte("encoded-session")
	expiry := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	ctx := context.Background()
	if err := store.CommitCtx(ctx, "token-1", want, expiry); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	got, found, err := store.FindCtx(ctx, "token-1")
	if err != nil || !found || string(got) != string(want) {
		t.Fatalf("Find = %q, %v, %v; want %q, true, nil", got, found, err, want)
	}
	if err := store.DeleteCtx(ctx, "token-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, found, err := store.FindCtx(ctx, "token-1"); err != nil || found {
		t.Fatalf("Find after Delete = found %v, err %v", found, err)
	}
	testSessionExpiryPrecision(t, pool, driver, store)
	testLoadedSessionExpiry(t, store)
	testSessionExpiryBoundary(t, store, clock)
	testSessionContextCancellation(t, store)
	testSessionCleanup(t, pool, driver, clock)
}

func testSessionExpiryBoundary(t *testing.T, store scs.CtxStore, clock *testutil.FakeClock) {
	t.Helper()
	expiry := clock.Now().Add(time.Minute)
	if err := store.CommitCtx(context.Background(), "expiry-boundary", []byte("live"), expiry); err != nil {
		t.Fatalf("CommitCtx expiry boundary: %v", err)
	}
	clock.Advance(time.Minute - time.Microsecond)
	if _, found, err := store.FindCtx(context.Background(), "expiry-boundary"); err != nil || !found {
		t.Fatalf("FindCtx before expiry = found %v, err %v; want true, nil", found, err)
	}
	clock.Advance(time.Microsecond)
	if _, found, err := store.FindCtx(context.Background(), "expiry-boundary"); err != nil || found {
		t.Fatalf("FindCtx at expiry = found %v, err %v; want false, nil", found, err)
	}
}

func testStaleSessionCommits(t *testing.T, pool *sql.DB, store scs.CtxStore) {
	t.Helper()
	manager := testSessionManager(store)
	t.Run("logout deletion wins", func(t *testing.T) {
		testStaleCommitAfterLogout(t, pool, manager)
	})
	t.Run("login renewal wins", func(t *testing.T) {
		testStaleCommitAfterRenewal(t, pool, manager)
	})
}

func testSessionManager(store scs.Store) *scs.SessionManager {
	manager := scs.New()
	manager.Store = store
	manager.HashTokenInStore = true
	manager.Lifetime = time.Hour
	manager.IdleTimeout = time.Minute
	return manager
}

func testStaleCommitAfterLogout(t *testing.T, pool *sql.DB, manager *scs.SessionManager) {
	t.Helper()
	oldToken := seedSession(t, manager)
	stale := loadSessionContext(t, manager, oldToken)
	logout := loadSessionContext(t, manager, oldToken)
	if err := manager.Destroy(logout); err != nil {
		t.Fatalf("logout destroy: %v", err)
	}
	manager.Put(stale, "touch", true)
	if _, _, err := manager.Commit(stale); err != nil {
		t.Fatalf("stale commit after logout: %v", err)
	}
	assertStoredSession(t, pool, oldToken, false)
	assertSessionUnusable(t, manager, oldToken)
}

func testStaleCommitAfterRenewal(t *testing.T, pool *sql.DB, manager *scs.SessionManager) {
	t.Helper()
	oldToken := seedSession(t, manager)
	stale := loadSessionContext(t, manager, oldToken)
	renewal := loadSessionContext(t, manager, oldToken)
	if err := manager.RenewToken(renewal); err != nil {
		t.Fatalf("renew token: %v", err)
	}
	newToken, _, err := manager.Commit(renewal)
	if err != nil {
		t.Fatalf("commit renewed token: %v", err)
	}
	if _, _, err := manager.Commit(stale); err != nil {
		t.Fatalf("stale commit after renewal: %v", err)
	}
	assertStoredSession(t, pool, oldToken, false)
	assertStoredSession(t, pool, newToken, true)
	assertSessionUnusable(t, manager, oldToken)
}

func seedSession(t *testing.T, manager *scs.SessionManager) string {
	t.Helper()
	ctx, err := manager.Load(core.WithSessionLoadTracking(context.Background()), "")
	if err != nil {
		t.Fatalf("load new session: %v", err)
	}
	manager.Put(ctx, "account_id", "acct-1")
	token, _, err := manager.Commit(ctx)
	if err != nil {
		t.Fatalf("commit new session: %v", err)
	}
	return token
}

func loadSessionContext(t *testing.T, manager *scs.SessionManager, token string) context.Context {
	t.Helper()
	ctx, err := manager.Load(core.WithSessionLoadTracking(context.Background()), token)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	return ctx
}

func assertStoredSession(t *testing.T, pool *sql.DB, token string, want bool) {
	t.Helper()
	var count int
	if err := pool.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM sessions WHERE token = $1", storedSessionToken(token),
	).Scan(&count); err != nil {
		t.Fatalf("query hashed token: %v", err)
	}
	if got := count == 1; got != want {
		t.Fatalf("hashed token stored = %v, want %v", got, want)
	}
}

func storedSessionToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

func assertSessionUnusable(t *testing.T, manager *scs.SessionManager, token string) {
	t.Helper()
	ctx := loadSessionContext(t, manager, token)
	if accountID := manager.GetString(ctx, "account_id"); accountID != "" {
		t.Fatalf("deleted token restored account %q", accountID)
	}
}

func testSessionContextCancellation(t *testing.T, store scs.CtxStore) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	expiry := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := store.CommitCtx(ctx, "cancelled", []byte("x"), expiry); !errors.Is(err, context.Canceled) {
		t.Fatalf("CommitCtx(cancelled) = %v, want context.Canceled", err)
	}
	if _, _, err := store.FindCtx(ctx, "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("FindCtx(cancelled) = %v, want context.Canceled", err)
	}
	if err := store.DeleteCtx(ctx, "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("DeleteCtx(cancelled) = %v, want context.Canceled", err)
	}
}

func testSessionExpiryPrecision(t *testing.T, pool *sql.DB, driver config.Driver, store scs.CtxStore) {
	t.Helper()
	in := time.Date(2100, 1, 1, 0, 0, 0, 123456789, time.FixedZone("plus2", 2*60*60))
	if err := store.CommitCtx(context.Background(), "precision", []byte("x"), in); err != nil {
		t.Fatalf("CommitCtx precision: %v", err)
	}
	want := core.NormalizeTime(in)
	if driver == config.DriverSQLite {
		var got int64
		if err := pool.QueryRowContext(context.Background(), "SELECT expiry FROM sessions WHERE token = $1", "precision").Scan(&got); err != nil {
			t.Fatalf("query sqlite expiry: %v", err)
		}
		if got != want.UnixMicro() {
			t.Errorf("sqlite expiry = %d, want %d", got, want.UnixMicro())
		}
		return
	}
	var got time.Time
	if err := pool.QueryRowContext(context.Background(), "SELECT expiry FROM sessions WHERE token = $1", "precision").Scan(&got); err != nil {
		t.Fatalf("query postgres expiry: %v", err)
	}
	if !core.NormalizeTime(got).Equal(want) {
		t.Errorf("postgres expiry = %v, want %v", got, want)
	}
}

// The request reads the expiry, and writes the session only when it has to move.
func testLoadedSessionExpiry(t *testing.T, store scs.CtxStore) {
	t.Helper()
	ctx := core.WithSessionLoadTracking(context.Background())
	if _, found, err := store.FindCtx(ctx, "nobody"); err != nil || found {
		t.Fatalf("FindCtx(nobody) = %v, %v", found, err)
	}
	if expiry, known := core.LoadedSessionExpiry(ctx); known {
		t.Errorf("expiry without a session = %s, want none", expiry)
	}
	want := time.Date(2100, 1, 1, 0, 0, 0, 123456000, time.UTC)
	if err := store.CommitCtx(ctx, "loaded-expiry", []byte("x"), want); err != nil {
		t.Fatalf("CommitCtx: %v", err)
	}
	if _, found, err := store.FindCtx(ctx, "loaded-expiry"); err != nil || !found {
		t.Fatalf("FindCtx = %v, %v", found, err)
	}
	if got, known := core.LoadedSessionExpiry(ctx); !known || !got.Equal(want) {
		t.Errorf("loaded expiry = %s, %v, want %s", got, known, want)
	}
}

func testSessionCleanup(t *testing.T, pool *sql.DB, driver config.Driver, clock *testutil.FakeClock) {
	t.Helper()
	metrics := &sessionCleanupMetrics{}
	logger := slog.New(slog.DiscardHandler)
	store, err := db.NewSessionStore(pool, driver, metrics, logger, clock)
	if err != nil {
		t.Fatalf("NewSessionStore cleanup: %v", err)
	}
	past := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for cycle := range 4 {
		for index := range sessionCleanupCommitCount {
			token := fmt.Sprintf("expired-cleanup-%d-%03d", cycle, index)
			if err := store.Commit(token, []byte("old"), past); err != nil {
				t.Fatalf("cycle %d commit %d: %v", cycle, index, err)
			}
		}
		if count := countExpiredSessions(t, pool); count != 0 {
			t.Fatalf("expired rows after cycle %d = %d, want 0", cycle, count)
		}
	}
	testSessionCleanupBoundary(t, pool, driver, clock)
	if driver == config.DriverSQLite {
		testSessionCleanupFailure(t, pool, past, clock)
	}
}

func testSessionCleanupBoundary(
	t *testing.T,
	pool *sql.DB,
	driver config.Driver,
	clock *testutil.FakeClock,
) {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	store, err := db.NewSessionStore(pool, driver, &sessionCleanupMetrics{}, logger, clock)
	if err != nil {
		t.Fatalf("NewSessionStore cleanup boundary: %v", err)
	}
	expiry := clock.Now()
	commitSessions(t, store, "exact-cleanup", sessionCleanupCommitCount, expiry)
	if got := countSessions(t, pool, "exact-cleanup-%"); got != sessionCleanupCommitCount {
		t.Fatalf("sessions at cleanup boundary = %d, want %d", got, sessionCleanupCommitCount)
	}
	clock.Advance(time.Microsecond)
	commitSessions(t, store, "cleanup-trigger", sessionCleanupCommitCount, expiry.Add(time.Hour))
	if got := countSessions(t, pool, "exact-cleanup-%"); got != 0 {
		t.Fatalf("sessions after cleanup boundary = %d, want 0", got)
	}
}

func commitSessions(t *testing.T, store scs.CtxStore, prefix string, count int, expiry time.Time) {
	t.Helper()
	for index := range count {
		token := fmt.Sprintf("%s-%03d", prefix, index)
		if err := store.Commit(token, []byte("data"), expiry); err != nil {
			t.Fatalf("Commit %s: %v", token, err)
		}
	}
}

func countSessions(t *testing.T, pool *sql.DB, pattern string) int {
	t.Helper()
	var count int
	if err := pool.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM sessions WHERE token LIKE $1", pattern,
	).Scan(&count); err != nil {
		t.Fatalf("count sessions %q: %v", pattern, err)
	}
	return count
}

func countExpiredSessions(t *testing.T, pool *sql.DB) int {
	t.Helper()
	var count int
	if err := pool.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM sessions WHERE token LIKE 'expired-cleanup-%' OR token LIKE 'cleanup-failure-%'",
	).Scan(&count); err != nil {
		t.Fatalf("count expired sessions: %v", err)
	}
	return count
}

func testSessionCleanupFailure(t *testing.T, pool *sql.DB, expiry time.Time, clock *testutil.FakeClock) {
	t.Helper()
	fixture := newCleanupFailureFixture(t, pool, expiry, clock)
	t.Run("backoff transitions", fixture.testBackoffTransitions)
	t.Run("bounded logging", fixture.testLogging)
	t.Run("recovery resets failure streak", fixture.testRecovery)
}

type cleanupFailureFixture struct {
	pool    *sql.DB
	expiry  time.Time
	clock   *testutil.FakeClock
	metrics *sessionCleanupMetrics
	logs    *strings.Builder
	store   scs.CtxStore
}

func newCleanupFailureFixture(
	t *testing.T, pool *sql.DB, expiry time.Time, clock *testutil.FakeClock,
) *cleanupFailureFixture {
	t.Helper()
	createCleanupFailureTrigger(t, pool, "fail_session_cleanup", "cleanup failed")
	t.Cleanup(func() { dropCleanupFailureTrigger(t, pool, "fail_session_cleanup") })
	metrics := &sessionCleanupMetrics{}
	var logs strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	store, err := db.NewSessionStore(pool, config.DriverSQLite, metrics, logger, clock)
	if err != nil {
		t.Fatalf("NewSessionStore failure case: %v", err)
	}
	commitSessions(t, store, "cleanup-failure", sessionCleanupCommitCount, expiry)
	return &cleanupFailureFixture{
		pool: pool, expiry: expiry, clock: clock,
		metrics: metrics, logs: &logs, store: store,
	}
}

func (f *cleanupFailureFixture) testBackoffTransitions(t *testing.T) {
	commitSessions(t, f.store, "cleanup-failure-backoff", sessionCleanupCommitCount*4, f.expiry)
	if got := f.metrics.failures.Load(); got != 1 {
		t.Fatalf("cleanup attempts during backoff = %d, want 1", got)
	}
	f.advanceCommitAndAssert(t, time.Second-time.Microsecond, "before-retry-one", 1)
	f.advanceCommitAndAssert(t, time.Microsecond, "retry-one", 2)
	f.advanceCommitAndAssert(t, 2*time.Second-time.Microsecond, "before-retry-two", 2)
	f.advanceCommitAndAssert(t, time.Microsecond, "retry-two", 3)
}

func (f *cleanupFailureFixture) advanceCommitAndAssert(t *testing.T, advance time.Duration, token string, want int64) {
	t.Helper()
	f.clock.Advance(advance)
	if err := f.store.Commit("cleanup-failure-"+token, []byte("active"), f.expiry); err != nil {
		t.Fatalf("Commit %s: %v", token, err)
	}
	if got := f.metrics.failures.Load(); got != want {
		t.Fatalf("cleanup attempts after %s = %d, want %d", token, got, want)
	}
}

func (f *cleanupFailureFixture) testLogging(t *testing.T) {
	if got := strings.Count(f.logs.String(), `"msg":"session cleanup failed"`); got != 1 {
		t.Fatalf("cleanup failure log count = %d, want 1: %s", got, f.logs.String())
	}
	if !strings.Contains(f.logs.String(), "cleanup expired sessions") || !strings.Contains(f.logs.String(), "cleanup failed") {
		t.Fatalf("cleanup failure log omitted wrapped cause: %s", f.logs.String())
	}
	if strings.Contains(f.logs.String(), "cleanup-failure-") {
		t.Fatalf("cleanup failure log leaked session data: %s", f.logs.String())
	}
}

func (f *cleanupFailureFixture) testRecovery(t *testing.T) {
	dropCleanupFailureTrigger(t, f.pool, "fail_session_cleanup")
	beforeRecovery := countExpiredSessions(t, f.pool)
	f.clock.Advance(4 * time.Second)
	if err := f.store.Commit("cleanup-failure-retry", []byte("old"), f.expiry); err != nil {
		t.Fatalf("commit retry trigger: %v", err)
	}
	if count := countExpiredSessions(t, f.pool); count >= beforeRecovery {
		t.Fatalf("expired rows after retained retry = %d, want less than %d", count, beforeRecovery)
	}
	createCleanupFailureTrigger(t, f.pool, "fail_session_cleanup_again", "cleanup failed again")
	commitSessions(t, f.store, "cleanup-failure-again", sessionCleanupCommitCount, f.expiry)
	if got := strings.Count(f.logs.String(), `"msg":"session cleanup failed"`); got != 2 {
		t.Fatalf("cleanup failure log count after reset = %d, want 2: %s", got, f.logs.String())
	}
	dropCleanupFailureTrigger(t, f.pool, "fail_session_cleanup_again")
}

func createCleanupFailureTrigger(t *testing.T, pool *sql.DB, name, message string) {
	t.Helper()
	query := fmt.Sprintf(`CREATE TRIGGER %s BEFORE DELETE ON sessions
BEGIN SELECT RAISE(FAIL, '%s'); END`, name, message)
	if _, err := pool.ExecContext(context.Background(), query); err != nil {
		t.Fatalf("create cleanup failure trigger: %v", err)
	}
}

func dropCleanupFailureTrigger(t *testing.T, pool *sql.DB, name string) {
	t.Helper()
	if _, err := pool.ExecContext(context.Background(), "DROP TRIGGER IF EXISTS "+name); err != nil {
		t.Fatalf("drop cleanup failure trigger: %v", err)
	}
}

const sessionCleanupCommitCount = 64

func mustID(t *testing.T) string {
	t.Helper()
	id, err := core.NewID()
	if err != nil {
		t.Fatalf("NewID: %v", err)
	}
	return id
}

func testCreateGet(t *testing.T, store core.AccountStore) {
	t.Helper()
	ctx := context.Background()
	want := core.Account{
		ID:           mustID(t),
		Username:     "alice-" + mustID(t),
		PasswordHash: new("$argon2id$test"),
		Disabled:     true,
		CreatedAt:    time.Date(2026, 9, 22, 10, 30, 0, 123456000, time.UTC),
	}
	if err := store.CreateAccount(ctx, want); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	got, err := store.GetAccount(ctx, want.ID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	assertAccount(t, got, want)

	got, err = store.GetAccountByUsername(ctx, want.Username)
	if err != nil {
		t.Fatalf("GetAccountByUsername: %v", err)
	}
	assertAccount(t, got, want)
}

func testDuplicateID(t *testing.T, store core.AccountStore) {
	t.Helper()
	ctx := context.Background()
	id := mustID(t)
	first := core.Account{ID: id, Username: "first-" + id, CreatedAt: time.Now()}
	if err := store.CreateAccount(ctx, first); err != nil {
		t.Fatalf("first CreateAccount: %v", err)
	}
	dup := core.Account{ID: id, Username: "second-" + id, CreatedAt: time.Now()}
	if err := store.CreateAccount(ctx, dup); !errors.Is(err, core.ErrAlreadyExists) {
		t.Fatalf("duplicate id CreateAccount = %v, want ErrAlreadyExists", err)
	}
	// The original row is untouched.
	got, err := store.GetAccount(ctx, id)
	if err != nil || got.Username != first.Username {
		t.Fatalf("GetAccount after duplicate = %+v, %v; want username %q", got, err, first.Username)
	}
}

func testDuplicateUsername(t *testing.T, store core.AccountStore) {
	t.Helper()
	ctx := context.Background()
	suffix := mustID(t)
	username := "shared-" + suffix
	if err := store.CreateAccount(ctx, core.Account{ID: mustID(t), Username: "ＳHARED-" + suffix, CreatedAt: time.Now()}); err != nil {
		t.Fatalf("first CreateAccount: %v", err)
	}
	err := store.CreateAccount(ctx, core.Account{ID: mustID(t), Username: username, CreatedAt: time.Now()})
	if !errors.Is(err, core.ErrAlreadyExists) {
		t.Fatalf("duplicate username CreateAccount = %v, want ErrAlreadyExists", err)
	}
}

func testPRECISUsernameIdentity(t *testing.T, store core.AccountStore) {
	t.Helper()
	ctx := context.Background()
	usernames := []string{"Σigma-user", "ςigma-user", "Straße-user", "STRASSE-user"}
	for _, username := range usernames {
		account := core.Account{ID: mustID(t), Username: username, CreatedAt: time.Now()}
		if err := store.CreateAccount(ctx, account); err != nil {
			t.Fatalf("CreateAccount(%q): %v", username, err)
		}
		key, err := core.UsernameKey(username)
		if err != nil {
			t.Fatalf("UsernameKey(%q): %v", username, err)
		}
		got, err := store.GetAccountByUsername(ctx, username)
		if err != nil || got.Username != key {
			t.Fatalf("GetAccountByUsername(%q) = %+v, %v; want display %q", username, got, err, key)
		}
	}
}

func testRawUsernameConstraints(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	created := migrationCreatedAt(driver)
	baseID := mustID(t)
	_, err := pool.ExecContext(ctx,
		"INSERT INTO accounts (id, username, username_key, created_at) VALUES ($1, $2, $3, $4)",
		baseID, "Élodie-raw", "élodie-raw", created,
	)
	if err != nil {
		t.Fatalf("raw non-ASCII insert: %v", err)
	}
	tests := []struct{ username, key string }{
		{username: "Different-display", key: "élodie-raw"},
		{username: "Élodie-raw", key: "different-key"},
	}
	for _, testCase := range tests {
		_, err := pool.ExecContext(ctx,
			"INSERT INTO accounts (id, username, username_key, created_at) VALUES ($1, $2, $3, $4)",
			mustID(t), testCase.username, testCase.key, created,
		)
		if err == nil {
			t.Errorf("raw insert (%q, %q) bypassed exact UNIQUE constraint", testCase.username, testCase.key)
		}
	}
}

func testNotFound(t *testing.T, store core.AccountStore) {
	t.Helper()
	ctx := context.Background()
	if _, err := store.GetAccount(ctx, mustID(t)); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("GetAccount(missing) = %v, want ErrNotFound", err)
	}
	if _, err := store.GetAccountByUsername(ctx, "nobody-"+mustID(t)); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("GetAccountByUsername(missing) = %v, want ErrNotFound", err)
	}
}

// testTimestampNormalization proves ADR 0004 item 5 on this engine: a
// non-UTC, nanosecond-precision input reads back as the same instant in UTC at
// microsecond precision, so a value written on either engine compares Equal.
func testTimestampNormalization(t *testing.T, store core.AccountStore) {
	t.Helper()
	ctx := context.Background()
	loc := time.FixedZone("minus7", -7*60*60)
	in := time.Date(2026, 1, 2, 3, 4, 5, 987654321, loc)
	a := core.Account{ID: mustID(t), Username: "tz-" + mustID(t), CreatedAt: in}
	if err := store.CreateAccount(ctx, a); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	got, err := store.GetAccount(ctx, a.ID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	want := core.NormalizeTime(in)
	if !got.CreatedAt.Equal(want) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, want)
	}
	if got.CreatedAt.Location() != time.UTC {
		t.Errorf("CreatedAt location = %v, want UTC", got.CreatedAt.Location())
	}
	if got.CreatedAt.Nanosecond() != 987654000 {
		t.Errorf("CreatedAt nanos = %d, want 987654000 (microsecond truncation)", got.CreatedAt.Nanosecond())
	}
}

func assertAccount(t *testing.T, got, want core.Account) {
	t.Helper()
	if got.ID != want.ID || got.Username != want.Username || got.Disabled != want.Disabled {
		t.Errorf("account = %+v, want id %q username %q", got, want.ID, want.Username)
	}
	if !equalStringPointers(got.PasswordHash, want.PasswordHash) {
		t.Errorf("PasswordHash = %v, want %v", got.PasswordHash, want.PasswordHash)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, want.CreatedAt)
	}
}

func equalStringPointers(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
