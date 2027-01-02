package backup_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

// storedSchedule is a schedule as the database has it.
type storedSchedule struct {
	core.BackupScheduleStore
	core.BackupSeriesStore

	schedule core.BackupSchedule
	confirms int
	// forgotten is true after the operator confirmed a directory without the newest file.
	forgotten bool
}

func (s *storedSchedule) BackupSchedule(context.Context) (core.BackupSchedule, error) {
	return s.schedule, nil
}

func (s *storedSchedule) BackupFiles(context.Context) ([]core.BackupFile, error) {
	files := []core.BackupFile{{Name: "begun", State: core.BackupFileWriting, CreatedAt: moment}}
	if s.schedule.LastGoodAt != nil && !s.forgotten {
		files = append(files, core.BackupFile{Name: "newest", State: core.BackupFileComplete, CreatedAt: *s.schedule.LastGoodAt})
	}
	return files, nil
}

func (s *storedSchedule) ConfirmBackupDirectory(context.Context, core.BackupConfirmation) error {
	s.confirms++
	return nil
}

// OP-13: the page says that the schedule is off, or why it fails.
func TestStatusOfTheSchedule(t *testing.T) {
	t.Parallel()
	ago := func(age time.Duration) *time.Time { at := moment.Add(-age); return &at }
	failed := core.BackupState{LastGoodAt: ago(49 * time.Hour), LastGoodSize: 42, Failure: core.BackupDirectoryFull, FailedAt: ago(time.Minute), RetryAt: ago(-time.Hour)}
	missing := core.BackupState{LastGoodAt: ago(25 * time.Hour), LastGoodSize: 42, Failure: core.BackupLastFileMissing, FailedAt: ago(time.Minute), RetryAt: ago(-time.Hour)}
	confirmed := missing
	confirmed.Confirmed = true
	good := func(age time.Duration) *core.GoodBackup { return &core.GoodBackup{At: *ago(age), Size: 42} }
	gone := good(25 * time.Hour)
	gone.Missing = true
	for name, test := range map[string]struct {
		schedule core.BackupSchedule
		want     core.BackupStatus
	}{
		"before the first run": {core.BackupSchedule{}, core.BackupStatus{Enabled: true}},
		"a good backup, two days old": {
			core.BackupSchedule{LastGoodAt: ago(48 * time.Hour), LastGoodSize: 42},
			core.BackupStatus{Enabled: true, LastGood: good(48 * time.Hour)},
		},
		"a failure, and the last good one is too old": {core.BackupSchedule{BackupState: failed}, core.BackupStatus{
			Enabled: true, LastGood: good(49 * time.Hour), Overdue: true, Failure: failed.Failure, FailedAt: failed.FailedAt, RetryAt: failed.RetryAt,
		}},
		"a run after a failure": {core.BackupSchedule{BackupState: failed, StartedAt: ago(49 * time.Minute)}, core.BackupStatus{
			Enabled: true, StartedAt: ago(49 * time.Minute), LastGood: good(49 * time.Hour), Overdue: true,
			Failure: failed.Failure, FailedAt: failed.FailedAt, RetryAt: failed.RetryAt,
		}},
		"a run that was cut off": {
			core.BackupSchedule{LastGoodAt: ago(25 * time.Hour), LastGoodSize: 42, StartedAt: ago(50 * time.Minute)},
			core.BackupStatus{Enabled: true, LastGood: good(25 * time.Hour), Failure: core.BackupInterrupted, FailedAt: ago(50 * time.Minute)},
		},
		"a run that began before the clock was corrected": {
			core.BackupSchedule{StartedAt: ago(-90 * 24 * time.Hour)},
			core.BackupStatus{Enabled: true, Failure: core.BackupInterrupted, FailedAt: ago(-90 * 24 * time.Hour)},
		},
		"old files that stay": {
			core.BackupSchedule{LastGoodAt: ago(time.Hour), LastGoodSize: 42, Leftovers: 2, LeftoverReason: core.BackupDirectoryNotWritable},
			core.BackupStatus{Enabled: true, LastGood: good(time.Hour), Leftovers: 2, LeftoverReason: core.BackupDirectoryNotWritable},
		},
		"another volume": {core.BackupSchedule{BackupState: missing, Series: "series"}, core.BackupStatus{
			Enabled: true, LastGood: gone, Failure: missing.Failure, FailedAt: missing.FailedAt, RetryAt: missing.RetryAt,
			Confirmation: &core.BackupConfirmation{Series: "series", FailedAt: *missing.FailedAt},
		}},
		"another volume, confirmed": {core.BackupSchedule{BackupState: confirmed}, core.BackupStatus{
			Enabled: true, LastGood: gone, Failure: missing.Failure, FailedAt: missing.FailedAt, RetryAt: missing.RetryAt,
		}},
		"after a restore": {core.BackupSchedule{BackupState: failed, Restored: true, StartedAt: ago(time.Hour)}, core.BackupStatus{Enabled: true}},
	} {
		got := statusFrom(t, &storedSchedule{schedule: test.schedule}, true)
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
	forgotten := &storedSchedule{schedule: core.BackupSchedule{BackupState: failed}, forgotten: true}
	if got := statusFrom(t, forgotten, true).LastGood; got == nil || !got.Missing || got.Size != 42 {
		t.Errorf("after the list lost the last good backup: %+v", got)
	}
	off := &storedSchedule{schedule: core.BackupSchedule{BackupState: failed}}
	if got := statusFrom(t, off, false); !reflect.DeepEqual(got, core.BackupStatus{}) {
		t.Errorf("without a directory: %+v", got)
	}
}

func statusFrom(t *testing.T, stored *storedSchedule, enabled bool) core.BackupStatus {
	t.Helper()
	reader, err := backup.NewStatusReader(backup.StatusDependencies{
		Enabled: enabled, Schedule: stored, Series: stored, Confirm: stored, Clock: testutil.NewFakeClock(moment),
	})
	if err != nil {
		t.Fatal(err)
	}
	status, err := reader.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = reader.ConfirmDirectory(t.Context(), core.BackupConfirmation{Series: "series", FailedAt: moment})
	if waits := status.Confirmation != nil; waits != (err == nil) || waits != (stored.confirms == 1) || !waits && !errors.Is(err, core.ErrBackupDirectoryChanged) {
		t.Errorf("ConfirmDirectory = %v, with %d writes, and the schedule waits: %t", err, stored.confirms, waits)
	}
	return status
}
