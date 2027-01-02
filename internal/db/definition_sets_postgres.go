package db

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresDefinitionQueries struct{ q *postgres.Queries }

func newPostgresDefinitionSets(pool *sql.DB) *DefinitionSetStore {
	return &DefinitionSetStore{
		queries: postgresDefinitionQueries{postgres.New(pool)},
		write: func(ctx context.Context, work func(definitionQueries) error) error {
			return withTransaction(ctx, pool, func(tx *sql.Tx) error {
				return work(postgresDefinitionQueries{postgres.New(tx)})
			})
		},
	}
}

func (d postgresDefinitionQueries) source(ctx context.Context) (core.DefinitionSourceState, error) {
	row, err := d.q.GetDefinitionSource(ctx)
	if err != nil {
		return core.DefinitionSourceState{}, err
	}
	return storedDefinitionSource(
		row.Address, row.Hosts, row.LoadWanted, row.CurrentSetID, int64(row.Failures), row.Failure, pointerTime(row.RetryAt),
	), nil
}

func (d postgresDefinitionQueries) claim(
	ctx context.Context, lease core.DefinitionLease, now, latestExpiry time.Time,
) (int64, error) {
	return d.q.ClaimDefinitionSource(ctx, postgres.ClaimDefinitionSourceParams{
		LeaseToken: lease.Token, LeaseExpiresAt: postgresNullableTime(&lease.ExpiresAt),
		Now: postgresNullableTime(&now), LatestExpiry: postgresNullableTime(&latestExpiry),
	})
}

func (d postgresDefinitionQueries) release(
	ctx context.Context, token string, state core.DefinitionSourceState,
) (int64, error) {
	return d.q.ReleaseDefinitionSource(ctx, postgres.ReleaseDefinitionSourceParams{
		LeaseToken: token, Failure: state.Failure, RetryAt: postgresNullableTime(state.RetryAt),
		Failures: int32(state.Failures), //nolint:gosec // One try each minute at most.
	})
}

func (d postgresDefinitionQueries) createSet(ctx context.Context, set core.DefinitionSet) error {
	return d.q.CreateDefinitionSet(ctx, postgres.CreateDefinitionSetParams{
		ID: set.ID, Address: set.Address, Version: set.Version, Sha256: set.SHA256,
		PublishedAt: postgresNullableTime(set.Date), License: set.License, AddedAt: core.NormalizeTime(set.AddedAt),
	})
}

func (d postgresDefinitionQueries) createDefinition(
	ctx context.Context, setID string, definition core.SiteDefinition,
) error {
	return d.q.CreateDefinition(ctx, postgres.CreateDefinitionParams{
		SetID: setID, SiteID: definition.SiteID, Name: definition.Name, SiteType: definition.Type,
		Content: storedContent(definition), Problem: definition.Problem,
		Format: int32(definition.Format), //nolint:gosec // The reader knows two formats.
	})
}

func (d postgresDefinitionQueries) use(ctx context.Context, token, setID string) (int64, error) {
	return d.q.UseDefinitionSet(ctx, postgres.UseDefinitionSetParams{
		LeaseToken: token, SetID: sql.NullString{String: setID, Valid: true},
	})
}

func (d postgresDefinitionQueries) deleteUnused(ctx context.Context) error {
	return d.q.DeleteUnusedDefinitionSets(ctx)
}

func (d postgresDefinitionQueries) state(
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
	source := storedDefinitionSource(
		first.SourceAddress, first.Hosts, first.LoadWanted, first.CurrentSetID, int64(first.Failures), first.Failure, pointerTime(first.RetryAt),
	)
	if !first.CurrentSetID.Valid {
		return source, nil, nil
	}
	summary := &core.DefinitionSetSummary{
		Set: core.DefinitionSet{
			ID: first.CurrentSetID.String, Address: first.Address.String, Version: first.Version.String, SHA256: first.Sha256.String,
			License: first.License.String, Date: pointerTime(first.PublishedAt), AddedAt: core.NormalizeTime(first.AddedAt.Time),
		},
		Definitions: int(first.Definitions), Unreadable: int(first.Unreadable),
	}
	for _, row := range rows {
		if row.SiteID.Valid {
			summary.Problems = append(summary.Problems, core.DefinitionProblem{SiteID: row.SiteID.String, Problem: row.Problem.String})
		}
	}
	return source, summary, nil
}

func (d postgresDefinitionQueries) setSource(ctx context.Context, address, hosts string) error {
	return d.q.SetDefinitionSource(ctx, postgres.SetDefinitionSourceParams{Address: address, Hosts: hosts})
}

func (d postgresDefinitionQueries) retry(ctx context.Context) error {
	return d.q.RetryDefinitionSource(ctx)
}

func (d postgresDefinitionQueries) useUploaded(ctx context.Context, setID string) error {
	return d.q.UseUploadedDefinitionSet(ctx, sql.NullString{String: setID, Valid: true})
}

func (d postgresDefinitionQueries) definitions(
	ctx context.Context, setID, afterSiteID string, pageSize int,
) ([]core.SiteDefinition, error) {
	rows, err := d.q.ListDefinitions(ctx, postgres.ListDefinitionsParams{
		SetID: setID, AfterSiteID: afterSiteID,
		PageSize: int32(min(pageSize, math.MaxInt32)), //nolint:gosec // The line has the bound.
	})
	page := make([]core.SiteDefinition, 0, len(rows))
	for _, row := range rows {
		page = append(page, core.SiteDefinition{
			SiteID: row.SiteID, Name: row.Name, Type: row.SiteType, Format: int(row.Format), Content: row.Content, Problem: row.Problem,
		})
	}
	return page, err
}

func (d postgresDefinitionQueries) definition(ctx context.Context, setID, siteID string) (core.SiteDefinition, error) {
	row, err := d.q.GetDefinition(ctx, postgres.GetDefinitionParams{SetID: setID, SiteID: siteID})
	return core.SiteDefinition{
		SiteID: row.SiteID, Name: row.Name, Type: row.SiteType, Format: int(row.Format), Content: row.Content, Problem: row.Problem,
	}, err
}
