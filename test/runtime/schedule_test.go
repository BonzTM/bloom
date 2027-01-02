//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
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

// scheduleChecks run one after the other on the same installation (spec 0006, OP-12).
var scheduleChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *scheduleSite)
}{
	{"two-processes", checkScheduleTwoProcesses},
	{"killed", checkScheduleKilled},
	{"page", checkSchedulePage},
}

// scheduleSite is an installation with a directory for backups and two processes.
type scheduleSite struct {
	*site

	directory string
	second    *harness.Bloom
}

// TestSchedule proves the daily backup with the built program. The 18 days of OP-12 are
// in internal/db, with a clock that moves.
func TestSchedule(t *testing.T) {
	if *older != "" || *manyTitles {
		return // TestUpgrade or TestCalendar is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(scheduleChecks)*len(strings.Split(*engines, ",")), 10*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			directory := t.TempDir()
			s := &scheduleSite{directory: directory}
			s.site = newSite(ctx, t, engine, engine+"-schedule", *binary, "BLOOM_BACKUP_DIR="+directory)
			second, err := s.bloom.Beside(ctx, s.database)
			if err != nil {
				t.Fatal(err)
			}
			s.second = second
			t.Cleanup(func() { closeIt(t, second.Stop) })
			for _, check := range scheduleChecks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

// backupsIn returns the finished and the unfinished files.
func backupsIn(t *testing.T, directory string) (finished, unfinished []string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".partial") {
			unfinished = append(unfinished, entry.Name())
		} else {
			finished = append(finished, entry.Name())
		}
	}
	return finished, unfinished
}

