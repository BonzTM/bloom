package backup

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// CheckRestore refuses what the first entry shows: a backup of another secret key, or of
// a later version.
func (r *Reader) CheckRestore(identity Identity, latestSchema int64) error {
	if r.Header.SecretKey != identity.SecretKey {
		return core.ErrRestoreWrongKey
	}
	if r.Header.Version > latestSchema {
		return fmt.Errorf("%w (schema %d, and this version has %d)", core.ErrRestoreLaterVersion, r.Header.Version, latestSchema)
	}
	return nil
}

// Restore fills an unused database with the records of a backup.
func (r *Reader) Restore(ctx context.Context, target core.BackupTarget, clock core.Clock) (core.Restore, error) {
	id, err := core.NewID()
	if err != nil {
		return core.Restore{}, fmt.Errorf("make the ID of the restore: %w", err)
	}
	restore := core.Restore{ID: id, BackupCreatedAt: r.Header.CreatedAt, RestoredAt: clock.Now()}
	err = target.Restore(ctx, r.Header.BackupSchema, restore, func(add core.AddRecord) error { return r.ReadRecords(ctx, add) })
	if err != nil {
		return core.Restore{}, fmt.Errorf("restore the backup: %w", err)
	}
	return restore, nil
}
