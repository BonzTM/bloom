package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// maxBackupClockSkew is how far another process can be ahead. A lease that ends later
// than that after a new one comes from a wrong clock.
const maxBackupClockSkew = time.Minute

// storedBackupSchedule is the row, with the number of restores that it has handled.
type storedBackupSchedule struct {
	state           core.BackupState
	series          string
	handledRestores int64
	startedAt       *time.Time
}

// backupScheduleQueries hides which engine runs a statement.
type backupScheduleQueries interface {
	schedule(ctx context.Context) (storedBackupSchedule, error)
	restores(ctx context.Context) (int64, error)
	claim(ctx context.Context, lease core.BackupLease, now, latestExpiry time.Time) (int64, error)
	release(ctx context.Context, token string, state core.BackupState) (int64, error)
	hold(ctx context.Context, token string) (int64, error)
	confirm(ctx context.Context, seen core.BackupConfirmation) (int64, error)
	startSeries(ctx context.Context, series string) error
	deleteFiles(ctx context.Context) error
	files(ctx context.Context) ([]core.BackupFile, error)
	createFile(ctx context.Context, name string, createdAt time.Time) error
	changeFile(ctx context.Context, file core.BackupFile) (int64, error)
	deleteFile(ctx context.Context, name string) error
}

// BackupScheduleStore keeps the state of the scheduled backups and the list of their files.
type BackupScheduleStore struct {
	queries backupScheduleQueries
	write   func(ctx context.Context, work func(backupScheduleQueries) error) error
}

var (
	_ core.BackupScheduleStore = (*BackupScheduleStore)(nil)
	_ core.BackupSeriesStore   = (*BackupScheduleStore)(nil)
	_ core.BackupFileStore     = (*BackupScheduleStore)(nil)
	_ core.BackupConfirmer     = (*BackupScheduleStore)(nil)
)

// NewBackupScheduleStore returns the schedule of one engine.
func NewBackupScheduleStore(pool *sql.DB, driver config.Driver) (*BackupScheduleStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("backup schedule store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLiteBackupSchedule(pool), nil
	case config.DriverPostgres:
		return newPostgresBackupSchedule(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// BackupSchedule returns an empty schedule before the first run.
func (s *BackupScheduleStore) BackupSchedule(ctx context.Context) (core.BackupSchedule, error) {
	stored, err := s.queries.schedule(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return core.BackupSchedule{}, nil
	}
	if err != nil {
		return core.BackupSchedule{}, fmt.Errorf("get the backup schedule: %w", err)
	}
	restores, err := s.queries.restores(ctx)
	if err != nil {
		return core.BackupSchedule{}, fmt.Errorf("count the restores: %w", err)
	}
	return core.BackupSchedule{
		BackupState: stored.state, Series: stored.series, StartedAt: stored.startedAt,
		Restored: stored.series != "" && restores != stored.handledRestores,
	}, nil
}

// ClaimBackupSchedule takes the lease when it is free or ended.
func (s *BackupScheduleStore) ClaimBackupSchedule(ctx context.Context, lease core.BackupLease, now time.Time) (bool, error) {
	if !core.ValidID(lease.Token) || !lease.ExpiresAt.After(now) {
		return false, core.ErrInvalidArgument
	}
	claimed, err := s.queries.claim(ctx, lease, now, lease.ExpiresAt.Add(maxBackupClockSkew))
	if err != nil {
		return false, fmt.Errorf("claim the backup schedule: %w", err)
	}
	return claimed == 1, nil
}

// ReleaseBackupSchedule ends the lease and keeps how the run ended.
func (s *BackupScheduleStore) ReleaseBackupSchedule(ctx context.Context, token string, state core.BackupState) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	released, err := s.queries.release(ctx, token, state)
	if err != nil {
		return fmt.Errorf("release the backup schedule: %w", err)
	}
	if released == 0 {
		return core.ErrBackupLeaseLost
	}
	return nil
}

// ConfirmBackupDirectory lets the next run write into a directory without the newest file.
func (s *BackupScheduleStore) ConfirmBackupDirectory(ctx context.Context, seen core.BackupConfirmation) error {
	confirmed, err := s.queries.confirm(ctx, seen)
	if err != nil {
		return fmt.Errorf("confirm the directory of the backups: %w", err)
	}
	if confirmed == 0 {
		return core.ErrBackupDirectoryChanged
	}
	return nil
}

// StartBackupSeries begins an empty list. The files of the list before stay in the directory.
func (s *BackupScheduleStore) StartBackupSeries(ctx context.Context, token, series string) error {
	return s.leased(ctx, token, func(queries backupScheduleQueries) error {
		if err := queries.startSeries(ctx, series); err != nil {
			return fmt.Errorf("start a series of backups: %w", err)
		}
		if err := queries.deleteFiles(ctx); err != nil {
			return fmt.Errorf("empty the list of backups: %w", err)
		}
		return nil
	})
}

// BackupFiles returns the file that was written last first.
func (s *BackupScheduleStore) BackupFiles(ctx context.Context) ([]core.BackupFile, error) {
	files, err := s.queries.files(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the backups: %w", err)
	}
	return files, nil
}

// AddBackupFile records a name before the file is made.
func (s *BackupScheduleStore) AddBackupFile(ctx context.Context, token, name string, createdAt time.Time) error {
	return s.leased(ctx, token, func(queries backupScheduleQueries) error {
		if err := queries.createFile(ctx, name, createdAt); err != nil {
			return fmt.Errorf("record a backup: %w", err)
		}
		return nil
	})
}

// ChangeBackupFile stores the state, the size, and the checksum.
func (s *BackupScheduleStore) ChangeBackupFile(ctx context.Context, token string, file core.BackupFile) error {
	return s.leased(ctx, token, func(queries backupScheduleQueries) error {
		changed, err := queries.changeFile(ctx, file)
		if err == nil && changed != 1 {
			err = core.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("record that a backup is %s: %w", file.State, err)
		}
		return nil
	})
}

// ForgetBackupFile takes a file off the list.
func (s *BackupScheduleStore) ForgetBackupFile(ctx context.Context, token, name string) error {
	return s.leased(ctx, token, func(queries backupScheduleQueries) error {
		if err := queries.deleteFile(ctx, name); err != nil {
			return fmt.Errorf("forget a backup: %w", err)
		}
		return nil
	})
}

// leased locks the row first, so a process that lost the lease cannot write after the
// new owner.
func (s *BackupScheduleStore) leased(ctx context.Context, token string, work func(backupScheduleQueries) error) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	return s.write(ctx, func(queries backupScheduleQueries) error {
		held, err := queries.hold(ctx, token)
		if err != nil {
			return fmt.Errorf("check the lease of the backup: %w", err)
		}
		if held == 0 {
			return core.ErrBackupLeaseLost
		}
		return work(queries)
	})
}