// waitBackups waits for the number of finished files, and reads each one completely.
func waitBackups(ctx context.Context, t *testing.T, s *site, directory string, want int) []string {
	t.Helper()
	var finished []string
	s.wait(ctx, t, shortPass, "the scheduled backup is there", func(context.Context) error {
		var unfinished []string
		if finished, unfinished = backupsIn(t, directory); len(finished) != want || len(unfinished) != 0 {
			return fmt.Errorf("the directory has %q and %q, want %d files", finished, unfinished, want)
		}
		return nil
	})
	for _, name := range finished {
		file, err := os.ReadFile(filepath.Join(directory, name))
		if err == nil {
			_, err = records.ReadBackup(bytes.NewReader(file), func(string, records.Row) {})
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	return finished
}

// nextDay makes the backups until now a day older. The real clock stands still, and a
// file has the second of its start in its name. It stops Bloom first: a look between the
// two changes would take the time of the file for the last good backup, and a look after
// them would make the backup that the next start has to make.
func (s *site) nextDay(ctx context.Context, t *testing.T) {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	yesterday := "'" + time.Now().UTC().Add(-25*time.Hour).Format("2006-01-02T15:04:05.000000Z") + "'"
	for _, statement := range []string{
		"UPDATE backup_schedule SET last_good_at = " + yesterday + " WHERE last_good_at IS NOT NULL",
		"UPDATE backup_files SET created_at = " + yesterday + " WHERE created_at > " + yesterday,
	} {
		if moved, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil || moved != 1 {
			t.Fatalf("%s: moved %d, %v", statement, moved, err)
		}
	}
}

// nextDay also stops the second process.
func (s *scheduleSite) nextDay(ctx context.Context, t *testing.T) {
	t.Helper()
	if err := s.second.Stop(); err != nil {
		t.Fatal(err)
	}
	s.site.nextDay(ctx, t)
}

func checkScheduleTwoProcesses(ctx context.Context, t *testing.T, s *scheduleSite) {
	t.Helper()
	first := waitBackups(ctx, t, s.site, s.directory, 1)
	s.nextDay(ctx, t)
	if err := errors.Join(s.bloom.Start(ctx, *binary), s.second.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	now := waitBackups(ctx, t, s.site, s.directory, 2)
	time.Sleep(3 * time.Second) // The other process has looked too by then.
	if later, _ := backupsIn(t, s.directory); !slices.Equal(later, now) || !slices.Contains(now, first[0]) {
		t.Errorf("the directory has %q, and had %q and %q", later, now, first)
	}
}

// checkScheduleKilled: the machine fails while Bloom writes a backup.
func checkScheduleKilled(ctx context.Context, t *testing.T, s *scheduleSite) {
	t.Helper()
	if err := errors.Join(s.bloom.Stop(), s.second.Stop()); err != nil {
		t.Fatal(err)
	}
	s.addUploads(ctx, t, 100)
	s.nextDay(ctx, t)
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(shortPass); ; time.Sleep(time.Millisecond) {
		if _, unfinished := backupsIn(t, s.directory); len(unfinished) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no backup was under way")
		}
	}
	if err := s.bloom.Kill(); err != nil {
		t.Fatal(err)
	}
	if finished, unfinished := backupsIn(t, s.directory); len(finished) != 2 || len(unfinished) != 1 {
		t.Fatalf("after the kill, the directory has %q and %q", finished, unfinished)
	}
	// Nobody waits an hour for the end of the lease.
	ended, err := records.Exec(ctx, s.database.Driver, s.database.DSN,
		"UPDATE backup_schedule SET lease_expires_at = '2020-01-01T00:00:00.000000Z' WHERE lease_token <> ''")
	if err != nil || ended != 1 {
		t.Fatalf("ended %d leases, %v", ended, err)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	waitBackups(ctx, t, s.site, s.directory, 3)
}

// checkSchedulePage (OP-13): the page says that the schedule is off, or why it fails, next
// to the last good backup. Bloom starts each time, and writes nowhere else.
func checkSchedulePage(ctx context.Context, t *testing.T, s *scheduleSite) {
	t.Helper()
	s.addAlertChannel(ctx, t, "alerts-wanted", true)
	s.nextDay(ctx, t)
	parent := t.TempDir()
	empty := filepath.Join(parent, "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		directory string
		want      []string
	}{
		{"", []string{"The daily backup is off."}},
		{filepath.Join(parent, "missing"), []string{"Last good backup:", "The directory does not exist.", "Bloom tries again"}},
		{empty, []string{"Last good backup:", "The newest backup is not in the directory.", "Use this directory"}},
	} {
		if err := s.bloom.Stop(); err != nil {
			t.Fatal(err)
		}
		// The next try would come after an hour.
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE backup_schedule SET retry_at = NULL"); err != nil {
			t.Fatal(err)
		}
		if err := s.bloom.Start(ctx, *binary, "BLOOM_BACKUP_DIR="+step.directory); err != nil {
			t.Fatal(err)
		}
		s.wait(ctx, t, shortPass, "the page tells about the schedule", func(ctx context.Context) error {
			document, _, err := s.browse(ctx, t, s.api.Cookie(), "/admin/backup", "--dump-dom")
			text := strings.Join(visibleText(document), " ")
			for _, want := range step.want {
				if err == nil && !strings.Contains(text, want) {
					err = fmt.Errorf("with %q, the page has no %q: %s", step.directory, want, text)
				}
			}
			return err
		})
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 1 {
		t.Errorf("Bloom made something beside the directory: %v, %v", entries, err)
	}
	if finished, unfinished := backupsIn(t, empty); len(finished)+len(unfinished) != 0 {
		t.Errorf("Bloom wrote %q and %q before the operator confirmed the directory", finished, unfinished)
	}
	// OP-6: two different failures in a row are one alert, and the good backup ends it. After a
	// kill, the next process watches the alerts only when nobody did for a minute.
	s.wait(ctx, t, minutePass, "the alert opens", s.gotAlerts("alert.opened"))
	var schedule struct{ Confirmation object }
	s.do(ctx, t, http.StatusOK, "schedule", http.MethodGet, "/backup/schedule", nil, &schedule)
	s.do(ctx, t, http.StatusOK, "confirm-directory", http.MethodPost, "/backup/schedule/confirm-directory", schedule.Confirmation, nil)
	if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary, "BLOOM_BACKUP_DIR="+empty)); err != nil {
		t.Fatal(err)
	}
	waitBackups(ctx, t, s.site, empty, 1)
	s.count(ctx, t, "Daily backup", "quiet = TRUE", 15*time.Minute-time.Second)
	s.wait(ctx, t, shortPass, "the alert ends", s.gotAlerts("alert.opened", "alert.ended"))
}

// addUploads makes the database larger, so that a backup takes a moment.
func (s *site) addUploads(ctx context.Context, t *testing.T, megabytes int) {
	t.Helper()
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	part := make([]byte, 1<<20)
	for index := range megabytes {
		if _, err := rand.Read(part); err != nil {
			t.Fatal(err)
		}
		_, err := pool.ExecContext(ctx, `INSERT INTO import_uploads (id, chunk_index, bytes, created_at) VALUES ('bulk', $1, $2, $3)`,
			index, part, time.Now().UTC().Format("2006-01-02T15:04:05.000000Z"))
		if err != nil {
			t.Fatal(err)
		}
	}
}

// checkScheduleBack (OP-18): an older version makes no backup, and deletes none.
func checkScheduleBack(_ context.Context, t *testing.T, _ *site, state *rollback) {
	t.Helper()
	if finished, unfinished := backupsIn(t, state.backups); len(finished) != 1 || len(unfinished) != 0 {
		t.Errorf("the older version left %q and %q, want the one of before", finished, unfinished)
	}
}

// checkScheduleForward: after the next upgrade, the series goes on.
func checkScheduleForward(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	before := find(state.before["backup_schedule"], "id", "1")
	if before == nil {
		t.Fatal("the newer version left no schedule behind")
	}
	s.nextDay(ctx, t)
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	series := strings.Trim(before["series"], "'")
	for _, name := range waitBackups(ctx, t, s, state.backups, 2) {
		if len(series) != 32 || !strings.Contains(name, series) {
			t.Errorf("%s is not in the series %q", name, series)
		}
	}
}
