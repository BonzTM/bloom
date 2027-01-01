package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// Both functions are for an insert that names a media server. The result is
// core.ErrNotFound when nobody has that server, or it was deleted since the caller
// looked. Each other failure stays as it is, also one about another record.

// postgresServerError reads which reference failed. Nothing can be asked afterwards,
// because PostgreSQL refuses more work in the same transaction.
func postgresServerError(err error) error {
	failed, ok := errors.AsType[*pgconn.PgError](err)
	if ok && failed.Code == postgresForeignKeyViolation && strings.HasSuffix(failed.ConstraintName, "_media_server_id_fkey") {
		return core.ErrNotFound
	}
	return err
}

// sqliteServerError looks the server up, because SQLite does not say which reference
// failed.
func sqliteServerError(ctx context.Context, q *sqlite.Queries, serverID string, err error) error {
	if !isSQLiteForeignKey(err) {
		return err
	}
	if _, lookupErr := q.GetMediaServer(ctx, serverID); errors.Is(lookupErr, sql.ErrNoRows) {
		return core.ErrNotFound
	}
	return err
}
