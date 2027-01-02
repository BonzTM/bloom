//go:build runtime

package runtime_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// These limits are in OP-11, and the busy timeout of SQLite is 5 seconds.
const (
	maxBackupMemory = 128 << 20
	maxWriteWait    = 2 * time.Second
)

// largestValue is what one column can hold: a part of an upload. Both databases refuse
// a longer one. Everything else comes from an answer, a request or a line of a file with
// at most this size.
const largestValue = 1 << 20

// A writer adds one record with the same number to both tables in each transaction. A
// backup reads the first one at its begin and the other one near its end.
const (
	earlyTable = "account_username_migration_backup"
	lateTable  = "import_uploads"
	writerID   = "writer"
)

var backupChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *site)
}{
	{"backup-of-one-moment", checkBackup},
	{"backup-beside-bloom", checkLiveBackup},
}

// TestBackup proves OP-11 of spec 0006 on an installation with a record in every table.
func TestBackup(t *testing.T) {
	if *older == "" {
		return // TestWorkers is the one that runs.
	}
	// Not beside TestRestore: both fill two installations, and a runner of CI has few CPUs.
	ctx := expect(t, len(backupChecks)*len(strings.Split(*engines, ",")), 15*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, engine+"-backup", *older)
			s.fill(ctx, t, &upgrade{}, time.Hour)
			s.fillLaterTables(ctx, t)
			s.grow(ctx, t, *backupSize*1_000_000)
			for _, check := range backupChecks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

// laterRecords fill the tables that the older version does not have. A new table needs
// a line here, or the check says that it is empty. Workers can have filled some.
var laterRecords = []string{
	`INSERT INTO account_contacts (account_id, email, updated_at) SELECT id, 'reader@example.org', '2026-03-04T05:06:07.000089Z' FROM accounts LIMIT 1`,
	// Bloom leaves an alert of a kind that it does not know alone.
	`INSERT INTO alerts (id, kind, subject, name, reason, since, opened_at, quiet, counted_ms)
		SELECT '00000000-0000-4000-8000-0000000000dd', 'of_a_later_version', 'gone', 'Films', 'unreachable', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z', problem_reports, 1500 FROM notification_channels LIMIT 1`,
	`INSERT INTO alert_channels (alert_id, channel_id, message_id) SELECT '00000000-0000-4000-8000-0000000000dd', id, id FROM notification_channels LIMIT 1`,
	`INSERT INTO connection_health (kind, connection_id, checked_at) VALUES ('radarr', 'gone', '2026-03-04T05:06:07.100000Z')`,
	`INSERT INTO calendar_reader (id, left_out) VALUES (1, 2)`,
	`INSERT INTO calendar_titles (kind, provider, provider_id, title, attempted_at, read_at)
		VALUES ('movie', 'tmdb', '999999', 'Zoë', '2026-03-04T05:06:07.000089Z', '2026-03-04T05:06:07.000089Z')`,
	`INSERT INTO calendar_dates (kind, provider, provider_id, release_type, day) VALUES ('movie', 'tmdb', '999999', 'digital', '2026-03-04')`,
	`INSERT INTO definition_sets (id, address, version, sha256, published_at, added_at) VALUES ('00000000-0000-4000-8000-0000000000ee', '', 'v1',
		'0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z')`,
	`INSERT INTO definition_source (id, hosts, current_set_id, failures, failure) VALUES (1, 'files.test', '00000000-0000-4000-8000-0000000000ee', 2, 'the source cannot be reached')`,
	`INSERT INTO library_title_records (media_server_id, library_id, walked_at) SELECT id, 'gone', '2026-03-04T05:06:07.000000Z' FROM media_servers LIMIT 1`,
	`INSERT INTO library_title_stays (media_server_id, item_id, library_id, began_at, stock)
		SELECT id, 'gone', 'gone', '2026-03-04T05:06:07.000000Z', FALSE FROM media_servers LIMIT 1`,
	`INSERT INTO download_clients (id, kind, name, name_key, address, username, category, login_free_at, revision, created_at, updated_at)
		VALUES ('00000000-0000-4000-8000-0000000000ef', 'nzbget', 'Client "A"', 'client "a"', 'http://10.0.0.5:6789', 'Zoë', 'tv', '2026-03-04T05:06:07.000000Z', 3, '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z')`,
	`INSERT INTO downloads (id, account_id, client_id, client_kind, client_name, site_id, site_name, protocol, fingerprint, release_name, size, title, mark,
		phase, reason, next_try_at, claim_until, intent_at, job_state, look, looked_at, restores_seen, created_at, updated_at)
		SELECT '00000000-0000-4000-8000-0000000000f0', id, '00000000-0000-4000-8000-0000000000ef', 'nzbget', 'Client "A"', 'site', 'Site "A"', 'newznab', 'print', 'Zoë "1"', 9007199254740993,
		'{"name":"Zoë"}', 'bloom-aaaaaaaaaaaaaaaaaaaaaaaaaa', 'uncertain', 'interrupted', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000001Z', '', '{}',
		NULL, 2, '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z' FROM accounts LIMIT 1`,
	`INSERT INTO blocked_releases (id, fingerprint, hash_one, release_name, site_name, protocol, account_id, blocked_at)
		SELECT '00000000-0000-4000-8000-0000000000f1', 'print', 'ab', 'Zoë "1"', 'Site "A"', 'torznab', id, '2026-03-04T05:06:07.000001Z' FROM accounts LIMIT 1`,
	`INSERT INTO indexer_sites (id, protocol, name, name_key, address, searches_per_day, capabilities, revision, called_at, free_at, created_at, updated_at,
		connection, failures, failed_since, failure_reason, failure_host, wait_until, turned_off_at)
		VALUES ('00000000-0000-4000-8000-0000000000ee', 'newznab', 'Site "A"', 'site "a"', 'https://site.test/api', 5, '{"Modes":{},"Categories":[2000]}', 3,
		'2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z',
		4, 2, '2026-03-04T05:06:07.000000Z', 'host_not_allowed', 'files.test', '2026-03-04T05:07:07.000000Z', '2026-03-04T05:08:07.000000Z')`,
	`INSERT INTO indexer_site_logins (site_id, connection, refused_at) VALUES ('00000000-0000-4000-8000-0000000000ee', 4, '2026-03-04T05:06:07.000000Z')`,
	`INSERT INTO indexer_helper (singleton, id, address, changed_at) VALUES (1, '00000000-0000-4000-8000-0000000000f1', 'http://10.0.0.5:8191', '2026-03-04T05:06:07.000000Z')`,
	`INSERT INTO indexer_site_uses (id, site_id, kind, used_at) VALUES ('00000000-0000-4000-8000-0000000000ef', '00000000-0000-4000-8000-0000000000ee', 'search', '2026-03-04T05:06:07.000000Z')`,
	`INSERT INTO release_searches (id, account_id, query, created_at, ends_at)
		SELECT '00000000-0000-4000-8000-0000000000f0', id, '{"Kind":"text","Text":"Zoë"}', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:47.000000Z' FROM accounts LIMIT 1`,
	`INSERT INTO release_search_sites (search_id, position, site_id, site_name, state, reason, host, until_at, found, skipped)
		VALUES ('00000000-0000-4000-8000-0000000000f0', 0, '00000000-0000-4000-8000-0000000000ee', 'Site "A"', 'waits', 'limited', 'files.test', '2026-03-04T06:06:07.000000Z', 1, '{"no_link":2}')`,
	`INSERT INTO module_switches (name, is_on, change_number, changed_at) VALUES ('later', TRUE, 3, '2026-03-04T05:06:07.000000Z')`,
	`INSERT INTO notification_messages (id, channel_id, channel_kind, event_type, payload_json, status, next_attempt_at, created_at, updated_at)
		SELECT '00000000-0000-4000-8000-0000000000aa', id, kind, 'created', '{}', 'failed', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z'
		FROM notification_channels LIMIT 1`,
	`INSERT INTO problem_reports (id, reporter_id, media_kind, provider, provider_id, title, problem, body, created_at, updated_at)
		SELECT '00000000-0000-4000-8000-0000000000bb', id, 'movie', 'tmdb', '1', 'A "title"', 'audio', 'Line 1' || chr(10) || 'Zoë', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z'
		FROM accounts LIMIT 1`,
	`INSERT INTO problem_report_comments (id, report_id, body, created_at) SELECT '00000000-0000-4000-8000-0000000000cc', id, 'Seen', created_at FROM problem_reports LIMIT 1`,
	`INSERT INTO backup_schedule (id, series, handled_restores, lease_token, lease_expires_at, started_at, last_good_at, last_good_size, failure, failed_at, retry_at, leftovers, leftover_reason, confirmed)
		VALUES (1, '0123456789abcdef0123456789abcdef', 1, 'token', '2026-03-04T05:06:07.000000Z', '2026-03-04T04:06:07.000000Z', '2026-03-03T05:06:07.000000Z', 5000000000, 'directory_full', '2026-03-04T05:06:07.100000Z', '2026-03-04T06:06:07.100000Z', 2, 'directory_not_writable', TRUE)`,
	`INSERT INTO backup_files (name, number, state, size, checksum, created_at)
		VALUES ('bloom-backup-2026-03-03T050607Z-0123456789abcdef0123456789abcdef.zip', 5000000000, 'deleting', 5000000000, '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef', '2026-03-03T05:06:07.000000Z')`,
	`INSERT INTO restores (id, backup_created_at, restored_at) VALUES ('00000000-0000-4000-8000-0000000000dd', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.100000Z')`,
	`INSERT INTO trail_steps (id, request_id, step, occurred_at) SELECT '00000000-0000-4000-8000-0000000000dd', id, 'requested', created_at FROM requests LIMIT 1`,
	`INSERT INTO title_subscription_kinds (account_id, provider, provider_id, kind, created_at)
		SELECT account_id, provider, provider_id, 'series', created_at FROM title_availability_subscriptions LIMIT 1`,
}

// fillLaterTables runs the newer version once and then adds what its tables miss.
func (s *site) fillLaterTables(ctx context.Context, t *testing.T) {
	t.Helper()
	if err := errors.Join(s.bloom.Start(ctx, *binary), s.bloom.Stop()); err != nil {
		t.Fatal(err)
	}
	s.addLaterRecords(ctx, t)
}

func (s *site) addLaterRecords(ctx context.Context, t *testing.T) {
	t.Helper()
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	for _, statement := range laterRecords {
		if s.database.Driver == "sqlite" {
			statement = strings.NewReplacer("chr(", "char(").Replace(statement)
		}
		if _, err := pool.ExecContext(ctx, statement+" ON CONFLICT DO NOTHING"); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if _, err := pool.ExecContext(ctx, `INSERT INTO api_keys (id, account_id, name, key_hash, created_at)
		SELECT '00000000-0000-4000-8000-0000000000dd', id, 'Nightly', $1, '2026-03-04T05:06:07.000000Z' FROM accounts LIMIT 1 ON CONFLICT DO NOTHING`,
		make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(ctx, `UPDATE downloads SET sealed_ref = $1 WHERE id = '00000000-0000-4000-8000-0000000000f0'`, []byte{0, 1, 255}); err != nil {
		t.Fatal(err)
	}
	// The restore above is older than what the checks sent.
	if _, err := pool.ExecContext(ctx, `UPDATE downloads SET restores_seen = (SELECT COUNT(*) FROM restores)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(ctx, `INSERT INTO release_results (search_id, number, site_id, site_name, protocol, title, size, published_at, categories, seeders, peers, fingerprint, sealed, found_at)
		VALUES ('00000000-0000-4000-8000-0000000000f0', 0, '00000000-0000-4000-8000-0000000000ee', 'Site "A"', 'torznab', 'Zoë', 5000000000, '0001-01-01T00:00:00.000000Z', '[2000]', 3, NULL,
		$1, $2, '2026-03-04T05:06:07.000000Z') ON CONFLICT DO NOTHING`,
		[]byte("print"), []byte{0, 1, 255}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(ctx, `INSERT INTO definitions (set_id, site_id, format, content, problem)
		VALUES ('00000000-0000-4000-8000-0000000000ee', 'broken', 11, $1, 'line 1: "x"') ON CONFLICT DO NOTHING`, []byte{}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(ctx, `INSERT INTO indexer_site_definitions (site_id, definition_id, format, version, content, settings, secret_names, use_helper, turned_off_at, called_at, free_at)
		VALUES ('00000000-0000-4000-8000-0000000000ee', 'alpha', 11, 'v1', $1, '{"sort":"Größe"}', '["apikey"]', TRUE, '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z')
		ON CONFLICT DO NOTHING`, []byte("id: alpha")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(ctx, `INSERT INTO indexer_site_sessions (site_id, connection, sealed, began_at)
		VALUES ('00000000-0000-4000-8000-0000000000ee', 1, $1, '2026-03-04T05:06:07.000000Z') ON CONFLICT DO NOTHING`, []byte{0, 1, 255}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(ctx, `INSERT INTO indexer_site_passes (site_id, sealed, passed_at, ends_at)
		VALUES ('00000000-0000-4000-8000-0000000000ee', $1, '2026-03-04T05:06:07.000000Z', '2026-03-04T06:06:07.000000Z') ON CONFLICT DO NOTHING`, []byte{0, 1, 255}); err != nil {
		t.Fatal(err)
	}
	_, err := pool.ExecContext(ctx, `INSERT INTO account_email_confirmations (account_id, email, code_hash, expires_at, created_at)
		SELECT id, 'reader@example.org', $1, '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z' FROM accounts LIMIT 1 ON CONFLICT DO NOTHING`,
		make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
}

// checkNoneEmpty: a backup of an empty table proves nothing.
func checkNoneEmpty(t *testing.T, digests map[string]records.Digest) {
	t.Helper()
	for name, digest := range digests {
		if digest.Records == 0 {
			t.Errorf("table %s is empty; add a record to laterRecords", name)
		}
	}
}

func (s *site) open(t *testing.T) *sql.DB {
	t.Helper()
	driver := map[string]string{"sqlite": "sqlite", "postgres": "pgx"}[s.database.Driver]
	pool, err := sql.Open(driver, s.database.DSN)
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	return pool
}

// grow copies one watch and adds upload parts, half of the size each.
func (s *site) grow(ctx context.Context, t *testing.T, size int64) {
	t.Helper()
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	part := make([]byte, largestValue)
	_, err := pool.ExecContext(ctx, `INSERT INTO import_uploads (id, chunk_index, bytes, created_at) VALUES ('bulk', 0, $1, '2026-03-04T05:06:07.000000Z')`,
		make([]byte, largestValue+1))
	if err == nil {
		t.Fatal("the database takes a larger value, so this check does not have the largest one")
	}
	for index := range size / 2 / int64(len(part)) {
		if _, err := rand.Read(part); err != nil {
			t.Fatal(err)
		}
		_, err := pool.ExecContext(ctx, `INSERT INTO import_uploads (id, chunk_index, bytes, created_at) VALUES ('bulk', $1, $2, $3)`,
			index, part, time.Now().UTC().Format("2006-01-02T15:04:05.000000Z"))
		if err != nil {
			t.Fatal(err)
		}
	}
	snapshot := s.snapshot(ctx, t)["watches"]
	columns := make([]string, 0, len(snapshot.Columns))
	for _, column := range snapshot.Columns {
		if column == "id" {
			column = "'bulk-' || n || '-' || id"
		}
		columns = append(columns, column)
	}
	const copies = 10_000
	for first := int64(0); databaseSize(ctx, t, pool, s.database.Driver) < size; first += copies {
		statement := fmt.Sprintf(`WITH RECURSIVE numbers(n) AS (SELECT %d UNION ALL SELECT n + 1 FROM numbers WHERE n < %d)
			INSERT INTO watches (%s) SELECT %s FROM numbers
			CROSS JOIN (SELECT * FROM watches WHERE import_record_id IS NULL AND id NOT LIKE 'bulk-%%' ORDER BY id LIMIT 1) w`,
			first, first+copies-1, strings.Join(snapshot.Columns, ", "), strings.Join(columns, ", "))
		if _, err := pool.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	// The name of an item comes from a media server, in an answer of at most 1 MiB. As
	// JSON, this one is six times as long.
	if _, err := pool.ExecContext(ctx, "UPDATE watches SET item_name = $1 WHERE id NOT LIKE 'bulk-%'", strings.Repeat("\x01", largestValue)); err != nil {
		t.Fatal(err)
	}
}

func databaseSize(ctx context.Context, t *testing.T, pool *sql.DB, engine string) (size int64) {
	t.Helper()
	query := "SELECT pg_database_size(current_database())"
	if engine == "sqlite" {
		query = "SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()"
	}
	if err := pool.QueryRowContext(ctx, query).Scan(&size); err != nil {
		t.Fatal(err)
	}
	return size
}

// checkBackup compares every record with the database, while others write.
func checkBackup(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	size := databaseSize(ctx, t, pool, s.database.Driver)
	writing, stop := context.WithCancel(ctx)
	writer := &writer{begun: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- writer.run(writing, pool) }()
	select {
	case <-writer.begun:
	case err := <-done:
		t.Fatalf("write before the backup: %v", err)
	}
	file, peak, took := s.backup(ctx, t)
	stop()
	if err := <-done; err != nil {
		t.Fatalf("write during the backup: %v", err)
	}
	early, late, found := s.readBackup(t, file)
	undoLater(ctx, t, pool, len(early), writer.written)
	want, err := records.Digests(ctx, s.database.Driver, s.database.DSN, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkNoneEmpty(t, want)
	compareDigests(t, found, want)
	if !slices.Equal(early, late) || len(early) < 20 || len(early) >= writer.written {
		t.Errorf("one table has %d records of the writer and the other %d, of %d: not one moment during the writes", len(early), len(late), writer.written)
	}
	for index, number := range early {
		if number != index {
			t.Errorf("record %d of the writer is missing", index)
			break
		}
	}
	if writer.slowest > maxWriteWait {
		t.Errorf("a write waited %s", writer.slowest)
	}
	s.measure(t, "database %d MB, backup %d MB in %s, memory %d MiB, %d writes, %d of them in the backup, the slowest took %s",
		size/1_000_000, fileSize(t, file)/1_000_000, took.Round(time.Millisecond), peak>>20, writer.written, len(early), writer.slowest.Round(time.Millisecond))
}

// undoLater removes what the writer added after the moment of the backup, so that
// every table of the database must be equal to the backup.
func undoLater(ctx context.Context, t *testing.T, pool *sql.DB, first, written int) {
	t.Helper()
	for number := first; number < written; number++ {
		_, earlyErr := pool.ExecContext(ctx, "DELETE FROM "+earlyTable+" WHERE account_id = $1", writerID+strconv.Itoa(number))
		_, lateErr := pool.ExecContext(ctx, "DELETE FROM "+lateTable+" WHERE id = $1 AND chunk_index = $2", writerID, number)
		if err := errors.Join(earlyErr, lateErr); err != nil {
			t.Fatal(err)
		}
	}
}

// unsavedTable and unsavedPasses are those that no backup has: a session at a site, and what
// lets Bloom through its bot check, are credentials that Bloom soon has anew.
const (
	unsavedTable  = "indexer_site_sessions"
	unsavedPasses = "indexer_site_passes"
)

func compareDigests(t *testing.T, found, want map[string]records.Digest) {
	t.Helper()
	if _, saved := found[unsavedTable]; saved || want[unsavedTable].Records == 0 {
		t.Errorf("the sessions are in the backup: %t, of %d in the database", saved, want[unsavedTable].Records)
	}
	if _, saved := found[unsavedPasses]; saved || want[unsavedPasses].Records == 0 {
		t.Errorf("the passes are in the backup: %t, of %d in the database", saved, want[unsavedPasses].Records)
	}
	if len(found) != len(want)-2 {
		t.Errorf("%d tables in the backup, %d in the database", len(found), len(want))
	}
	for name, digest := range want {
		if name == unsavedTable || name == unsavedPasses {
			continue
		}
		if found[name] != digest {
			t.Errorf("table %s has %d records in the backup and %d in the database, or other values", name, found[name].Records, digest.Records)
		}
	}
}

type writer struct {
	begun   chan struct{} // Closed after the first 20 records.
	written int
	slowest time.Duration
}

func (w *writer) run(ctx context.Context, pool *sql.DB) error {
	for ctx.Err() == nil {
		begun := time.Now()
		if err := w.write(context.WithoutCancel(ctx), pool); err != nil {
			return err
		}
		w.slowest = max(w.slowest, time.Since(begun))
		if w.written++; w.written == 20 {
			close(w.begun)
		}
		time.Sleep(2 * time.Millisecond)
	}
	return nil
}

func (w *writer) write(ctx context.Context, pool *sql.DB) error {
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, earlyErr := tx.ExecContext(ctx, "INSERT INTO "+earlyTable+" VALUES ($1, $2)", writerID+strconv.Itoa(w.written), writerID)
	_, lateErr := tx.ExecContext(ctx, "INSERT INTO "+lateTable+" (id, chunk_index, bytes, created_at) VALUES ($1, $2, $3, $4)",
		writerID, w.written, []byte{1}, time.Now().UTC().Format("2006-01-02T15:04:05.000000Z"))
	if err := errors.Join(earlyErr, lateErr); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// backup runs the command and checks its memory and what it leaves behind.
func (s *site) backup(ctx context.Context, t *testing.T) (file string, peak int64, took time.Duration) {
	t.Helper()
	temporary := t.TempDir()
	file = filepath.Join(t.TempDir(), "backup.zip")
	begun := time.Now()
	peak, err := s.bloom.Backup(ctx, *binary, file, temporary)
	if err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(temporary); err != nil || len(left) > 0 {
		t.Errorf("the temporary folder has %v, %v", left, err)
	}
	if peak > maxBackupMemory {
		t.Errorf("the backup needed %d MiB of memory", peak>>20)
	}
	return file, peak, time.Since(begun)
}

// readBackup returns the numbers of the writer, and the sums of all tables. It fails for
// a secret that can be read. The name of the owner must be found in the same way.
func (s *site) readBackup(t *testing.T, name string) (early, late []int, found map[string]records.Digest) {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeIt(t, file.Close) }()
	secrets := []string{harness.SecretKey, harness.OwnerPassword, standin.JellyfinKey, standin.ManagerKey}
	control := false
	backup, err := records.ReadBackup(file, func(table string, row records.Row) {
		for column, value := range row {
			for _, secret := range secrets {
				if strings.Contains(value, secret) || strings.Contains(value, strings.ToUpper(hex.EncodeToString([]byte(secret)))) {
					t.Errorf("%s.%s has a secret that can be read", table, column)
				}
			}
			control = control || value == "tadmin"
		}
		if name, mine := strings.CutPrefix(row["account_id"], "t"+writerID); mine && table == earlyTable {
			early = append(early, numberOf(t, name))
		}
		if table == lateTable && row["id"] == "t"+writerID {
			late = append(late, numberOf(t, strings.TrimPrefix(row["chunk_index"], "n")))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !control {
		t.Error("the search for secrets did not find the name of the owner either")
	}
	if strings.Contains(fmt.Sprint(backup.Header), harness.SecretKey) || backup.Header.SecretKey == "" || backup.Header.Installation == "" {
		t.Errorf("the header has the secret key, or no ID: %+v", backup.Header)
	}
	slices.Sort(early)
	slices.Sort(late)
	return early, late, backup.Digests
}

func numberOf(t *testing.T, text string) int {
	t.Helper()
	number, err := strconv.Atoi(text)
	if err != nil {
		t.Fatal(err)
	}
	return number
}

// heldAfter is how much of a backup is out when it is held. It has a snapshot then, and most of
// the records are still to be read.
const heldAfter = 1 << 20

// heldFile takes the first part of a backup, and the rest only after free is closed.
type heldFile struct {
	file    *os.File // Not embedded, because io.Copy would then go around Write.
	written int
	held    chan struct{} // Closed when the first part is there.
	free    chan struct{}
}

func (f *heldFile) Write(data []byte) (int, error) {
	if before := f.written; before < heldAfter && before+len(data) >= heldAfter {
		close(f.held)
		<-f.free
	}
	f.written += len(data)
	return f.file.Write(data)
}

// checkLiveBackup uses Bloom through its API in the middle of a backup, which cannot go on
// until the writes have their answers. So none of them waits for the backup, and how fast the
// disk is does not matter.
func checkLiveBackup(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	const writes = 10
	usual := s.slowestWrite(ctx, t, "before", writes)
	name := filepath.Join(t.TempDir(), "backup.zip")
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	out := &heldFile{file: file, held: make(chan struct{}), free: make(chan struct{})}
	temporary, done := t.TempDir(), make(chan error, 1)
	go func() {
		_, backupErr := s.bloom.BackupTo(ctx, *binary, out, temporary)
		done <- errors.Join(backupErr, file.Close())
	}()
	goOn := sync.OnceValue(func() error {
		close(out.free)
		return <-done
	})
	defer goOn() //nolint:errcheck // Only a check that has failed already ends here.
	select {
	case <-out.held:
	case err = <-done:
		done <- err
		t.Fatalf("the backup ended before it could be held: %v", err)
	}
	during := s.slowestWrite(ctx, t, "during", writes)
	if err = goOn(); err != nil {
		t.Fatal(err)
	}
	s.readBackup(t, name)
	s.measure(t, "%d writes through the API in the middle of a backup, the slowest took %s. Before it: %s",
		writes, during.Round(time.Millisecond), usual.Round(time.Millisecond))
}

// slowestWrite makes a role and renames it, and returns the longest wait. Each write must succeed.
func (s *site) slowestWrite(ctx context.Context, t *testing.T, name string, writes int) (slowest time.Duration) {
	t.Helper()
	var role struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "role-"+name, http.MethodPost, "/roles", object{"name": name, "permissions": []string{"stats.read.own"}}, &role)
	for number := range writes {
		begun := time.Now()
		s.do(ctx, t, http.StatusOK, "renamed-role", http.MethodPut, "/roles/"+role.ID,
			object{"name": fmt.Sprintf("%s %d", name, number), "permissions": []string{"stats.read.own"}}, nil)
		slowest = max(slowest, time.Since(begun))
	}
	return slowest
}

func fileSize(t *testing.T, name string) int64 {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func (s *site) measure(t *testing.T, format string, values ...any) {
	t.Helper()
	line := s.database.Driver + ": " + fmt.Sprintf(format, values...) + "\n"
	fmt.Print("NOTE\t" + line)
	file, err := os.OpenFile(filepath.Join(s.evidence, "backup-measurements.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = file.WriteString(line)
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		t.Error(err)
	}
}
