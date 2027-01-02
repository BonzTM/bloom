//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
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
	{"pages", checkOlderPages},
	{"sessions-and-permissions", checkAccounts},
	{"stored-signup", checkStoredSignup},
	{"connections", checkStoredConnections},
	{"stored-session", checkStoredSession},
	{"stored-refusal", checkStoredRefusal},
	{"modules-off", checkModulesOff},
	{"trail", checkOlderTrail},
	{"routes", checkRoutes},
}

// upgrade is one installation of the older version on its way to the newer one.
type upgrade struct {
	old       oldInstallation
	before    records.Snapshot
	people    []*signedIn
	everybody map[string]identity
	routes    *routeProbe
	pages     []*page
	// withPages loads the pages of the older version before it stops.
	withPages bool
}

// oneDay is longer than the time between the pages of the older version and the same pages
// of the newer one. The statistics list the last 30 days, so a midnight takes one away.
const oneDay = 5 * time.Minute

func TestUpgrade(t *testing.T) {
	if *older == "" {
		return // TestWorkers is the one that runs.
	}
	t.Parallel() // The upgrade and the step back have their own installations.
	ctx := expect(t, (len(upgradeChecks)+len(workers)+1)*len(strings.Split(*engines, ",")), 10*time.Minute+oneDay)
	if err := harness.WaitPastMidnight(ctx, oneDay); err != nil {
		t.Fatal(err)
	}
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, engine, *older)
			s.comeFromBackup(ctx, t)
			state := &upgrade{withPages: true}
			s.fill(ctx, t, state, time.Minute)
			state.before = s.stoppedSnapshot(ctx, t)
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

// comeFromBackup moves the installation to a new database with the backup and the
// restore of its own version, as after the loss of a disk. People then go on to use it.
// A version without the restore stays where it is.
func (s *site) comeFromBackup(ctx context.Context, t *testing.T) {
	t.Helper()
	if _, exists := s.snapshot(ctx, t)["restores"]; !exists {
		return
	}
	// A first sync that has ended is not repeated after the start, where it would be in the
	// way of the next one. Bloom refuses the request when the first one runs already.
	path := "/media-servers/" + s.serverID + "/catalog/sync"
	if status, _, err := s.api.Send(ctx, http.MethodPost, path, nil); err != nil || status != http.StatusAccepted && status != http.StatusConflict {
		t.Fatalf("the first sync: %d, %v", status, err)
	}
	s.waitSyncEnd(ctx, t)
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	file := s.backupFile(ctx, t, s.binary)
	restored, err := harness.NewDatabase(ctx, s.database.Driver, databaseFolder(t), *memory != "")
	t.Cleanup(func() { closeIt(t, restored.Close) })
	if err != nil {
		t.Fatal(err)
	}
	s.database = restored
	s.bloom.MoveTo(restored)
	target{database: restored, bloom: s.bloom}.restore(ctx, t, s.binary, file)
	if err := s.bloom.Start(ctx, s.binary); err != nil {
		t.Fatal(err)
	}
}

// stoppedSnapshot is for a moment when Bloom does not run.
func (s *site) stoppedSnapshot(ctx context.Context, t *testing.T) records.Snapshot {
	t.Helper()
	if err := records.WaitUnused(ctx, s.database.Driver, s.database.DSN); err != nil {
		t.Fatal(err)
	}
	return s.snapshot(ctx, t)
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
	"account_username_migration_backup": "only migration 00004 writes it, for usernames of a version before that",
	"backup_files":                      "only an installation with a directory for backups writes it, as in TestRollback",
	"backup_schedule":                   "the same",
}

// whyEmpty also knows what an older version has a table for, and no way to fill it.
func whyEmpty(t *testing.T) map[string]string {
	t.Helper()
	tables := maps.Clone(emptyTables)
	if !olderHas(t, uploadPath) {
		const reason = "a version without the routes for definitions gets none, because no check calls the public source"
		tables["definition_sets"], tables["definitions"] = reason, reason
	}
	if !olderHas(t, "/downloaders/downloads") {
		tables["downloads"] = "a version without the route for downloads can store one, and nobody can ask for it"
	}
	if !olderSignsIn(t) {
		tables["indexer_site_logins"] = "only a site that refuses a name and a password writes it, and this version sends none"
	}
	return tables
}

// checkFilled: a comparison of empty tables proves nothing.
func checkFilled(_ context.Context, t *testing.T, _ *site, state *upgrade) {
	t.Helper()
	reasons := whyEmpty(t)
	for name, table := range state.before {
		_, expected := reasons[name]
		if empty := len(table.Rows) == 0; empty != expected {
			t.Errorf("table %s has %d records, expected empty: %t", name, len(table.Rows), expected)
		}
	}
	if unsentMessages(state.before) == 0 {
		t.Error("no message waits for its channel")
	}
}

// checkMigratedRecords: the migrations of the newer version keep every record.
func checkMigratedRecords(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	if err := s.bloom.Migrate(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	s.compare(ctx, t, "after-migration", state.before, func(records.Snapshot) []records.Expected { return migrationChanges(state.before) })
	if found := switchedOn(state.before, s.snapshot(ctx, t)); len(found) > 0 {
		t.Errorf("the migration gave old records a value in a new column: %q", found)
	}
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
	s.compare(ctx, t, "after-start", state.before, func(after records.Snapshot) []records.Expected {
		return slices.Concat(migrationChanges(state.before), importChanges, s.workerChanges(state.before, after, approvedUnsent))
	})
	s.eachMessageOnce(ctx, t)
	if !time.Now().Before(state.old.endsAt) {
		t.Error("this machine is too slow: the stored end dates passed before the records were compared")
	}
}

// eachMessageOnce: every request made one message at the channel, also those whose
// event or message waited while Bloom was stopped.
func (s *site) eachMessageOnce(ctx context.Context, t *testing.T) {
	t.Helper()
	for _, event := range s.snapshot(ctx, t)["notification_events"].Rows {
		if text(event["event_type"]) != "created" {
			continue
		}
		if found, err := s.messages(text(event["request_id"])); err != nil || len(found) != 1 {
			t.Errorf("the channel got %d messages (%v) for %s, want one", len(found), err, event["title"])
		}
	}
}

// compare keeps every difference as evidence. It fails for each one without a
// reason, and for a reason that did not happen as often as it must.
func (s *site) compare(ctx context.Context, t *testing.T, name string, before records.Snapshot, reasons func(after records.Snapshot) []records.Expected) {
	t.Helper()
	var after records.Snapshot
	s.wait(ctx, t, minutePass, "no worker is halfway and every message is sent", func(context.Context) error {
		if after = s.snapshot(ctx, t); s.bloom.Running() && (underWay(after) || unsentMessages(after) > 0) {
			return fmt.Errorf("%d messages wait", unsentMessages(after))
		}
		return nil
	})
	found, expected := records.Compare(before, after), reasons(after)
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
	for _, wrong := range records.WrongCounts(found, expected) {
		t.Errorf("missing or too many: %s", wrong)
	}
}
