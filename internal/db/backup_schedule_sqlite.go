package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteBackupSchedule struct{ q *sqlite.Queries }

func newSQLiteBackupSchedule(pool *sql.DB) *BackupScheduleStore {
	return &BackupScheduleStore{
		queries: sqliteBackupSchedule{sqliteQueries(pool)},
		write: func(ctx context.Context, work func(backupScheduleQueries) error) error {
			return withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
				return work(sqliteBackupSchedule{sqlite.New(conn)})
			})
		},
	}
}

func (b sqliteBackupSchedule) schedule(ctx context.Context) (storedBackupSchedule, error) {
	row, err := b.q.GetBackupSchedule(ctx)
	if err != nil {
		return storedBackupSchedule{}, err
	}
	stored := storedBackupSchedule{series: row.Series, handledRestores: row.HandledRestores}
	stored.state.Failure, stored.state.Confirmed = core.BackupFailure(row.Failure), row.Confirmed != 0
	stored.state.LastGoodSize = row.LastGoodSize
	stored.state.Leftovers, stored.state.LeftoverReason = int(row.Leftovers), core.BackupFailure(row.LeftoverReason)
	for target, value := range map[**time.Time]sql.NullString{
		&stored.state.LastGoodAt: row.LastGoodAt, &stored.state.FailedAt: row.FailedAt, &stored.state.RetryAt: row.RetryAt,
		&stored.startedAt: row.StartedAt,
	} {
		if *target, err = sqliteOptionalTime(value); err != nil {
			return storedBackupSchedule{}, err
		}
	}
	return stored, nil
}

func (b sqliteBackupSchedule) restores(ctx context.Context) (int64, error) {
	return b.q.CountRestores(ctx)
}

func (b sqliteBackupSchedule) claim(ctx context.Context, lease core.BackupLease, now, latestExpiry time.Time) (int64, error) {
	return b.q.ClaimBackupSchedule(ctx, sqlite.ClaimBackupScheduleParams{
		LeaseToken: lease.Token, LeaseExpiresAt: sqliteNullableTime(&lease.ExpiresAt),
		Now: sqliteNullableTime(&now), LatestExpiry: sqliteNullableTime(&latestExpiry),
	})
}

func (b sqliteBackupSchedule) release(ctx context.Context, token string, state core.BackupState) (int64, error) {
	return b.q.ReleaseBackupSchedule(ctx, sqlite.ReleaseBackupScheduleParams{
		LeaseToken: token, LastGoodAt: sqliteNullableTime(state.LastGoodAt), LastGoodSize: state.LastGoodSize, Failure: string(state.Failure),
		FailedAt: sqliteNullableTime(state.FailedAt), RetryAt: sqliteNullableTime(state.RetryAt), Confirmed: boolToInt64(state.Confirmed),
		Leftovers: int64(state.Leftovers), LeftoverReason: string(state.LeftoverReason),
	})
}

func (b sqliteBackupSchedule) hold(ctx context.Context, token string) (int64, error) {
	return b.q.HoldBackupSchedule(ctx, token)
}

func (b sqliteBackupSchedule) confirm(ctx context.Context, seen core.BackupConfirmation) (int64, error) {
	return b.q.ConfirmBackupDirectory(ctx, sqlite.ConfirmBackupDirectoryParams{Series: seen.Series, FailedAt: sqliteNullableTime(&seen.FailedAt)})
}

func (b sqliteBackupSchedule) startSeries(ctx context.Context, series string) error {
	return b.q.StartBackupSeries(ctx, series)
}

func (b sqliteBackupSchedule) deleteFiles(ctx context.Context) error {
	return b.q.DeleteBackupFiles(ctx)
}

func (b sqliteBackupSchedule) files(ctx context.Context) ([]core.BackupFile, error) {
	rows, err := b.q.ListBackupFiles(ctx)
	if err != nil {
		return nil, err
	}
	files := make([]core.BackupFile, 0, len(rows))
	for _, row := range rows {
		created, err := parseSQLiteTime(row.CreatedAt)
		if err != nil {
			return nil, err
		}
		files = append(files, core.BackupFile{
			Name: row.Name, Number: row.Number, State: core.BackupFileState(row.State),
			Size: row.Size, Checksum: row.Checksum, CreatedAt: created,
		})
	}
	return files, nil
}

func (b sqliteBackupSchedule) createFile(ctx context.Context, name string, createdAt time.Time) error {
	return b.q.CreateBackupFile(ctx, sqlite.CreateBackupFileParams{Name: name, CreatedAt: formatSQLiteTime(createdAt)})
}

func (b sqliteBackupSchedule) changeFile(ctx context.Context, file core.BackupFile) (int64, error) {
	return b.q.ChangeBackupFile(ctx, sqlite.ChangeBackupFileParams{
		State: string(file.State), Size: file.Size, Checksum: file.Checksum, Name: file.Name,
	})
}

func (b sqliteBackupSchedule) deleteFile(ctx context.Context, name string) error {
	return b.q.DeleteBackupFile(ctx, name)
}
