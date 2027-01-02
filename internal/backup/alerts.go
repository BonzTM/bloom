package backup

import (
	"context"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// cutOffAfter leaves time for the next run, which comes about 10 minutes after Bloom
	// sees that one was cut off. When it works, nobody has to do anything.
	cutOffAfter = 15 * time.Minute
	// tooOldAfter leaves time for the run that comes at once after a long stop.
	tooOldAfter = time.Hour
)

var _ core.AlertSource = (*StatusReader)(nil)

// AlertKinds implements core.AlertSource.
func (*StatusReader) AlertKinds() []core.AlertKind { return []core.AlertKind{core.AlertBackupFails} }

// AlertCauses reports the daily backup as one cause. Without a directory there is nothing
// to report, so an alert ends without a message.
func (s *StatusReader) AlertCauses(ctx context.Context) ([]core.AlertCause, error) {
	if !s.deps.Enabled {
		return nil, nil
	}
	schedule, err := s.deps.Schedule.BackupSchedule(ctx)
	if err != nil {
		return nil, err
	}
	return []core.AlertCause{causeOf(schedule, s.deps.Clock.Now())}, nil
}

// causeOf reads the stored end of the last run. Only the age compares two times, so a
// clock that goes back hides no failure.
func causeOf(schedule core.BackupSchedule, now time.Time) core.AlertCause {
	cause := core.AlertCause{Kind: core.AlertBackupFails, Subject: "daily", Name: "Daily backup", Presence: core.AlertAbsent}
	if schedule.Restored {
		cause.Presence = core.AlertUnknown // It is about the series before the restore.
		return cause
	}
	status := statusOf(schedule, now)
	switch {
	case status.Failure == "" && status.LastGood == nil:
		// A series without a result: the first backup, also after a restore. Nobody may hear
		// that the backup works before there is one.
		cause.Presence = core.AlertUnknown
	case status.Failure == core.BackupInterrupted:
		cause.Presence, cause.After = core.AlertPresent, cutOffAfter
		if status.StartedAt != nil {
			cause.Presence = core.AlertUnknown // The next run decides.
		}
		if schedule.Failure == core.BackupInterrupted {
			status.FailedAt = schedule.FailedAt // The first one in a row: the alert counts from it.
		}
	case status.Failure != "":
		cause.Presence = core.AlertPresent
	case status.Overdue:
		cause.Presence, cause.After = core.AlertPresent, tooOldAfter
		cause.Reason, cause.Since = core.AlertReasonBackupTooOld, status.LastGood.At.Add(2*scheduleInterval)
		return cause
	}
	cause.Reason = string(status.Failure)
	if status.FailedAt != nil {
		cause.Since = *status.FailedAt
	}
	return cause
}
