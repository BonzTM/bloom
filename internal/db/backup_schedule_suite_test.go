package db_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

func TestSQLiteBackupSchedule(t *testing.T) {
	t.Parallel()
	runBackupScheduleSuite(t, newSQLiteFile)
}

// runBackupScheduleSuite proves OP-12 and the worker's side of OP-13 in spec 0006.
func runBackupScheduleSuite(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	for name, test := range map[string]func(*testing.T, restoreDatabase){
		"OP-12 18 days with two processes":          testBackupDays,
		"a restored copy shares the directory":      testBackupOfACopy,
		"OP-13 a directory that cannot be used":     testBackupDirectories,
		"OP-13 another volume is there":             testBackupOtherVolume,
		"OP-12 a kill at each step of a run":        testBackupKills,
		"an old page confirms a later failure":      testBackupOldConfirmation,
		"a confirmation counts for one run":         testBackupConfirmationOnce,
		"a file that nobody can delete":             testBackupLockedFile,
		"an unfinished file that stays":             testBackupLockedPartial,
		"many files that nobody can delete":         testBackupManyLockedFiles,
		"a deletion that hangs":                     testBackupDeletionHangs,
		"a newest file that nobody can read":        testBackupUnreadableFile,
		"the clock goes back":                       testBackupClockGoesBack,
		"a volume that stops answering":             testBackupHangs,
		"Bloom stops while a volume hangs":          testBackupStopsWhileHanging,
		"a file that a person replaced stays":       testBackupReplacedFile,
		"a run without its lease publishes nothing": testBackupLostLease,
		"only the lease lets a run touch a file":    testBackupFilesNeedTheLease,
		"a run that takes too long is a failure":    testBackupTimeLimit,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, newDatabase)
		})
	}
}

// scheduledBloom is one installation, as far as its scheduled backups go.
type scheduledBloom struct {
	pool      *sql.DB
	store     *db.BackupScheduleStore
	source    core.BackupSource
	clock     *testutil.FakeClock
	directory string
	// during runs in the middle of a backup, after the first bytes are on the disk.
	during func(ctx context.Context) error
	// folder changes what the directory does, and limit is the time of a run.
	folder func(backup.Folder) backup.Folder
	limit  time.Duration
}

// migratedFile has no record. A new SQLite file begins as its copy.
var migratedFile = testutil.NewFileTemplate(func(path string) error {
	pool, err := db.Open(context.Background(), restoreConfig(config.DriverSQLite, "file:"+path), discardLogger())
	if err != nil {
		return err
	}
	return errors.Join(db.Migrate(context.Background(), pool, config.DriverSQLite), pool.Close())
})

func beginMigrated(t *testing.T, cfg config.DatabaseConfig) {
	t.Helper()
	path, _, _ := strings.Cut(strings.TrimPrefix(cfg.DSN, "file:"), "?")
	if _, err := os.Stat(path); cfg.Driver == config.DriverSQLite && errors.Is(err, fs.ErrNotExist) {
		migratedFile.Copy(t, path)
	}
}

func newScheduledBloom(t *testing.T, cfg config.DatabaseConfig, clock *testutil.FakeClock, directory string) *scheduledBloom {
	t.Helper()
	cfg.MaxOpenConns = 4
	cfg.DSN = strings.Replace(cfg.DSN, "busy_timeout(300)", "busy_timeout(5000)", 1) // As the image has it.
	beginMigrated(t, cfg)
	pool := openRestored(t, cfg)
	if err := db.Migrate(t.Context(), pool, cfg.Driver); err != nil {
		t.Fatal(err)
	}
	store, err := db.NewBackupScheduleStore(pool, cfg.Driver)
	if err != nil {
		t.Fatal(err)
	}
	return &scheduledBloom{
		pool: pool, store: store, source: backupSourceOf(t, pool, cfg.Driver), clock: clock, directory: directory,
	}
}

func (b *scheduledBloom) WriteBackup(ctx context.Context, out io.Writer) error {
	if b.during != nil {
		if _, err := io.WriteString(out, "the first bytes"); err != nil {
			return err
		}
		if err := b.during(ctx); err != nil {
			return err
		}
	}
	_, err := backup.Write(ctx, out, b.source, b.clock, backup.Identity{BloomVersion: "test", Installation: "here", SecretKey: "key"})
	return err
}

// process is one process of this installation.
func (b *scheduledBloom) process(t *testing.T) *backup.Schedule {
	t.Helper()
	return b.processWith(t, b.store)
}

