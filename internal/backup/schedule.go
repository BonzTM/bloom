package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	scheduleInterval = 24 * time.Hour
	// keptFiles is how many scheduled backups stay (OP-12 in spec 0006).
	keptFiles = 14
	// scheduleRetry is the time after a failure until the next try.
	scheduleRetry    = time.Hour
	schedulePassTime = time.Minute
	// scheduleLease outlives a run. After a kill, the next run comes when it has ended.
	scheduleLease    = time.Hour
	scheduleRunLimit = 50 * time.Minute
	// scheduleUnwindTime is how long a run may take to end after its limit or a stop.
	scheduleUnwindTime = 2 * time.Second
	// scheduleReleaseLimit bounds the last write after a run or a stop.
	scheduleReleaseLimit = 5 * time.Second
	fileTime             = "2006-01-02T150405Z"
)

// Maker writes one complete backup.
type Maker interface {
	WriteBackup(ctx context.Context, out io.Writer) error
}

// ScheduleDependencies are what the schedule uses.
type ScheduleDependencies struct {
	// Directory is where the operator wants the files.
	Directory string
	Maker     Maker
	Schedule  core.BackupScheduleStore
	Series    core.BackupSeriesStore
	Files     core.BackupFileStore
	Clock     core.Clock
	Logger    *slog.Logger
	// OpenFolder and RunLimit are for tests. Without them, Bloom opens the directory of
	// the operating system, and a run has at most 50 minutes.
	OpenFolder func(path string) (Folder, error)
	RunLimit   time.Duration
}

// Schedule writes a backup every day, and keeps the newest ones.
type Schedule struct {
	deps ScheduleDependencies
	// hanging is true while a run that was given up still waits for the directory.
	hanging atomic.Bool
}

// NewSchedule validates dependencies and returns a stopped schedule.
func NewSchedule(deps ScheduleDependencies) (*Schedule, error) {
	if deps.Directory == "" || deps.Maker == nil || deps.Schedule == nil || deps.Series == nil || deps.Files == nil ||
		deps.Clock == nil || deps.Logger == nil {
		return nil, errors.New("backup schedule: all dependencies are required")
	}
	if deps.OpenFolder == nil {
		deps.OpenFolder = openFolder
	}
	if deps.RunLimit == 0 {
		deps.RunLimit = scheduleRunLimit
	}
	return &Schedule{deps: deps}, nil
}

