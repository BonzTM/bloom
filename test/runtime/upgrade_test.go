//go:build runtime

package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/records"
)

// upgradeChecks run one after the other on the same installation (spec 0002, AC-1).
var upgradeChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *site, *upgrade)
}{
	{"filled", checkFilled},
	{"records-after-migration", checkMigratedRecords},
	{"records-after-start", checkRunningRecords},
	{"sessions-and-permissions", checkAccounts},
	{"stored-signup", checkStoredSignup},
	{"routes", checkRoutes},
	{"pages", checkPages},
}

// upgrade is one installation of the older version on its way to the newer one.
type upgrade struct {
	old    oldInstallation
	before records.Snapshot
	people []*signedIn
	routes *routeProbe
}

func TestUpgrade(t *testing.T) {
	if *older == "" {
		return // TestWorkers is the one that runs.
	}
	ctx := limited(t, 10*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, *older)
			state := &upgrade{}
			s.fill(ctx, t, state)
			if err := records.WaitUnused(ctx, s.database.Driver, s.database.DSN); err != nil {
				t.Fatal(err)
			}
			state.before = s.snapshot(ctx, t)
			for _, check := range upgradeChecks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s, state)
				})
			}
			s.runWorkers(ctx, t)
			t.Run("stored-end-date", func(t *testing.T) {
				t.Parallel()
				t.Cleanup(func() { record(t, s.evidence) })
				checkStoredEndDate(ctx, t, s, state)
			})
		})
	}
}

func (s *site) snapshot(ctx context.Context, t *testing.T) records.Snapshot {
	t.Helper()
	snapshot, err := records.Read(ctx, s.database.Driver, s.database.DSN)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

// emptyTables have no record in the older installation, each for its reason.
var emptyTables = map[string]string{
	"account_identities":                "needs a single sign-on provider",
	"account_media_match_blocks":        "only for a link that single sign-on or a media-server sign-in made",
	"account_username_migration_backup": "only for usernames from before migration 00004",
	"import_uploads":                    "has an uploaded file only while an import reads it",
	"media_user_locks":                  "has a lock only while a change runs",
}

// checkFilled: a comparison of empty tables proves nothing.
func checkFilled(_ context.Context, t *testing.T, _ *site, state *upgrade) {
	t.Helper()
	for name, table := range state.before {
		_, expected := emptyTables[name]
		if empty := len(table.Rows) == 0; empty != expected {
			t.Errorf("table %s has %d records, expected empty: %t", name, len(table.Rows), expected)
		}
	}
}

// migrationChanges are the differences that the migrations after b0d19a3 make.
var migrationChanges = []records.Expected{
	{Table: "goose_db_version", What: records.NewRow, Reason: "one row for each new migration"},
}

// checkMigratedRecords: the migrations of the newer version keep every record.
func checkMigratedRecords(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	if err := s.bloom.Migrate(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	s.compare(ctx, t, "after-migration", state.before, migrationChanges)
}

// workerChanges are the differences that the workers of the newer version make
// in their first seconds on the older installation.
var workerChanges = []records.Expected{
	{
		Table: "requests", What: records.Changed, Reason: "the approved request that was not sent is sent now",
		Columns: []string{
			"status", "updated_at", "last_availability_check_at", "download_manager_id", "download_manager_item_id",
			"dispatch_quality_profile", "dispatch_root_folder", "dispatch_tags",
		},
		Only: func(before, after records.Row) bool {
			return text(before["status"]) == "approved" && text(before["dispatch_lease_token"]) == "" && text(after["status"]) == "processing"
		},
	},
	{
		Table: "requests", What: records.Changed, Reason: "a sent request is checked for its arrival again",
		Columns: []string{"last_availability_check_at"},
		Only:    func(before, _ records.Row) bool { return text(before["status"]) == "processing" },
	},
	{Table: "notification_events", What: records.NewRow, Reason: "the sent request makes an event", Only: func(_, after records.Row) bool {
		return text(after["event_type"]) == "dispatched"
	}},
	{Table: "notification_event_recipients", What: records.NewRow, Reason: "the person who asked follows that event"},
	{
		Table: "notification_events", What: records.Changed, Reason: "an event from before the stop goes to the channels",
		Columns: []string{"fanned_at"}, Only: func(before, _ records.Row) bool { return before["fanned_at"] == "NULL" },
	},
	{Table: "notification_outbox", What: records.NewRow, Reason: "that event becomes a message", Only: func(_, after records.Row) bool {
		return text(after["event_type"]) == "created"
	}},
	{
		Table: "notification_outbox", What: records.Changed, Reason: "a message that waited is sent",
		Columns: []string{"status", "attempts", "sent_at", "next_attempt_at", "updated_at", "lease_token", "lease_expires_at"},
		Only: func(before, after records.Row) bool {
			return text(before["status"]) != "sent" && text(after["status"]) == "sent"
		},
	},
	{
		Table: "notification_channels", What: records.Changed, Reason: "the channel has sent that message",
		Columns: []string{"updated_at"}, Only: func(_, after records.Row) bool { return number(after["consecutive_failures"]) == 0 },
	},
	{
		Table: "invite_provisioning_failures", What: records.Changed, Reason: "the unfinished signup is tried again, and the media server still refuses",
		Columns: []string{"attempts", "next_attempt_at", "updated_at", "last_error"},
		Only:    func(before, after records.Row) bool { return number(after["attempts"]) > number(before["attempts"]) },
	},
	{
		Table: "watches", What: records.Changed, Reason: "the running watch goes on",
		Columns: []string{"active_seconds", "last_seen_at", "updated_at"},
		Only: func(before, after records.Row) bool {
			return after["ended_at"] == "NULL" && number(after["active_seconds"]) > number(before["active_seconds"])
		},
	},
}

// text and number read a literal: SQLite writes 1 where PostgreSQL writes '1'.
func text(literal string) string { return strings.Trim(literal, "'") }

func number(literal string) int {
	value, err := strconv.Atoi(text(literal))
	if err != nil {
		return -1
	}
	return value
}

// checkRunningRecords: the newer version starts, its workers go on, and they
// change only what their work is.
func checkRunningRecords(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	s.repeatSync = false // Only the older version needs it.
	time.Sleep(10 * time.Second)
	s.compare(ctx, t, "after-start", state.before, append(migrationChanges, workerChanges...))
}

// compare keeps every difference as evidence and fails for each one without a reason.
func (s *site) compare(ctx context.Context, t *testing.T, name string, before records.Snapshot, expected []records.Expected) {
	t.Helper()
	found := records.Compare(before, s.snapshot(ctx, t))
	lines := make([]string, 0, len(found))
	for _, difference := range found {
		lines = append(lines, difference.String())
	}
	if err := os.WriteFile(filepath.Join(s.evidence, name+"-differences.txt"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, difference := range records.Unexpected(found, expected) {
		t.Errorf("unexpected: %s", difference)
	}
}
