package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteDefinitionQueries struct{ q *sqlite.Queries }

func newSQLiteDefinitionSets(pool *sql.DB) *DefinitionSetStore {
	return &DefinitionSetStore{
		queries: sqliteDefinitionQueries{sqliteQueries(pool)},
		write: func(ctx context.Context, work func(definitionQueries) error) error {
			return withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
				return work(sqliteDefinitionQueries{sqlite.New(conn)})
			})
		},
	}
}

func (d sqliteDefinitionQueries) source(ctx context.Context) (core.DefinitionSourceState, error) {
	row, err := d.q.GetDefinitionSource(ctx)
	if err != nil {
		return core.DefinitionSourceState{}, err
	}
	retryAt, err := sqliteOptionalTime(row.RetryAt)
	return storedDefinitionSource(row.Address, row.Hosts, row.LoadWanted != 0, row.CurrentSetID, row.Failures, row.Failure, retryAt), err
}

func (d sqliteDefinitionQueries) claim(
	ctx context.Context, lease core.DefinitionLease, now, latestExpiry time.Time,
) (int64, error) {
	return d.q.ClaimDefinitionSource(ctx, sqlite.ClaimDefinitionSourceParams{
		LeaseToken: lease.Token, LeaseExpiresAt: sqliteNullableTime(&lease.ExpiresAt),
		Now: sqliteNullableTime(&now), LatestExpiry: sqliteNullableTime(&latestExpiry),
	})
}

func (d sqliteDefinitionQueries) release(
	ctx context.Context, token string, state core.DefinitionSourceState,
) (int64, error) {
	return d.q.ReleaseDefinitionSource(ctx, sqlite.ReleaseDefinitionSourceParams{
		LeaseToken: token, Failure: state.Failure, RetryAt: sqliteNullableTime(state.RetryAt),
		Failures: int64(state.Failures),
	})
}

func (d sqliteDefinitionQueries) createSet(ctx context.Context, set core.DefinitionSet) error {
	return d.q.CreateDefinitionSet(ctx, sqlite.CreateDefinitionSetParams{
		ID: set.ID, Address: set.Address, Version: set.Version, Sha256: set.SHA256,
		PublishedAt: sqliteNullableTime(set.Date), License: set.License, AddedAt: formatSQLiteTime(set.AddedAt),
	})
}

func (d sqliteDefinitionQueries) createDefinition(
	ctx context.Context, setID string, definition core.SiteDefinition,
) error {
	return d.q.CreateDefinition(ctx, sqlite.CreateDefinitionParams{
		SetID: setID, SiteID: definition.SiteID, Name: definition.Name, SiteType: definition.Type,
		Content: storedContent(definition), Problem: definition.Problem,
		Format: int64(definition.Format),
	})
}

func (d sqliteDefinitionQueries) use(ctx context.Context, token, setID string) (int64, error) {
	return d.q.UseDefinitionSet(ctx, sqlite.UseDefinitionSetParams{
		LeaseToken: token, SetID: sql.NullString{String: setID, Valid: true},
	})
}

func (d sqliteDefinitionQueries) deleteUnused(ctx context.Context) error {
	return d.q.DeleteUnusedDefinitionSets(ctx)
}