func (b *scheduledBloom) processWith(t *testing.T, store core.BackupScheduleStore) *backup.Schedule {
	t.Helper()
	schedule, err := backup.NewSchedule(backup.ScheduleDependencies{
		Directory: b.directory, Maker: b, Schedule: store, Series: b.store, Files: b.store, Clock: b.clock, Logger: discardLogger(),
		RunLimit: b.limit,
		OpenFolder: func(path string) (backup.Folder, error) {
			root, err := os.OpenRoot(path)
			if err != nil || b.folder == nil {
				return root, err
			}
			return b.folder(root), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return schedule
}

// pass lets two processes look at the same time, as they do every minute.
func (b *scheduledBloom) pass(t *testing.T) {
	t.Helper()
	var both sync.WaitGroup
	for range 2 {
		schedule := b.process(t)
		both.Go(func() {
			if err := schedule.RunOnce(t.Context()); err != nil {
				t.Errorf("RunOnce = %v", err)
			}
		})
	}
	both.Wait()
}

func (b *scheduledBloom) state(t *testing.T) core.BackupSchedule {
	t.Helper()
	state, err := b.store.BackupSchedule(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func (b *scheduledBloom) failure(t *testing.T, want core.BackupFailure) {
	t.Helper()
	if state := b.state(t); state.Failure != want || want != "" && (state.FailedAt == nil || state.RetryAt == nil) {
		t.Errorf("the schedule says %+v, want the failure %q", state.BackupState, want)
	}
}

func names(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	found := make([]string, 0, len(entries))
	for _, entry := range entries {
		found = append(found, entry.Name())
	}
	return found
}

func readWhole(t *testing.T, file string) {
	t.Helper()
	content, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = content.Close() }()
	reader, err := backup.NewReader(t.Context(), content)
	if err == nil {
		err = reader.ReadRecords(t.Context(), func(context.Context, core.BackupTable, []any) error { return nil })
	}
	if err != nil {
		t.Errorf("%s: %v", filepath.Base(file), err)
	}
}

var scheduleStart = time.Date(2027, 3, 1, 4, 0, 0, 0, time.UTC)

// filesOfOthers has a file with a name like ours, and a link with one.
func filesOfOthers(t *testing.T, directory string) []string {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "outside.zip")
	like := filepath.Join(directory, "bloom-backup-2020-01-01T040000Z-0123456789abcdef0123456789abcdef.zip")
	link := filepath.Join(directory, "bloom-backup-2020-01-02T040000Z-0123456789abcdef0123456789abcdef.zip")
	note := filepath.Join(directory, "notes.txt")
	for _, file := range []string{outside, like, note} {
		if err := os.WriteFile(file, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	return []string{filepath.Base(like), filepath.Base(link), filepath.Base(note)}
}

func testBackupDays(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, directory := testutil.NewFakeClock(scheduleStart), t.TempDir()
	bloom := newScheduledBloom(t, newDatabase(t), clock, directory)
	others := filesOfOthers(t, directory)
	const full, killed = 5, 9
	seen := map[string]bool{}
	for day := 1; day <= 18; day++ {
		switch day {
		case full:
			bloom.during = func(context.Context) error { return syscall.ENOSPC }
			bloom.pass(t)
			bloom.failure(t, core.BackupDirectoryFull)
		case killed:
			bloom.kill(t, func(kill func()) { bloom.during = func(context.Context) error { kill(); return nil } })
			bloom.during = nil
			bloom.pass(t) // The lease of the killed run still holds, so nobody begins another one.
			if started := bloom.state(t).StartedAt; started == nil || !started.Equal(clock.Now()) {
				t.Errorf("the run that was killed started at %v", started)
			}
		default:
			bloom.during = nil
			bloom.pass(t)
			bloom.failure(t, "")
			clock.Advance(time.Minute)
			bloom.pass(t) // Nothing is due.
		}
		for _, name := range names(t, directory) {
			if day != killed && strings.HasPrefix(name, ".") {
				t.Errorf("day %d: the unfinished %s is there", day, name)
			}
			if strings.HasPrefix(name, "bloom-backup-") && !slices.Contains(others, name) && !seen[name] {
				seen[name] = true
				readWhole(t, filepath.Join(directory, name))
			}
		}
		clock.Set(scheduleStart.Add(time.Duration(day) * 24 * time.Hour))
	}
	made := make([]string, 0, len(seen))
	for name := range seen {
		made = append(made, name)
	}
	slices.Sort(made)
	if len(made) != 16 {
		t.Fatalf("%d backups became visible, want 16: %q", len(made), made)
	}
	want := slices.Sorted(slices.Values(slices.Concat(others, made[2:])))
	if got := names(t, directory); !slices.Equal(got, want) {
		t.Errorf("the directory has\n%q, want\n%q", got, want)
	}
}

// killedProcess writes nothing more, also not the end of its run.
type killedProcess struct{ core.BackupScheduleStore }

var errKilled = errors.New("killed")

func (killedProcess) ReleaseBackupSchedule(context.Context, string, core.BackupState) error {
	return errKilled
}

// kill runs a process that ends at one point, as with SIGKILL. Nothing after it happens.
func (b *scheduledBloom) kill(t *testing.T, at func(kill func())) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	at(func() {
		cancel()
		runtime.Goexit()
	})
	if err := b.processWith(t, killedProcess{b.store}).RunOnce(ctx); !errors.Is(err, errKilled) {
		t.Errorf("the run was not killed: %v", err)
	}
}

// watchedFolder calls a function before and after a file gets its name or goes.
type watchedFolder struct {
	backup.Folder

	before, after func(operation, name string)
}

func (f watchedFolder) Rename(from, to string) error {
	f.before("rename", to)
	defer f.after("rename", to)
	return f.Folder.Rename(from, to)
}

func (f watchedFolder) Remove(name string) error {
	f.before("remove", name)
	defer f.after("remove", name)
	return f.Folder.Remove(name)
}

// listed compares the list with the directory, and returns the complete files.
func (b *scheduledBloom) listed(t *testing.T) []string {
	t.Helper()
	files, err := b.store.BackupFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	complete := make([]string, 0, len(files))
	for _, file := range files {
		if file.State != core.BackupFileComplete {
			t.Errorf("the list still has %s as %s", file.Name, file.State)
		}
		complete = append(complete, file.Name)
	}
	if there := names(t, b.directory); !slices.Equal(slices.Sorted(slices.Values(complete)), there) {
		t.Errorf("the list has\n%q, and the directory\n%q", complete, there)
	}
	return complete
}

// testBackupKills: the machine fails in the middle of a run, and another day comes.
func testBackupKills(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	for name, point := range map[string]struct {
		operation string
		after     bool
	}{
		"before the file has its name": {"rename", false}, "after it has its name": {"rename", true},
		"before the oldest goes": {"remove", false}, "after the oldest is gone": {"remove", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			clock := testutil.NewFakeClock(scheduleStart)
			bloom := newScheduledBloom(t, newDatabase(t), clock, t.TempDir())
			for range 14 {
				bloom.pass(t)
				clock.Advance(24 * time.Hour)
			}
			bloom.kill(t, func(kill func()) {
				step := func(after bool) func(string, string) {
					return func(operation, name string) {
						if operation == point.operation && after == point.after && !strings.HasPrefix(name, ".") {
							kill()
						}
					}
				}
				bloom.folder = func(folder backup.Folder) backup.Folder {
					return watchedFolder{Folder: folder, before: step(false), after: step(true)}
				}
			})
			bloom.folder = nil
			clock.Advance(24 * time.Hour)
			bloom.pass(t)
			bloom.failure(t, "")
			if left := bloom.listed(t); len(left) != 14 || !strings.Contains(left[0], "2027-03-16") {
				t.Errorf("after the kill there are %d backups: %q", len(left), left)
			}
		})
	}
}

// testBackupClockGoesBack: the clock was ahead, and somebody corrects it.
func testBackupClockGoesBack(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	for name, back := range map[string]time.Duration{"two hours": 2 * time.Hour, "three months": 90 * 24 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			clock := testutil.NewFakeClock(scheduleStart)
			bloom := newScheduledBloom(t, newDatabase(t), clock, t.TempDir())
			for range 13 {
				bloom.pass(t)
				clock.Advance(24 * time.Hour)
			}
			bloom.pass(t)
			before := bloom.listed(t)
			clock.Advance(-back)
			for day := 1; day <= 2; day++ {
				bloom.pass(t)
				bloom.failure(t, "")
				now := bloom.listed(t)
				if len(now) != 14 || slices.Contains(before, now[0]) || !slices.Equal(now[day:], before[:14-day]) {
					t.Errorf("day %d after the correction: the backups are\n%q, and were\n%q", day, now, before)
				}
				clock.Advance(24 * time.Hour)
			}
		})
	}
}

// lockedFolder is on a storage that protects some files against deletion.
type lockedFolder struct {
	backup.Folder

	locked func(name string) bool
	tries  *int
}

func (f lockedFolder) Remove(name string) error {
	if f.locked(name) {
		*f.tries++
		return &os.PathError{Op: "unlinkat", Path: name, Err: syscall.EPERM}
	}
	return f.Folder.Remove(name)
}

// lock protects files, and returns how often Bloom tried to remove one.
func (b *scheduledBloom) lock(locked func(name string) bool) *int {
	tries := new(int)
	b.folder = func(folder backup.Folder) backup.Folder {
		return lockedFolder{Folder: folder, locked: locked, tries: tries}
	}
	return tries
}

// goodDays makes one backup each day. A file that stays never makes a good backup a failure.
func (b *scheduledBloom) goodDays(t *testing.T, days int) {
	t.Helper()
	for range days {
		b.pass(t)
		b.failure(t, "")
		if good := b.state(t).LastGoodAt; good == nil || !good.Equal(b.clock.Now()) {
			t.Errorf("at %v, the last good backup is from %v", b.clock.Now(), good)
		}
		b.clock.Advance(24 * time.Hour)
	}
}

func (b *scheduledBloom) leftovers(t *testing.T, want int, reason core.BackupFailure) {
	t.Helper()
	if state := b.state(t); state.Leftovers != want || state.LeftoverReason != reason {
		t.Errorf("the schedule says that %d files stay (%q), want %d (%q)", state.Leftovers, state.LeftoverReason, want, reason)
	}
}

// testBackupLockedFile: the storage locks the oldest file. The others go, and it goes too
// when the lock ends.
func testBackupLockedFile(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	bloom := newScheduledBloom(t, newDatabase(t), testutil.NewFakeClock(scheduleStart), t.TempDir())
	bloom.goodDays(t, 14)
	first := names(t, bloom.directory)[0]
	bloom.lock(func(name string) bool { return name == first })
	bloom.goodDays(t, 3)
	bloom.leftovers(t, 1, core.BackupDirectoryNotWritable)
	if left := names(t, bloom.directory); len(left) != 15 || left[0] != first {
		t.Errorf("there are %d files: %q", len(left), left)
	}
	bloom.folder = nil
	bloom.goodDays(t, 1)
	bloom.leftovers(t, 0, "")
	if left := bloom.listed(t); len(left) != 14 {
		t.Errorf("after the lock ended, there are %d files", len(left))
	}
}

// testBackupLockedPartial: a kill left an unfinished file, and the storage keeps it.
func testBackupLockedPartial(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	for name, operation := range map[string]string{"before it is complete": "write", "before it has its name": "rename"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bloom := newScheduledBloom(t, newDatabase(t), testutil.NewFakeClock(scheduleStart), t.TempDir())
			bloom.kill(t, func(kill func()) {
				if operation == "write" {
					bloom.during = func(context.Context) error { kill(); return nil }
					return
				}
				bloom.folder = func(folder backup.Folder) backup.Folder {
					return watchedFolder{Folder: folder, before: func(string, string) { kill() }, after: func(string, string) {}}
				}
			})
			bloom.during = nil
			bloom.clock.Advance(24 * time.Hour)
			bloom.lock(func(name string) bool { return strings.HasPrefix(name, ".") })
			bloom.goodDays(t, 2)
			bloom.leftovers(t, 1, core.BackupDirectoryNotWritable)
			bloom.folder = nil
			bloom.goodDays(t, 1)
			bloom.leftovers(t, 0, "")
			if left := bloom.listed(t); len(left) != 3 {
				t.Errorf("there are %q, want 3 files", left)
			}
		})
	}
}

