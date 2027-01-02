package runtime

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// These scenarios of OP-6 use the real schedule and real files. Only the records in a
// backup are not those of the database.

// backupRig is the directory for the daily backups.
type backupRig struct {
	directory string
	// off is true when the operator chose none, and idle when no process makes a backup.
	off, idle bool
	// slow is how long a backup takes.
	slow time.Duration
}

// join adds the schedule to a process. It returns its worker.
func (b *backupRig) join(r *alertRig, platform *module, clock core.Clock) []func(context.Context) error {
	r.Helper()
	if b == nil {
		return nil
	}
	store, err := db.NewBackupScheduleStore(r.pool, r.driver)
	if err != nil {
		r.Fatal(err)
	}
	status, err := backup.NewStatusReader(backup.StatusDependencies{Enabled: !b.off, Schedule: store, Series: store, Confirm: store, Clock: clock})
	if err != nil {
		r.Fatal(err)
	}
	platform.alerts = append(platform.alerts, status)
	if b.off || b.idle {
		return nil
	}
	schedule, err := backup.NewSchedule(backup.ScheduleDependencies{
		Directory: b.directory, Maker: smallBackup{clock, b.slow}, Schedule: store, Series: store, Files: store, Clock: clock,
		Logger: slog.New(slog.DiscardHandler), // It reports each failure as an error, as it should.
	})
	if err != nil {
		r.Fatal(err)
	}
	return []func(context.Context) error{schedule.Run}
}

type smallBackup struct {
	clock core.Clock
	slow  time.Duration
}

func (b smallBackup) WriteBackup(ctx context.Context, out io.Writer) error {
	time.Sleep(b.slow)
	_, err := backup.Write(ctx, out, b, b.clock, backup.Identity{SecretKey: "key"})
	return err
}

func (b smallBackup) ReadSnapshot(_ context.Context, read func(core.BackupSnapshot) error) error {
	return read(b)
}

func (smallBackup) Schema() core.BackupSchema { return core.BackupSchema{Version: 1} }

func (smallBackup) ReadRecords(context.Context, core.BackupTable, func([]any) error) error {
	return nil
}

// useBackups starts with a directory, and without the service of the other scenarios.
func (r *alertRig) useBackups() {
	r.Helper()
	r.deleted, r.labels = true, []string{"ackup"}
	r.backups = &backupRig{directory: filepath.Join(r.TempDir(), "backups")}
	r.mount()
}

func (r *alertRig) mount() {
	r.Helper()
	away := r.backups.directory + "-away"
	err := os.Rename(away, r.backups.directory)
	if os.IsNotExist(err) {
		err = os.Mkdir(r.backups.directory, 0o700)
	}
	if err != nil {
		r.Fatal(err)
	}
}

func (r *alertRig) unmount() {
	r.Helper()
	if err := os.Rename(r.backups.directory, r.backups.directory+"-away"); err != nil {
		r.Fatal(err)
	}
}

func (r *alertRig) must(err error) {
	r.Helper()
	if err != nil {
		r.Fatal(err)
	}
}

// waitFailure waits for the next try, and for the alerts to see its result.
func (r *alertRig) waitFailure(want core.BackupFailure) {
	r.Helper()
	for range 62 {
		time.Sleep(time.Minute)
		var failure core.BackupFailure
		r.must(r.pool.QueryRowContext(r.Context(), "SELECT failure FROM backup_schedule").Scan(&failure))
		if failure == want {
			time.Sleep(time.Minute)
			return
		}
	}
	r.Fatalf("no try within an hour failed with %q", want)
}

func (r *alertRig) exec(statement string, arguments ...any) {
	r.Helper()
	if _, err := r.pool.ExecContext(r.Context(), statement, arguments...); err != nil {
		r.Fatal(err)
	}
}

