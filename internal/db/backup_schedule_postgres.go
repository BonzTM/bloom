package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresBackupSchedule struct{ q *postgres.Queries }

func newPostgresBackupSchedule(pool *sql.DB) *BackupScheduleStore {
	return &BackupScheduleStore{
		queries: postgresBackupSchedule{postgres.New(pool)},
		write: func(ctx context.Context, work func(backupScheduleQueries) error) error {
			return withTransaction(ctx, pool, func(tx *sql.Tx) error {
				return work(postgresBackupSchedule{postgres.New(tx)})
			})
		},
	}
}

func (b postgresBackupSchedule) schedule(ctx context.Context) (storedBackupSchedule, error) {
	row, err := b.q.GetBackupSchedule(ctx)
	if err != nil {
		return storedBackupSchedule{}, err
	}
	return storedBackupSchedule{
		series: row.Series, handledRestores: row.HandledRestores, startedAt: pointerTime(row.StartedAt),
		state: core.BackupState{
			LastGoodAt: pointerTime(row.LastGoodAt), LastGoodSize: row.LastGoodSize, Failure: core.BackupFailure(row.Failure),
			FailedAt: pointerTime(row.FailedAt), RetryAt: pointerTime(row.RetryAt), Confirmed: row.Confirmed,
			Leftovers: int(row.Leftovers), LeftoverReason: core.BackupFailure(row.LeftoverReason),
		},
	}, nil
}

func (b postgresBackupSchedule) restores(ctx context.Context) (int64, error) {
	return b.q.CountRestores(ctx)
}

func (b postgresBackupSchedule) claim(ctx context.Context, lease core.BackupLease, now, latestExpiry time.Time) (int64, error) {
	return b.q.ClaimBackupSchedule(ctx, postgres.ClaimBackupScheduleParams{
		LeaseToken: lease.Token, LeaseExpiresAt: postgresNullableTime(&lease.ExpiresAt),
		Now: postgresNullableTime(&now), LatestExpiry: postgresNullableTime(&latestExpiry),
	})
}

func (b postgresBackupSchedule) release(ctx context.Context, token string, state core.BackupState) (int64, error) {
	return b.q.ReleaseBackupSchedule(ctx, postgres.ReleaseBackupScheduleParams{
		LeaseToken: token, LastGoodAt: postgresNullableTime(state.LastGoodAt), LastGoodSize: state.LastGoodSize, Failure: string(state.Failure),
		FailedAt: postgresNullableTime(state.FailedAt), RetryAt: postgresNullableTime(state.RetryAt), Confirmed: state.Confirmed,
		Leftovers: int64(state.Leftovers), LeftoverReason: string(state.LeftoverReason),
	})
}

func (b postgresBackupSchedule) hold(ctx context.Context, token string) (int64, error) {
	return b.q.HoldBackupSchedule(ctx, token)
}

func (b postgresBackupSchedule) confirm(ctx context.Context, seen core.BackupConfirmation) (int64, error) {
	return b.q.ConfirmBackupDirectory(ctx, postgres.ConfirmBackupDirectoryParams{Series: seen.Series, FailedAt: postgresNullableTime(&seen.FailedAt)})
}

func (b postgresBackupSchedule) startSeries(ctx context.Context, series string) error {
	return b.q.StartBackupSeries(ctx, series)
}

func (b postgresBackupSchedule) deleteFiles(ctx context.Context) error {
	return b.q.DeleteBackupFiles(ctx)
}

func (b postgresBackupSchedule) files(ctx context.Context) ([]core.BackupFile, error) {
	rows, err := b.q.ListBackupFiles(ctx)
	if err != nil {
		return nil, err
	}
	files := make([]core.BackupFile, 0, len(rows))
	for _, row := range rows {
		created := core.NormalizeTime(row.CreatedAt)
		files = append(files, core.BackupFile{
			Name: row.Name, Number: row.Number, State: core.BackupFileState(row.State),
			Size: row.Size, Checksum: row.Checksum, CreatedAt: created,
		})
	}
	return files, nil
}

func (b postgresBackupSchedule) createFile(ctx context.Context, name string, createdAt time.Time) error {
	return b.q.CreateBackupFile(ctx, postgres.CreateBackupFileParams{Name: name, CreatedAt: core.NormalizeTime(createdAt)})
}

func (b postgresBackupSchedule) changeFile(ctx context.Context, file core.BackupFile) (int64, error) {
	return b.q.ChangeBackupFile(ctx, postgres.ChangeBackupFileParams{
		State: string(file.State), Size: file.Size, Checksum: file.Checksum, Name: file.Name,
	})
}

func (b postgresBackupSchedule) deleteFile(ctx context.Context, name string) error {
	return b.q.DeleteBackupFile(ctx, name)
}
