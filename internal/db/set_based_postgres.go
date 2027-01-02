package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/db/postgres"
)

// readSetBased is for a read that goes through a whole library or its history. Right after a sync,
// an import, or a restore, PostgreSQL has no statistics about these rows yet. It then expects a
// few, and joins them one by one, which takes minutes for a large library. The settings hold for
// this transaction alone. It has one connection, and gives it back on each way out.
func readSetBased[T any](ctx context.Context, pool *sql.DB, read func(*postgres.Queries) (T, error)) (result T, err error) {
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, fmt.Errorf("begin a set-based read: %w", err)
	}
	// There is nothing to commit. The end of ctx can have ended the transaction before.
	defer func() {
		if rollbackErr := tx.Rollback(); err == nil && rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = fmt.Errorf("end a set-based read: %w", rollbackErr)
		}
	}()
	q := postgres.New(tx)
	if err = q.PreferSetBasedPlans(ctx); err != nil {
		return result, fmt.Errorf("choose set-based plans: %w", err)
	}
	return read(q)
}
