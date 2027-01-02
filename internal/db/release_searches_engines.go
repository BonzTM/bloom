package db

import (
	"context"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type postgresReleaseQueries struct{ q *postgres.Queries }

func (r postgresReleaseQueries) takeTurn(ctx context.Context, accountID string) error {
	_, err := r.q.LockProblemAccount(ctx, accountID)
	return turnOfAccount(err)
}

func (r postgresReleaseQueries) running(ctx context.Context, accountID string, now time.Time) (int64, error) {
	return r.q.CountRunningReleaseSearches(ctx, postgres.CountRunningReleaseSearchesParams{AccountID: accountID, NowAt: now})
}

func (r postgresReleaseQueries) create(ctx context.Context, search core.ReleaseSearch, query string) error {
	return r.q.CreateReleaseSearch(ctx, postgres.CreateReleaseSearchParams{
		ID: search.ID, AccountID: search.AccountID, Query: query,
		CreatedAt: core.NormalizeTime(search.CreatedAt), EndsAt: core.NormalizeTime(search.EndsAt),
	})
}

func (r postgresReleaseQueries) addSite(ctx context.Context, searchID string, site core.ReleaseSearchSite) error {
	return r.q.AddReleaseSearchSite(ctx, postgres.AddReleaseSearchSiteParams{
		SearchID: searchID, Position: int64(site.Position), SiteID: site.SiteID, SiteName: site.SiteName, State: string(site.State),
	})
}

func (r postgresReleaseQueries) get(ctx context.Context, id string) (postgres.ReleaseSearch, error) {
	return r.q.GetReleaseSearch(ctx, id)
}

func (r postgresReleaseQueries) sites(ctx context.Context, id string) ([]postgres.ListReleaseSearchSitesRow, error) {
	return r.q.ListReleaseSearchSites(ctx, id)
}

func (r postgresReleaseQueries) finish(ctx context.Context, row postgres.FinishReleaseSearchSiteParams) (int64, error) {
	return r.q.FinishReleaseSearchSite(ctx, row)
}

func (r postgresReleaseQueries) addResult(ctx context.Context, row postgres.AddReleaseResultParams) error {
	return r.q.AddReleaseResult(ctx, row)
}

func (r postgresReleaseQueries) results(ctx context.Context, page postgres.ListReleaseResultsParams) ([]postgres.ReleaseResult, error) {
	return r.q.ListReleaseResults(ctx, page)
}

func (r postgresReleaseQueries) result(ctx context.Context, searchID string, number int64) (postgres.ReleaseResult, error) {
	return r.q.GetReleaseResult(ctx, postgres.GetReleaseResultParams{SearchID: searchID, Number: number})
}

func (r postgresReleaseQueries) forget(ctx context.Context, expired, gone time.Time) error {
	return errors.Join(r.q.ForgetReleaseResults(ctx, expired), r.q.ForgetReleaseQueries(ctx, expired), r.q.ForgetReleaseSearches(ctx, gone))
}

type sqliteReleaseQueries struct{ q *sqlite.Queries }

// takeTurn only looks whether the account is there. Write transactions of SQLite wait for
// each other anyway.
func (r sqliteReleaseQueries) takeTurn(ctx context.Context, accountID string) error {
	_, err := r.q.LockProblemAccount(ctx, accountID)
	return turnOfAccount(err)
}

func turnOfAccount(err error) error {
	if err == nil {
		return nil
	}
	return mapNotFound("lock the account of a search", err)
}

func (r sqliteReleaseQueries) running(ctx context.Context, accountID string, now time.Time) (int64, error) {
	return r.q.CountRunningReleaseSearches(ctx, sqlite.CountRunningReleaseSearchesParams{AccountID: accountID, NowAt: formatSQLiteTime(now)})
}

func (r sqliteReleaseQueries) create(ctx context.Context, search core.ReleaseSearch, query string) error {
	return r.q.CreateReleaseSearch(ctx, sqlite.CreateReleaseSearchParams{
		ID: search.ID, AccountID: search.AccountID, Query: query,
		CreatedAt: formatSQLiteTime(search.CreatedAt), EndsAt: formatSQLiteTime(search.EndsAt),
	})
}

func (r sqliteReleaseQueries) addSite(ctx context.Context, searchID string, site core.ReleaseSearchSite) error {
	return r.q.AddReleaseSearchSite(ctx, sqlite.AddReleaseSearchSiteParams{
		SearchID: searchID, Position: int64(site.Position), SiteID: site.SiteID, SiteName: site.SiteName, State: string(site.State),
	})
}

func (r sqliteReleaseQueries) get(ctx context.Context, id string) (postgres.ReleaseSearch, error) {
	row, err := r.q.GetReleaseSearch(ctx, id)
	if err != nil {
		return postgres.ReleaseSearch{}, err
	}
	created, createdErr := parseSQLiteTime(row.CreatedAt)
	ends, endsErr := parseSQLiteTime(row.EndsAt)
	return postgres.ReleaseSearch{ID: row.ID, AccountID: row.AccountID, Query: row.Query, CreatedAt: created, EndsAt: ends}, errors.Join(createdErr, endsErr)
}

func (r sqliteReleaseQueries) sites(ctx context.Context, id string) ([]postgres.ListReleaseSearchSitesRow, error) {
	rows, err := r.q.ListReleaseSearchSites(ctx, id)
	sites := make([]postgres.ListReleaseSearchSitesRow, 0, len(rows))
	for _, row := range rows {
		until, parseErr := sqliteNullTimes(row.UntilAt)
		err = errors.Join(err, parseErr)
		sites = append(sites, postgres.ListReleaseSearchSitesRow{
			Position: row.Position, SiteID: row.SiteID, SiteName: row.SiteName, State: row.State, Reason: row.Reason,
			Host: row.Host, UntilAt: until[0], Found: row.Found, Skipped: row.Skipped,
		})
	}
	return sites, err
}

func (r sqliteReleaseQueries) finish(ctx context.Context, row postgres.FinishReleaseSearchSiteParams) (int64, error) {
	return r.q.FinishReleaseSearchSite(ctx, sqlite.FinishReleaseSearchSiteParams{
		State: row.State, Reason: row.Reason, Host: row.Host, UntilAt: sqliteNullTime(row.UntilAt), Found: row.Found,
		Skipped: row.Skipped, SearchID: row.SearchID, Position: row.Position,
	})
}

func (r sqliteReleaseQueries) addResult(ctx context.Context, row postgres.AddReleaseResultParams) error {
	return r.q.AddReleaseResult(ctx, sqlite.AddReleaseResultParams{
		SearchID: row.SearchID, Number: row.Number, SiteID: row.SiteID, SiteName: row.SiteName, Protocol: row.Protocol,
		Title: row.Title, Size: row.Size, PublishedAt: formatSQLiteTime(row.PublishedAt), Categories: row.Categories,
		Seeders: row.Seeders, Peers: row.Peers, Fingerprint: row.Fingerprint, Sealed: row.Sealed, FoundAt: formatSQLiteTime(row.FoundAt),
		SeedMinutes: row.SeedMinutes, SeedPercent: row.SeedPercent,
	})
}

func (r sqliteReleaseQueries) results(ctx context.Context, page postgres.ListReleaseResultsParams) ([]postgres.ReleaseResult, error) {
	rows, err := r.q.ListReleaseResults(ctx, sqlite.ListReleaseResultsParams{
		SearchID: page.SearchID, PublishedAt: formatSQLiteTime(page.PublishedAt), Number: page.Number, PageSize: int64(page.PageSize),
	})
	results := make([]postgres.ReleaseResult, 0, len(rows))
	for _, row := range rows {
		result, parseErr := sqliteReleaseResult(row)
		err = errors.Join(err, parseErr)
		results = append(results, result)
	}
	return results, err
}

func (r sqliteReleaseQueries) result(ctx context.Context, searchID string, number int64) (postgres.ReleaseResult, error) {
	row, err := r.q.GetReleaseResult(ctx, sqlite.GetReleaseResultParams{SearchID: searchID, Number: number})
	if err != nil {
		return postgres.ReleaseResult{}, err
	}
	return sqliteReleaseResult(row)
}

func sqliteReleaseResult(row sqlite.ReleaseResult) (postgres.ReleaseResult, error) {
	published, publishedErr := parseSQLiteTime(row.PublishedAt)
	found, foundErr := parseSQLiteTime(row.FoundAt)
	return postgres.ReleaseResult{
		SearchID: row.SearchID, Number: row.Number, SiteID: row.SiteID, SiteName: row.SiteName, Protocol: row.Protocol,
		Title: row.Title, Size: row.Size, PublishedAt: published, Categories: row.Categories, Seeders: row.Seeders, Peers: row.Peers,
		Fingerprint: row.Fingerprint, Sealed: row.Sealed, FoundAt: found,
		SeedMinutes: row.SeedMinutes, SeedPercent: row.SeedPercent,
	}, errors.Join(publishedErr, foundErr)
}

func (r sqliteReleaseQueries) forget(ctx context.Context, expired, gone time.Time) error {
	return errors.Join(
		r.q.ForgetReleaseResults(ctx, formatSQLiteTime(expired)),
		r.q.ForgetReleaseQueries(ctx, formatSQLiteTime(expired)),
		r.q.ForgetReleaseSearches(ctx, formatSQLiteTime(gone)),
	)
}