// testBackupManyLockedFiles: the storage keeps each file for 80 days. A run tries only
// some of them, and still each one goes soon after its time.
func testBackupManyLockedFiles(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	bloom := newScheduledBloom(t, newDatabase(t), testutil.NewFakeClock(scheduleStart), t.TempDir())
	tries := bloom.lock(func(name string) bool {
		written, err := time.Parse("2006-01-02", strings.TrimPrefix(name, "bloom-backup-")[:10])
		return err == nil && bloom.clock.Now().Sub(written) < 80*24*time.Hour
	})
	for range 110 {
		before := *tries
		bloom.goodDays(t, 1)
		if tried := *tries - before; tried > 50 {
			t.Fatalf("one run tried %d files", tried)
		}
	}
	if left := len(names(t, bloom.directory)); left < 80 || left > 85 {
		t.Errorf("%d files are left, want those of 80 days and at most a few more", left)
	}
}

// testBackupDeletionHangs: the new backup is there, and then the volume stops answering.
func testBackupDeletionHangs(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	bloom := newScheduledBloom(t, newDatabase(t), testutil.NewFakeClock(scheduleStart), t.TempDir())
	bloom.goodDays(t, 14)
	release := make(chan struct{})
	defer close(release)
	bloom.limit = 3 * time.Second
	bloom.folder = func(folder backup.Folder) backup.Folder {
		return watchedFolder{Folder: folder, after: func(string, string) {}, before: func(operation, _ string) {
			if operation == "remove" {
				<-release
			}
		}}
	}
	bloom.goodDays(t, 1)
	bloom.leftovers(t, 1, core.BackupTimedOut)
}

