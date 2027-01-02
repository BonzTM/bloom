package db

import (
	"context"
	"database/sql"
	"errors"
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
	retryAt, retryErr := sqliteOptionalTime(row.RetryAt)
	nextLookAt, lookErr := sqliteOptionalTime(row.NextLookAt)
	state := storedDefinitionSource(row.Address, row.Hosts, row.LoadWanted != 0, row.CurrentSetID, row.Failures, row.Failure, retryAt)
	state.SetAddress, state.SetSHA256, state.SkippedSHA256, state.NextLookAt = row.SetAddress.String, row.SetSha256.String, row.SkippedSha256, nextLookAt
	return state, errors.Join(retryErr, lookErr)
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

func (d sqliteDefinitionQueries) use(ctx context.Context, token string, set core.DefinitionSet) (int64, error) {
	return d.q.UseDefinitionSet(ctx, sqlite.UseDefinitionSetParams{
		LeaseToken: token, SetID: sql.NullString{String: set.ID, Valid: true}, NextLookAt: sqliteNullableTime(set.NextLookAt),
	})
}

func (d sqliteDefinitionQueries) deleteUnused(ctx context.Context) error {
	return d.q.DeleteUnusedDefinitionSets(ctx)
}

func (d sqliteDefinitionQueries) state(
	ctx context.Context, problems int,
) (core.DefinitionSourceState, *core.DefinitionSetSummary, error) {
	rows, err := d.q.GetDefinitionState(ctx, int64(problems))
	if err == nil && len(rows) == 0 {
		err = sql.ErrNoRows
	}
	if err != nil {
		return core.DefinitionSourceState{}, nil, err
	}
	first := rows[0]
	retryAt, retryErr := sqliteOptionalTime(first.RetryAt)
	source := storedDefinitionSource(first.SourceAddress, first.Hosts, first.LoadWanted != 0, first.CurrentSetID, first.Failures, first.Failure, retryAt)
	nextLookAt, lookErr := sqliteOptionalTime(first.NextLookAt)
	source.NextLookAt, retryErr = nextLookAt, errors.Join(retryErr, lookErr)
	if !first.CurrentSetID.Valid {
		return source, nil, retryErr
	}
	published, publishedErr := sqliteOptionalTime(first.PublishedAt)
	added, addedErr := parseSQLiteTime(first.AddedAt.String)
	summary := &core.DefinitionSetSummary{
		Set: core.DefinitionSet{
			ID: first.CurrentSetID.String, Address: first.Address.String, Version: first.Version.String, SHA256: first.Sha256.String,
			License: first.License.String, Date: published, AddedAt: added,
		},
		Definitions: int(first.Definitions), Unreadable: int(first.Unreadable),
	}
	for _, row := range rows {
		if row.SiteID.Valid {
			summary.Problems = append(summary.Problems, core.DefinitionProblem{SiteID: row.SiteID.String, Problem: row.Problem.String})
		}
	}
	return source, summary, errors.Join(retryErr, publishedErr, addedErr)
}

func (d sqliteDefinitionQueries) setSource(ctx context.Context, address, hosts string) error {
	return d.q.SetDefinitionSource(ctx, sqlite.SetDefinitionSourceParams{Address: address, Hosts: hosts})
}

func (d sqliteDefinitionQueries) retry(ctx context.Context) error {
	return d.q.RetryDefinitionSource(ctx)
}

func (d sqliteDefinitionQueries) useUploaded(ctx context.Context, setID string) error {
	return d.q.UseUploadedDefinitionSet(ctx, sql.NullString{String: setID, Valid: true})
}

func (d sqliteDefinitionQueries) definitions(
	ctx context.Context, setID, afterSiteID string, pageSize int,
) ([]core.SiteDefinition, error) {
	rows, err := d.q.ListDefinitions(ctx, sqlite.ListDefinitionsParams{
		SetID: setID, AfterSiteID: afterSiteID,
		PageSize: int64(pageSize),
	})
	page := make([]core.SiteDefinition, 0, len(rows))
	for _, row := range rows {
		page = append(page, core.SiteDefinition{
			SiteID: row.SiteID, Name: row.Name, Type: row.SiteType, Format: int(row.Format), Content: row.Content, Problem: row.Problem,
		})
	}
	return page, err
}

func (d sqliteDefinitionQueries) definition(ctx context.Context, setID, siteID string) (core.SiteDefinition, error) {
	row, err := d.q.GetDefinition(ctx, sqlite.GetDefinitionParams{SetID: setID, SiteID: siteID})
	return core.SiteDefinition{
		SiteID: row.SiteID, Name: row.Name, Type: row.SiteType, Format: int(row.Format), Content: row.Content, Problem: row.Problem,
	}, err
}

func (d sqliteDefinitionQueries) setBefore(ctx context.Context) (core.DefinitionSetBefore, error) {
	row, err := d.q.GetDefinitionSetBefore(ctx)
	if err != nil {
		return core.DefinitionSetBefore{}, err
	}
	published, publishedErr := sqliteOptionalTime(row.PublishedAt)
	added, addedErr := parseSQLiteTime(row.AddedAt)
	return core.DefinitionSetBefore{Sites: int(row.Sites), Set: core.DefinitionSet{
		ID: row.ID, Address: row.Address, Version: row.Version, SHA256: row.Sha256, License: row.License, Date: published, AddedAt: added,
	}}, errors.Join(publishedErr, addedErr)
}

func (d sqliteDefinitionQueries) useBefore(ctx context.Context, setID string) (int64, error) {
	return d.q.UseDefinitionSetBefore(ctx, sql.NullString{String: setID, Valid: true})
}

func (d sqliteDefinitionQueries) keep(ctx context.Context, token string, nextLook time.Time) (int64, error) {
	return d.q.KeepDefinitionSet(ctx, sqlite.KeepDefinitionSetParams{LeaseToken: token, NextLookAt: sqliteNullableTime(&nextLook)})
}