func databaseTime(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000Z") }

func alertBackupFails(r *alertRig) {
	r.useBackups()
	defer r.start(&movedClock{})()
	time.Sleep(20 * time.Minute)
	r.want("a good backup")
	r.unmount()
	time.Sleep(20 * time.Minute)
	r.want("before the next backup is due")
	r.age(25 * time.Hour)
	time.Sleep(2 * time.Minute)
	r.want("the backup failed", "wants opened")
	// The schedule tries again after an hour, so its state cannot change ten times in an hour
	// as that of a service can. This is the fastest: each try fails for another reason.
	for try := range 10 {
		if try%2 == 0 {
			r.must(os.Mkdir(r.backups.directory, 0o700))
			r.waitFailure(core.BackupLastFileMissing)
		} else {
			r.must(os.Remove(r.backups.directory))
			r.waitFailure(core.BackupDirectoryMissing)
		}
		r.want("one more failure", "wants opened")
	}
	r.mount()
	time.Sleep(62 * time.Minute)
	r.want("the next try was good a short time ago", "wants opened")
	time.Sleep(17 * time.Minute)
	r.want("15 minutes after the good backup", "wants opened", "wants ended")
	time.Sleep(2 * time.Hour)
	r.want("two hours later", "wants opened", "wants ended")
}

func alertBackupUnderTwo(r *alertRig) {
	r.useBackups()
	clock, other := &movedClock{}, &movedClock{}
	stop, stopOther := r.start(clock), r.start(other)
	time.Sleep(5 * time.Minute)
	r.unmount()
	r.age(25 * time.Hour)
	time.Sleep(2 * time.Minute)
	r.want("the backup failed", "wants opened")
	for _, move := range []time.Duration{2 * time.Hour, -2 * time.Hour, 0} {
		clock.set(move)
		other.set(move)
		time.Sleep(20 * time.Minute)
	}
	stop()
	time.Sleep(time.Minute)
	stop = r.start(clock)
	time.Sleep(20 * time.Minute)
	r.want("the clock moved both ways, and one process started again", "wants opened")
	r.mount()
	time.Sleep(80 * time.Minute)
	r.want("the end", "wants opened", "wants ended")
	stop()
	stopOther()
}

func alertBackupsOff(r *alertRig) {
	r.useBackups()
	r.unmount()
	stop := r.start(&movedClock{})
	time.Sleep(2 * time.Minute)
	r.want("the first backup failed", "wants opened")
	stop()
	r.backups.off = true
	defer r.start(&movedClock{})()
	time.Sleep(time.Hour)
	r.want("the operator turned the backup off", "wants opened")
	if open := r.openAlerts(); open != 0 {
		r.Errorf("%d alerts are open without a schedule", open)
	}
}

func (r *alertRig) openAlerts() (count int) {
	r.Helper()
	if err := r.pool.QueryRowContext(r.Context(), "SELECT count(*) FROM alerts").Scan(&count); err != nil {
		r.Fatal(err)
	}
	return count
}

func alertBackupAfterLongStop(r *alertRig) {
	r.useBackups()
	stop := r.start(&movedClock{})
	time.Sleep(5 * time.Minute)
	stop()
	time.Sleep(5 * 24 * time.Hour)
	defer r.start(&movedClock{})()
	time.Sleep(90 * time.Minute)
	r.want("Bloom was stopped for five days")
}

// alertBackupTooOld: no process makes a backup, and none reports a failure.
func alertBackupTooOld(r *alertRig) {
	r.useBackups()
	stop := r.start(&movedClock{})
	time.Sleep(5 * time.Minute)
	stop()
	r.backups.idle = true
	r.age(47*time.Hour + 50*time.Minute)
	stop = r.start(&movedClock{})
	time.Sleep(69 * time.Minute)
	r.want("almost one hour after the two days")
	time.Sleep(3 * time.Minute)
	r.want("the backup is too old", "wants opened")
	stop()
	r.backups.idle = false
	defer r.start(&movedClock{})()
	time.Sleep(18 * time.Minute)
	r.want("a new backup", "wants opened", "wants ended")
}

// age makes the last good backup older.
func (r *alertRig) age(age time.Duration) {
	r.Helper()
	at := databaseTime(time.Now().Add(-age))
	r.exec("UPDATE backup_schedule SET last_good_at = $1", at)
	r.exec("UPDATE backup_files SET created_at = $1", at)
}

// cutOff leaves what a process leaves that is killed during a backup.
func (r *alertRig) cutOff() {
	r.Helper()
	r.age(25 * time.Hour)
	now := time.Now()
	r.exec("UPDATE backup_schedule SET lease_token = 'killed', lease_expires_at = $1, started_at = $2",
		databaseTime(now.Add(time.Hour)), databaseTime(now))
}

func alertBackupCutOff(r *alertRig) {
	r.useBackups()
	stop := r.start(&movedClock{})
	time.Sleep(5 * time.Minute)
	stop()
	r.cutOff()
	stop = r.start(&movedClock{})
	time.Sleep(90 * time.Minute)
	r.want("the run after the one that was cut off is good")
	stop()
	r.cutOff()
	r.backups.slow = 40 * time.Minute
	stop = r.start(&movedClock{})
	time.Sleep(130 * time.Minute)
	r.want("the next run is good, and takes long")
	stop()
	r.backups.slow = 0
	r.cutOff()
	r.unmount()
	stop = r.start(&movedClock{})
	time.Sleep(59 * time.Minute)
	r.want("before the next run")
	time.Sleep(3 * time.Minute)
	r.want("the next run fails too", "wants opened")
	r.mount()
	time.Sleep(80 * time.Minute)
	r.want("a good one", "wants opened", "wants ended")
	stop()
	// The machine fails during each backup.
	for run := range 3 {
		if run == 1 {
			r.exec("UPDATE backup_schedule SET failure = 'interrupted', failed_at = started_at") // The next run stores that.
		}
		r.cutOff()
		stop = r.start(&movedClock{})
		time.Sleep(59 * time.Minute)
		stop()
	}
	r.want("three runs were cut off one after the other", "wants opened", "wants ended", "wants opened")
}

func alertBackupRestored(r *alertRig) {
	r.useBackups()
	r.unmount()
	stop := r.start(&movedClock{})
	time.Sleep(2 * time.Minute)
	r.want("the backup failed", "wants opened")
	stop()
	r.exec("INSERT INTO restores (id, backup_created_at, restored_at) VALUES ('00000000-0000-4000-8000-0000000000dd', $1, $1)", databaseTime(time.Now()))
	r.mount()
	defer r.start(&movedClock{})()
	time.Sleep(10 * time.Minute)
	r.want("the restored Bloom has made its first backup", "wants opened")
	time.Sleep(8 * time.Minute)
	r.want("15 minutes later", "wants opened", "wants ended")
}

// alertBackupRestoredSlowly: nobody may hear that the backup works before one is there.
func alertBackupRestoredSlowly(r *alertRig) {
	r.useBackups()
	r.unmount()
	stop := r.start(&movedClock{})
	time.Sleep(2 * time.Minute)
	stop()
	r.exec("INSERT INTO restores (id, backup_created_at, restored_at) VALUES ('00000000-0000-4000-8000-0000000000dd', $1, $1)", databaseTime(time.Now()))
	r.mount()
	r.backups.slow = 40 * time.Minute
	defer r.start(&movedClock{})()
	time.Sleep(39 * time.Minute)
	r.want("the first backup after the restore is not complete yet", "wants opened")
	time.Sleep(14 * time.Minute)
	r.want("it was good a short time ago", "wants opened")
	time.Sleep(4 * time.Minute)
	r.want("15 minutes after it", "wants opened", "wants ended")
}

func alertFirstBackup(r *alertRig) {
	r.useBackups()
	r.backups.idle = true
	stop := r.start(&movedClock{})
	time.Sleep(90 * time.Minute)
	r.want("there is no backup yet")
	stop()
	r.backups.idle = false
	defer r.start(&movedClock{})()
	time.Sleep(30 * time.Minute)
	r.want("the first one is good")
}
