//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
)

// checkBackupOfOlder: after a step back, somebody makes a backup with the older version. That
// can be too old to know the table that a backup leaves out, and then the file has it. The
// newer version restores the file without these rows.
func checkBackupOfOlder(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	if !olderHas(t, "/backup") {
		t.Log("the older version makes no backup")
		return
	}
	sealed := map[string]string{"sqlite": `X'0102'`, "postgres": `'\x0102'::bytea`}[s.database.Driver]
	left, err := records.Exec(ctx, s.database.Driver, s.database.DSN, `INSERT INTO indexer_site_sessions (site_id, connection, sealed, began_at)
		SELECT site_id, 1, `+sealed+`, '2026-03-04T05:06:07.000000Z' FROM indexer_site_definitions
		WHERE site_id NOT IN (SELECT site_id FROM indexer_site_sessions)`)
	if err != nil || left == 0 {
		t.Fatalf("%d sessions are left from the newer version, %v", left, err)
	}
	file := s.backupFile(ctx, t, *older)
	found, err := records.ReadBackup(bytes.NewReader(file), func(string, records.Row) {})
	if err != nil {
		t.Fatal(err)
	}
	want := left
	if state.knowsSessions {
		want = 0
	}
	if got := found.Digests[unsavedTable].Records; got != want {
		t.Errorf("the file of the older version has %d sessions, want %d", got, want)
	}
	database, err := harness.NewDatabase(ctx, "sqlite", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	bloom, err := s.bloom.Beside(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	target{database: database, bloom: bloom}.restore(ctx, t, *binary, file)
	restored, err := records.Digests(ctx, database.Driver, database.DSN, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sessions, sites := restored[unsavedTable].Records, restored["indexer_sites"]; sessions != 0 || sites != found.Digests["indexer_sites"] || sites.Records == 0 {
		t.Errorf("after the restore there are %d sessions and the sites %s, want 0 and %s", sessions, fmt.Sprint(sites), fmt.Sprint(found.Digests["indexer_sites"]))
	}
	if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "DELETE FROM indexer_site_sessions WHERE sealed = "+sealed); err != nil {
		t.Fatal(err)
	}
}