// Run looks every minute whether a backup is due, until its context ends.
func (s *Schedule) Run(ctx context.Context) error {
	ticker := time.NewTicker(schedulePassTime)
	defer ticker.Stop()
	for {
		if err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.deps.Logger.WarnContext(ctx, "scheduled backup pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// RunOnce makes a backup when one is due and no other process makes it. While an earlier
// run of this process still hangs, it begins no second one.
func (s *Schedule) RunOnce(ctx context.Context) error {
	if s.hanging.Load() {
		return nil
	}
	schedule, err := s.deps.Schedule.BackupSchedule(ctx)
	if err != nil || !due(schedule, s.deps.Clock.Now()) {
		return err
	}
	token, err := core.NewID()
	if err != nil {
		return fmt.Errorf("make a lease: %w", err)
	}
	now := s.deps.Clock.Now()
	claimed, err := s.deps.Schedule.ClaimBackupSchedule(ctx, core.BackupLease{Token: token, ExpiresAt: now.Add(scheduleLease)}, now)
	if err != nil || !claimed {
		return err
	}
	state, err := s.runLeased(ctx, token, schedule.StartedAt)
	if err != nil {
		return err // The lease ends by itself.
	}
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), scheduleReleaseLimit)
	defer cancel()
	return s.deps.Schedule.ReleaseBackupSchedule(closing, token, state)
}

// due tells whether a run has something to do.
func due(schedule core.BackupSchedule, now time.Time) bool {
	if schedule.Restored {
		return true
	}
	if schedule.RetryAt != nil && schedule.RetryAt.After(now) && schedule.RetryAt.Before(now.Add(2*scheduleRetry)) {
		return false
	}
	return schedule.LastGoodAt == nil || !recent(*schedule.LastGoodAt, now)
}

// recent is false for a time in the future, which comes from a wrong clock.
func recent(good, now time.Time) bool {
	age := now.Sub(good)
	return age < scheduleInterval && age >= -scheduleRetry
}

// runLeased returns the state after the run. An error means that the state is not known,
// or that another process has the lease.
func (s *Schedule) runLeased(ctx context.Context, token string, cutOff *time.Time) (core.BackupState, error) {
	// Another process can have ended its run between the first look and the lease.
	schedule, err := s.deps.Schedule.BackupSchedule(ctx)
	if err != nil {
		return core.BackupState{}, err
	}
	now := s.deps.Clock.Now()
	if !due(schedule, now) {
		return schedule.BackupState, nil
	}
	switch {
	case schedule.Restored:
		schedule.BackupState = core.BackupState{} // It tells of the series before.
	case cutOff != nil:
		s.deps.Logger.WarnContext(ctx, "Bloom ended during the last scheduled backup; it is made again")
		schedule.Failure, schedule.FailedAt = core.BackupInterrupted, cutOff
	}
	end := s.runLimited(ctx, token, schedule)
	switch {
	case errors.Is(end.err, core.ErrBackupLeaseLost):
		return core.BackupState{}, end.err
	case end.good == nil && ctx.Err() != nil:
		return schedule.BackupState, nil //nolint:nilerr // Bloom stops. That is no failure of the backup.
	}
	state := schedule.BackupState
	if end.good != nil {
		state = core.BackupState{
			LastGoodAt: &end.good.CreatedAt, LastGoodSize: end.good.Size, Leftovers: state.Leftovers, LeftoverReason: state.LeftoverReason,
		}
	} else {
		state.Confirmed = false // The directory can be another one until the next run.
		failed := s.deps.Clock.Now()
		retry := failed.Add(scheduleRetry)
		state.Failure, state.FailedAt, state.RetryAt = failureOf(end.err), &failed, &retry
		s.deps.Logger.ErrorContext(ctx, "the scheduled backup failed", "reason", string(state.Failure), "error", end.err)
	}
	if ctx.Err() == nil && end.looked {
		state.Leftovers, state.LeftoverReason, err = s.countLeftovers(ctx, end.leftover)
	}
	return state, err
}

// countLeftovers tells what the operator has to look at. Files that wait for their turn
// without a failure are not it.
func (s *Schedule) countLeftovers(ctx context.Context, reason error) (int, core.BackupFailure, error) {
	if reason == nil {
		return 0, "", nil
	}
	files, err := s.deps.Series.BackupFiles(ctx)
	if err != nil {
		return 0, "", err
	}
	count := 0
	for _, file := range files {
		if file.State != core.BackupFileComplete {
			count++
		}
	}
	return count, failureOf(reason), nil
}

// runEnd is what a run has done. good is set when there is a new or a recent backup, also
// when the run did not end after that.
type runEnd struct {
	good *core.BackupFile
	err  error
	// looked is true when Bloom tried to remove old files, and leftover says why it could
	// not remove one.
	looked   bool
	leftover error
}

// runLimited gives the run up after its limit, and when Bloom stops. Nothing can cancel a
// call that hangs in the operating system, so the run then goes on alone until the call
// returns, and ends before its next step.
func (s *Schedule) runLimited(ctx context.Context, token string, schedule core.BackupSchedule) runEnd {
	limited, cancel := context.WithTimeout(ctx, s.deps.RunLimit)
	defer cancel()
	made, done := make(chan *core.BackupFile, 1), make(chan runEnd, 1)
	s.hanging.Store(true)
	go func() {
		end := s.run(limited, token, schedule, made)
		s.hanging.Store(false) // Before the result, so that the next look begins a run.
		done <- end
	}()
	select {
	case end := <-done:
		return end
	case <-limited.Done():
	}
	select {
	case end := <-done:
		return end
	case <-time.After(scheduleUnwindTime):
	}
	hangs := fmt.Errorf("the directory for backups does not answer: %w", limited.Err())
	select {
	case good := <-made:
		return runEnd{good: good, looked: true, leftover: hangs}
	default:
		return runEnd{err: hangs}
	}
}

// run writes the backup that is due, and only then removes old files. made gets the
// backup as soon as it is complete.
func (s *Schedule) run(ctx context.Context, token string, schedule core.BackupSchedule, made chan<- *core.BackupFile) (end runEnd) {
	var err error
	if schedule.Series == "" || schedule.Restored {
		if schedule.Series, err = s.startSeries(ctx, token); err != nil {
			return runEnd{err: err}
		}
	}
	folder, err := s.deps.OpenFolder(s.deps.Directory)
	if err != nil {
		return runEnd{err: fmt.Errorf("open the directory for backups: %w", err)}
	}
	defer func() {
		if closeErr := folder.Close(); closeErr != nil {
			s.deps.Logger.WarnContext(ctx, "close the directory for backups", "error", closeErr)
		}
	}()
	files := &filesOfRun{deps: s.deps, dir: &directory{folder: folder}, token: token}
	last, err := files.settle(ctx, schedule.Confirmed)
	if err != nil {
		return runEnd{err: err}
	}
	if last == nil || !recent(last.CreatedAt, s.deps.Clock.Now()) {
		if last, err = files.add(ctx, schedule.Series); err == nil {
			s.deps.Logger.InfoContext(ctx, "scheduled backup written", "file", last.Name, "bytes", last.Size)
		}
	}
	end = runEnd{err: err, looked: true}
	if err == nil {
		end.good = last
		made <- last
	}
	if errors.Is(err, core.ErrBackupLeaseLost) || ctx.Err() != nil {
		return end
	}
	// Also after a failure: a full directory needs the room.
	if err = files.removeOld(ctx); err != nil && files.leftover == nil {
		files.leftover = err
	}
	end.leftover = files.leftover
	return end
}

// startSeries begins with no file. Those of the series before can belong to another
// installation too, after a restore, so nobody deletes them.
func (s *Schedule) startSeries(ctx context.Context, token string) (string, error) {
	id, err := core.NewID()
	if err != nil {
		return "", fmt.Errorf("make a series: %w", err)
	}
	series := strings.ReplaceAll(id, "-", "")
	if err := s.deps.Series.StartBackupSeries(ctx, token, series); err != nil {
		return "", err
	}
	s.deps.Logger.InfoContext(ctx, "a new series of scheduled backups begins", "series", series)
	return series, nil
}