// testBackupUnreadableFile: somebody changed the rights of the newest file.
func testBackupUnreadableFile(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	bloom := newScheduledBloom(t, newDatabase(t), testutil.NewFakeClock(scheduleStart), t.TempDir())
	bloom.goodDays(t, 1)
	if err := os.Chmod(filepath.Join(bloom.directory, names(t, bloom.directory)[0]), 0); err != nil {
		t.Fatal(err)
	}
	bloom.goodDays(t, 2)
}

// hangingFolder waits in the operating system before a file gets its name, as on a volume
// that stops answering: nobody can cancel the opening of a named pipe without a writer.
type hangingFolder struct {
	backup.Folder

	pipe    string
	reached chan<- struct{}
}

func (f hangingFolder) Rename(from, to string) error {
	f.reached <- struct{}{}
	pipe, err := os.Open(f.pipe)
	if err != nil {
		return err
	}
	return errors.Join(pipe.Close(), f.Folder.Rename(from, to))
}

// hang prepares a volume that stops answering, and returns what makes it answer again.
func (b *scheduledBloom) hang(t *testing.T) (reached <-chan struct{}, answer func()) {
	t.Helper()
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	signal := make(chan struct{}, 1)
	b.folder = func(folder backup.Folder) backup.Folder {
		return hangingFolder{Folder: folder, pipe: pipe, reached: signal}
	}
	answer = sync.OnceFunc(func() {
		writer, err := os.OpenFile(pipe, os.O_WRONLY, 0)
		if err != nil {
			t.Error(err)
			return
		}
		_ = writer.Close()
	})
	return signal, answer
}

