package core

import (
	"context"
	"errors"
	"time"
)

// ErrBackupLeaseLost means that another process makes the scheduled backup now.
var ErrBackupLeaseLost = errors.New("another process makes the scheduled backup")

// BackupFailure is why the last scheduled backup was not made.
type BackupFailure string

// The reasons. The first three are about the directory that the operator chose.
const (
	BackupDirectoryMissing     BackupFailure = "directory_missing"
	BackupDirectoryNotWritable BackupFailure = "directory_not_writable"
	BackupDirectoryFull        BackupFailure = "directory_full"
	// BackupLastFileMissing means that the directory can be another one than before.
	BackupLastFileMissing BackupFailure = "last_file_missing"
	// BackupInterrupted means that Bloom ended during the run.
	BackupInterrupted BackupFailure = "interrupted"
	BackupTimedOut    BackupFailure = "timed_out"
	BackupFailed      BackupFailure = "failed"
)

// BackupState is how the last scheduled backups ended.
type BackupState struct {
	LastGoodAt   *time.Time
	LastGoodSize int64
	Failure      BackupFailure
	FailedAt     *time.Time
	RetryAt      *time.Time
	// Leftovers counts the files that Bloom could not remove after the last good backup,
	// and LeftoverReason is why. They are no failure of the backup.
	Leftovers      int
	LeftoverReason BackupFailure
	// Confirmed means that the operator accepts the directory without the last file. It
	// counts for the next run only.
	Confirmed bool
}

// BackupSchedule is the stored state of the schedule.
type BackupSchedule struct {
	BackupState

	// Series is a random ID in the name of each file. It is empty before the first run.
	Series string
	// Restored means that this database was restored after the series began. The files of
	// the series can then belong to another installation too.
	Restored bool
	// StartedAt is set from the start of a run to its end. It stays when Bloom is killed.
	StartedAt *time.Time
}

// BackupFileState is what a run was about to do with a file. After a kill, the next run
// finishes it.
type BackupFileState string

// A file goes through these in this order. Only a complete one counts as a backup.
const (
	BackupFileWriting    BackupFileState = "writing"
	BackupFilePublishing BackupFileState = "publishing"
	BackupFileComplete   BackupFileState = "complete"
	BackupFileDeleting   BackupFileState = "deleting"
)

// BackupFile is one file that the schedule wrote.
type BackupFile struct {
	Name string
	// Number is the order of writing. CreatedAt is from a clock that can go back.
	Number    int64
	State     BackupFileState
	Size      int64
	Checksum  string
	CreatedAt time.Time
}

// BackupLease is the right of one process to make the scheduled backup.
type BackupLease struct {
	Token     string
	ExpiresAt time.Time
}

// BackupScheduleStore lets one process run at a time.
type BackupScheduleStore interface {
	BackupSchedule(ctx context.Context) (BackupSchedule, error)
	// ClaimBackupSchedule reports whether the caller has the lease now.
	ClaimBackupSchedule(ctx context.Context, lease BackupLease, now time.Time) (bool, error)
	ReleaseBackupSchedule(ctx context.Context, token string, state BackupState) error
}

// BackupSeriesStore keeps the list of the files. Each change needs the lease, and returns
// ErrBackupLeaseLost without it.
type BackupSeriesStore interface {
	// StartBackupSeries begins an empty list, and remembers the restores until now.
	StartBackupSeries(ctx context.Context, token, series string) error
	// BackupFiles returns the file that was written last first.
	BackupFiles(ctx context.Context) ([]BackupFile, error)
}

// BackupFileStore changes one file of the list, and needs the lease too. Nobody works with
// the directory during such a change, because a directory can hang.
type BackupFileStore interface {
	// AddBackupFile records a name before the file is made.
	AddBackupFile(ctx context.Context, token, name string, createdAt time.Time) error
	// ChangeBackupFile stores the state, the size, and the checksum.
	ChangeBackupFile(ctx context.Context, token string, file BackupFile) error
	ForgetBackupFile(ctx context.Context, token, name string) error
}

// ErrBackupDirectoryChanged means that the directory has another state than the one that
// the operator confirms.
var ErrBackupDirectoryChanged = errors.New("the state of the daily backup has changed; look at it again")

// GoodBackup is the newest one that was written and read back. Missing means that its file
// is not in the directory any more.
type GoodBackup struct {
	At      time.Time
	Size    int64
	Missing bool
}

// BackupConfirmation names the failure that the operator saw. A later one, and one of
// another installation, needs its own.
type BackupConfirmation struct {
	Series   string
	FailedAt time.Time
}

// BackupStatus is what an operator sees of the schedule.
type BackupStatus struct {
	Enabled bool
	// StartedAt is set while a run is under way.
	StartedAt *time.Time
	LastGood  *GoodBackup
	// Overdue means that the last good backup is older than two intervals.
	Overdue  bool
	Failure  BackupFailure
	FailedAt *time.Time
	RetryAt  *time.Time
	// Confirmation is set while Bloom writes nothing before the operator confirms the
	// directory.
	Confirmation *BackupConfirmation
	// Leftovers counts the old files that Bloom could not remove, and LeftoverReason is why.
	Leftovers      int
	LeftoverReason BackupFailure
}

// BackupConfirmer accepts the directory without the newest file.
type BackupConfirmer interface {
	// ConfirmBackupDirectory returns ErrBackupDirectoryChanged when the schedule does not
	// wait for exactly this, or when a run is under way.
	ConfirmBackupDirectory(ctx context.Context, seen BackupConfirmation) error
}
