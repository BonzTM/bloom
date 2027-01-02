package backup

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// StatusDependencies are what a person sees of the schedule.
type StatusDependencies struct {
	// Enabled is false when the operator chose no directory.
	Enabled  bool
	Schedule core.BackupScheduleStore
	Series   core.BackupSeriesStore
	Confirm  core.BackupConfirmer
	Clock    core.Clock
}

// StatusReader tells how the scheduled backups go. It looks only into the database, so it
// also answers while the directory hangs.
type StatusReader struct{ deps StatusDependencies }

// NewStatusReader validates dependencies.
func NewStatusReader(deps StatusDependencies) (*StatusReader, error) {
	if deps.Schedule == nil || deps.Series == nil || deps.Confirm == nil || deps.Clock == nil {
		return nil, errors.New("backup status: all dependencies are required")
	}
	return &StatusReader{deps: deps}, nil
}

// Status is the schedule as it is now.
func (s *StatusReader) Status(ctx context.Context) (core.BackupStatus, error) {
	if !s.deps.Enabled {
		return core.BackupStatus{}, nil
	}
	schedule, err := s.deps.Schedule.BackupSchedule(ctx)
	if err != nil {
		return core.BackupStatus{}, err
	}
	if schedule.Restored {
		return core.BackupStatus{Enabled: true}, nil // The rest is about the series before.
	}
	status := statusOf(schedule, s.deps.Clock.Now())
	if status.LastGood != nil && !status.LastGood.Missing {
		if status.LastGood.Missing, err = s.forgotten(ctx, status.LastGood.At); err != nil {
			return core.BackupStatus{}, err
		}
	}
	return status, nil
}

// ConfirmDirectory accepts a directory without the newest backup, in the state that the
// operator saw.
func (s *StatusReader) ConfirmDirectory(ctx context.Context, seen core.BackupConfirmation) error {
	status, err := s.Status(ctx)
	if err != nil {
		return err
	}
	if status.Confirmation == nil {
		return core.ErrBackupDirectoryChanged
	}
	return s.deps.Confirm.ConfirmBackupDirectory(ctx, seen)
}

// forgotten tells whether the list has the last good backup no more. That is so after the
// operator confirmed a directory without it.
func (s *StatusReader) forgotten(ctx context.Context, good time.Time) (bool, error) {
	files, err := s.deps.Series.BackupFiles(ctx)
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(files, func(file core.BackupFile) bool {
		return file.State == core.BackupFileComplete && file.CreatedAt.Equal(good)
	}), nil
}

func statusOf(schedule core.BackupSchedule, now time.Time) core.BackupStatus {
	status := core.BackupStatus{
		Enabled: true, Failure: schedule.Failure, FailedAt: schedule.FailedAt, RetryAt: schedule.RetryAt,
		Leftovers: schedule.Leftovers, LeftoverReason: schedule.LeftoverReason,
	}
	missing := schedule.Failure == core.BackupLastFileMissing
	if missing && !schedule.Confirmed && schedule.FailedAt != nil && schedule.StartedAt == nil {
		status.Confirmation = &core.BackupConfirmation{Series: schedule.Series, FailedAt: *schedule.FailedAt}
	}
	if schedule.LastGoodAt != nil {
		status.LastGood = &core.GoodBackup{At: *schedule.LastGoodAt, Size: schedule.LastGoodSize, Missing: missing}
		status.Overdue = now.Sub(*schedule.LastGoodAt) > 2*scheduleInterval
	}
	switch started := schedule.StartedAt; {
	case started == nil:
	case now.Sub(*started) < scheduleRunLimit && started.Sub(now) < scheduleRetry: // Not after a wrong clock.
		status.StartedAt = started
	default: // Bloom ended during the run, and no later run has begun yet.
		status.Failure, status.FailedAt, status.RetryAt = core.BackupInterrupted, started, nil
	}
	return status
}