func testBackupHangs(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock := testutil.NewFakeClock(scheduleStart)
	bloom := newScheduledBloom(t, newDatabase(t), clock, t.TempDir())
	bloom.limit = 4 * time.Second
	reached, answer := bloom.hang(t)
	defer answer()
	process := bloom.process(t)
	done := make(chan error, 1)
	go func() { done <- process.RunOnce(t.Context()) }()
	<-reached
	writing, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err := bloom.pool.ExecContext(writing, "INSERT INTO accounts (id, username, username_key, created_at) VALUES ('meanwhile', 'm', 'm', '2026-03-04T05:06:07.000000Z')")
	if err != nil {
		t.Errorf("nobody can write while the volume hangs: %v", err)
	}
	select {
	case err = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the run does not end after its limit")
	}
	if err != nil {
		t.Errorf("RunOnce = %v", err)
	}
	bloom.failure(t, core.BackupTimedOut)
	// An hour later the volume still hangs, and this process begins nothing on top of it.
	clock.Advance(time.Hour)
	if err = process.RunOnce(t.Context()); err != nil || len(reached) != 0 || bloom.state(t).StartedAt != nil {
		t.Errorf("a second run began: %v, %+v", err, bloom.state(t))
	}
	bloom.folder = nil
	answer()
	for deadline := time.Now().Add(10 * time.Second); bloom.state(t).Failure != ""; time.Sleep(20 * time.Millisecond) {
		if err = process.RunOnce(t.Context()); err != nil || time.Now().After(deadline) {
			t.Fatalf("the volume answers again, and the schedule says %+v, %v", bloom.state(t).BackupState, err)
		}
	}
	if left := bloom.listed(t); len(left) != 1 {
		t.Errorf("after the volume answered, there are %q", left)
	}
}

func testBackupStopsWhileHanging(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	bloom := newScheduledBloom(t, newDatabase(t), testutil.NewFakeClock(scheduleStart), t.TempDir())
	reached, answer := bloom.hang(t)
	defer answer()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- bloom.process(t).Run(ctx) }()
	<-reached
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Bloom cannot stop while the volume hangs")
	}
	if state := bloom.state(t); state.Failure != "" || state.StartedAt != nil {
		t.Errorf("a stop is no failure of the backup: %+v", state)
	}
}

// testBackupOfACopy: somebody restores a backup to try it, and both Blooms use the same
// directory. Each deletes only its own files.
func testBackupOfACopy(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, directory := testutil.NewFakeClock(scheduleStart), t.TempDir()
	original := newScheduledBloom(t, newDatabase(t), clock, directory)
	day := func(blooms ...*scheduledBloom) {
		for _, bloom := range blooms {
			bloom.pass(t)
			bloom.failure(t, "")
		}
		clock.Advance(24 * time.Hour)
	}
	day(original)
	day(original)
	before := names(t, directory)
	cfg := newDatabase(t)
	schema, rows := backupSchema(t, original.source), allRecords(t, original.source)
	if err := restoreInto(t, cfg).Restore(t.Context(), schema, restoredAt, loadRecords(t.Context(), schema, rows)); err != nil {
		t.Fatal(err)
	}
	restored := newScheduledBloom(t, cfg, clock, directory)
	if was, is := original.state(t), restored.state(t); was.Series != is.Series || was.Restored || !is.Restored {
		t.Errorf("the restore changed the schedule: %+v, %+v", was, is)
	}
	day(restored) // Only the copy, so all files from before the restore must stay.
	if now := names(t, directory); len(now) != 3 || original.state(t).Series == restored.state(t).Series {
		t.Errorf("after the first run of the copy, there are %q", now)
	}
	ofCopy := func(name string) bool { return strings.Contains(name, restored.state(t).Series) }
	first := slices.IndexFunc(names(t, directory), ofCopy)
	oldest := names(t, directory)[first]
	for range 13 {
		day(restored)
	}
	if now := names(t, directory); len(now) != 16 || !slices.Equal(now[:2], before) {
		t.Errorf("the copy deleted files from before the restore: %q", now)
	}
	for range 16 {
		day(original, restored)
	}
	count := map[bool]int{}
	for _, name := range names(t, directory) {
		count[ofCopy(name)]++
		if name == oldest || slices.Contains(before, name) {
			t.Errorf("%s was not deleted by its own Bloom", name)
		}
		readWhole(t, filepath.Join(directory, name))
	}
	if count[true] != 14 || count[false] != 14 {
		t.Errorf("there are %d files of the copy and %d of the original, want 14 each", count[true], count[false])
	}
}

func testBackupDirectories(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, parent := testutil.NewFakeClock(scheduleStart), t.TempDir()
	directory := filepath.Join(parent, "backups")
	bloom := newScheduledBloom(t, newDatabase(t), clock, directory)
	bloom.pass(t)
	bloom.failure(t, core.BackupDirectoryMissing)
	if left := names(t, parent); len(left) != 0 {
		t.Errorf("Bloom made %q", left)
	}
	if err := os.Mkdir(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	clock.Advance(59 * time.Minute)
	bloom.pass(t)
	bloom.failure(t, core.BackupDirectoryMissing) // The next try comes after an hour.
	clock.Advance(time.Minute)
	if os.Geteuid() != 0 { // Root can write everywhere.
		bloom.pass(t)
		bloom.failure(t, core.BackupDirectoryNotWritable)
		clock.Advance(time.Hour)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	bloom.pass(t)
	bloom.failure(t, "")
	if made := names(t, directory); len(made) != 1 {
		t.Errorf("the good directory has %q", made)
	}
}

func (b *scheduledBloom) reader(t *testing.T) *backup.StatusReader {
	t.Helper()
	reader, err := backup.NewStatusReader(backup.StatusDependencies{
		Enabled: true, Schedule: b.store, Series: b.store, Confirm: b.store, Clock: b.clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	return reader
}

func (b *scheduledBloom) status(t *testing.T) core.BackupStatus {
	t.Helper()
	status, err := b.reader(t).Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return status
}

// testBackupOldConfirmation: a page stays open. Somebody mounts the volume again, later it is
// gone once more, and the old page confirms.
func testBackupOldConfirmation(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, parent := testutil.NewFakeClock(scheduleStart), t.TempDir()
	directory, away := filepath.Join(parent, "backups"), filepath.Join(parent, "away")
	bloom := newScheduledBloom(t, newDatabase(t), clock, directory)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	unmount := func() { must(errors.Join(os.Rename(directory, away), os.Mkdir(directory, 0o700))) }
	must(os.Mkdir(directory, 0o700))
	bloom.goodDays(t, 1)
	unmount()
	bloom.pass(t)
	old := *bloom.status(t).Confirmation
	must(errors.Join(os.Remove(directory), os.Rename(away, directory)))
	clock.Advance(time.Hour)
	bloom.goodDays(t, 1)
	good := *bloom.status(t).LastGood
	unmount()
	bloom.pass(t)
	if err := bloom.reader(t).ConfirmDirectory(t.Context(), old); !errors.Is(err, core.ErrBackupDirectoryChanged) {
		t.Errorf("the old page confirmed the new failure: %v", err)
	}
	clock.Advance(time.Hour)
	bloom.pass(t)
	if made := names(t, directory); len(made) != 0 {
		t.Errorf("Bloom wrote %q into the wrong directory", made)
	}
	must(bloom.reader(t).ConfirmDirectory(t.Context(), *bloom.status(t).Confirmation))
	bloom.during = func(context.Context) error { return syscall.ENOSPC }
	bloom.pass(t)
	good.Missing = true
	if now := bloom.status(t); now.Failure != core.BackupDirectoryFull || now.LastGood == nil || *now.LastGood != good || good.Size == 0 {
		t.Errorf("after the confirmation and a failure, the status is %+v with %+v, want %+v", now, now.LastGood, good)
	}
}

// testBackupConfirmationOnce: the operator confirms an exchanged directory, and the next run
// fails for another reason. Later the wrong volume is there, and nobody confirmed that one.
func testBackupConfirmationOnce(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, parent := testutil.NewFakeClock(scheduleStart), t.TempDir()
	directory := filepath.Join(parent, "backups")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	bloom := newScheduledBloom(t, newDatabase(t), clock, directory)
	bloom.goodDays(t, 1)
	good := bloom.state(t)
	step := func(change error, want core.BackupFailure) {
		t.Helper()
		if change != nil {
			t.Fatal(change)
		}
		bloom.pass(t)
		bloom.failure(t, want)
		if now := bloom.state(t); now.LastGoodSize == 0 || now.LastGoodSize != good.LastGoodSize || !now.LastGoodAt.Equal(*good.LastGoodAt) {
			t.Errorf("the last good backup is %+v now, and was %+v", now.BackupState, good.BackupState)
		}
		clock.Advance(time.Hour)
	}
	step(errors.Join(os.Rename(directory, filepath.Join(parent, "away")), os.Mkdir(directory, 0o700)), core.BackupLastFileMissing)
	backupExec(t, bloom.pool, "UPDATE backup_schedule SET confirmed = TRUE, retry_at = NULL")
	step(os.Remove(directory), core.BackupDirectoryMissing)
	step(os.Mkdir(directory, 0o700), core.BackupLastFileMissing)
	if made := names(t, directory); len(made) != 0 {
		t.Errorf("Bloom wrote %q into a directory that nobody confirmed", made)
	}
	backupExec(t, bloom.pool, "UPDATE backup_schedule SET confirmed = TRUE, retry_at = NULL")
	bloom.during = func(context.Context) error { return syscall.ENOSPC }
	step(nil, core.BackupDirectoryFull) // The list is empty now, and the last good backup was still a good one.
}

// testBackupOtherVolume: the volume is not mounted any more, so the directory is empty.
func testBackupOtherVolume(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, parent := testutil.NewFakeClock(scheduleStart), t.TempDir()
	directory, away := filepath.Join(parent, "backups"), filepath.Join(parent, "away")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	bloom := newScheduledBloom(t, newDatabase(t), clock, directory)
	bloom.pass(t)
	if err := errors.Join(os.Rename(directory, away), os.Mkdir(directory, 0o700)); err != nil {
		t.Fatal(err)
	}
	clock.Advance(24 * time.Hour)
	bloom.pass(t)
	bloom.failure(t, core.BackupLastFileMissing)
	if made := names(t, directory); len(made) != 0 {
		t.Errorf("Bloom wrote %q into the wrong place", made)
	}
	seen := *bloom.status(t).Confirmation
	for _, want := range []error{nil, core.ErrBackupDirectoryChanged} { // The second click has nothing to do.
		if err := bloom.reader(t).ConfirmDirectory(t.Context(), seen); !errors.Is(err, want) {
			t.Errorf("ConfirmDirectory = %v, want %v", err, want)
		}
	}
	bloom.pass(t)
	bloom.failure(t, "")
	if made := names(t, directory); len(made) != 1 || bloom.state(t).Confirmed {
		t.Errorf("after the operator confirmed it, the directory has %q", made)
	}
}

// testBackupReplacedFile: a person keeps something else under the name of an old backup.
func testBackupReplacedFile(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, directory := testutil.NewFakeClock(scheduleStart), t.TempDir()
	bloom := newScheduledBloom(t, newDatabase(t), clock, directory)
	bloom.pass(t)
	clock.Advance(24 * time.Hour)
	bloom.pass(t)
	mine := filepath.Join(directory, names(t, directory)[0])
	if err := os.WriteFile(mine, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 16 {
		clock.Advance(24 * time.Hour)
		bloom.pass(t)
		bloom.failure(t, "")
	}
	if content, err := os.ReadFile(mine); err != nil || string(content) != "mine" {
		t.Errorf("the file of the person has %q now, %v", content, err)
	}
}

// testBackupLostLease: a machine sleeps for hours during a backup. Meanwhile, another
// process makes the backup.
func testBackupLostLease(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, directory := testutil.NewFakeClock(scheduleStart), t.TempDir()
	bloom := newScheduledBloom(t, newDatabase(t), clock, directory)
	bloom.during = func(context.Context) error {
		bloom.during = nil
		clock.Advance(2 * time.Hour)
		bloom.pass(t)
		return nil
	}
	if err := bloom.process(t).RunOnce(t.Context()); !errors.Is(err, core.ErrBackupLeaseLost) {
		t.Errorf("the run that lost its lease = %v", err)
	}
	if made := names(t, directory); len(made) != 1 || !strings.Contains(made[0], "T060000Z") {
		t.Errorf("the directory has %q, want only the file of the other process", made)
	}
	bloom.failure(t, "")
}

func testBackupFilesNeedTheLease(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	bloom := newScheduledBloom(t, newDatabase(t), testutil.NewFakeClock(scheduleStart), t.TempDir())
	late, current := mustID(t), mustID(t)
	claim := func(token string, now time.Time, want bool) {
		t.Helper()
		got, err := bloom.store.ClaimBackupSchedule(t.Context(), core.BackupLease{Token: token, ExpiresAt: now.Add(time.Hour)}, now)
		if err != nil || got != want {
			t.Fatalf("claim = %t, %v, want %t", got, err, want)
		}
	}
	claim(late, scheduleStart, true)
	claim(current, scheduleStart.Add(time.Minute), false)
	if err := bloom.store.AddBackupFile(t.Context(), late, "one.zip", scheduleStart); err != nil {
		t.Fatal(err)
	}
	claim(current, scheduleStart.Add(time.Hour), true)
	// From here on, everybody knows that the run before was cut off.
	if now := bloom.state(t); now.Failure != core.BackupInterrupted || now.FailedAt == nil || !now.FailedAt.Equal(scheduleStart) {
		t.Errorf("during the next run, the schedule says %+v", now.BackupState)
	}
	// That one is cut off too. The time of the first one stays.
	claim(mustID(t), scheduleStart.Add(3*time.Hour), true)
	if now := bloom.state(t); now.Failure != core.BackupInterrupted || now.FailedAt == nil || !now.FailedAt.Equal(scheduleStart) {
		t.Errorf("after two runs that were cut off, the schedule says %+v", now.BackupState)
	}
	file := core.BackupFile{Name: "one.zip", State: core.BackupFilePublishing, Size: 1, Checksum: strings.Repeat("0", 64)}
	for name, err := range map[string]error{
		"begin":   bloom.store.AddBackupFile(t.Context(), late, "two.zip", scheduleStart),
		"publish": bloom.store.ChangeBackupFile(t.Context(), late, file),
		"forget":  bloom.store.ForgetBackupFile(t.Context(), late, file.Name),
		"series":  bloom.store.StartBackupSeries(t.Context(), late, strings.Repeat("0", 32)),
		"release": bloom.store.ReleaseBackupSchedule(t.Context(), late, core.BackupState{}),
	} {
		if !errors.Is(err, core.ErrBackupLeaseLost) {
			t.Errorf("%s without the lease = %v", name, err)
		}
	}
	files, err := bloom.store.BackupFiles(t.Context())
	if err != nil || len(files) != 1 || files[0].State != core.BackupFileWriting {
		t.Errorf("the late run changed the list: %+v, %v", files, err)
	}
}

// testBackupTimeLimit: the network share does not take the file in time.
func testBackupTimeLimit(t *testing.T, newDatabase restoreDatabase) {
	t.Helper()
	clock, directory := testutil.NewFakeClock(scheduleStart), t.TempDir()
	bloom := newScheduledBloom(t, newDatabase(t), clock, directory)
	bloom.during = func(ctx context.Context) error {
		if deadline, limited := ctx.Deadline(); !limited || time.Until(deadline) > 50*time.Minute {
			t.Errorf("a run has until %v", deadline)
		}
		return context.DeadlineExceeded
	}
	bloom.pass(t)
	bloom.failure(t, core.BackupTimedOut)
	if made := names(t, directory); len(made) != 0 {
		t.Errorf("the late run left %q", made)
	}
}
