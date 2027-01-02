package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

const maxReleasePageSize = 101

// ReleaseSearchStore keeps searches and their results.
type ReleaseSearchStore interface {
	core.ReleaseSearchWriter
	core.ReleaseSearchReader
}

// releaseQueries hides which engine runs a statement.
type releaseQueries interface {
	// takeTurn lets one search of an account start at a time.
	takeTurn(ctx context.Context, accountID string) error
	running(ctx context.Context, accountID string, now time.Time) (int64, error)
	create(ctx context.Context, search core.ReleaseSearch, query string) error
	addSite(ctx context.Context, searchID string, site core.ReleaseSearchSite) error
	get(ctx context.Context, id string) (postgres.ReleaseSearch, error)
	sites(ctx context.Context, id string) ([]postgres.ListReleaseSearchSitesRow, error)
	finish(ctx context.Context, row postgres.FinishReleaseSearchSiteParams) (int64, error)
	addResult(ctx context.Context, row postgres.AddReleaseResultParams) error
	results(ctx context.Context, page postgres.ListReleaseResultsParams) ([]postgres.ReleaseResult, error)
	result(ctx context.Context, searchID string, number int64) (postgres.ReleaseResult, error)
	forget(ctx context.Context, expired, gone time.Time) error
}

type releaseSearches struct {
	releaseQueries
	write func(ctx context.Context, work func(releaseQueries) error) error
}

// NewReleaseSearchStore constructs the store of the searches for one engine.
func NewReleaseSearchStore(pool *sql.DB, driver config.Driver) (ReleaseSearchStore, error) {
	switch driver {
	case config.DriverSQLite:
		return &releaseSearches{sqliteReleaseQueries{sqliteQueries(pool)}, func(ctx context.Context, work func(releaseQueries) error) error {
			return withSQLiteWriteTransaction(ctx, pool, func(tx *sql.Conn) error { return work(sqliteReleaseQueries{sqlite.New(tx)}) })
		}}, nil
	case config.DriverPostgres:
		return &releaseSearches{postgresReleaseQueries{postgres.New(pool)}, func(ctx context.Context, work func(releaseQueries) error) error {
			return withTransaction(ctx, pool, func(tx *sql.Tx) error { return work(postgresReleaseQueries{postgres.New(tx)}) })
		}}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *releaseSearches) CreateReleaseSearch(ctx context.Context, search core.ReleaseSearch) error {
	query, err := json.Marshal(search.Query)
	if err != nil || !core.ValidID(search.ID) {
		return fmt.Errorf("create release search: %w", errors.Join(core.ErrInvalidArgument, err))
	}
	return wrapDB("create release search", s.write(ctx, func(q releaseQueries) error {
		if err := q.takeTurn(ctx, search.AccountID); err != nil {
			return err
		}
		running, err := q.running(ctx, search.AccountID, core.NormalizeTime(search.CreatedAt))
		if err != nil {
			return err
		}
		if running >= core.MaxRunningReleaseSearches {
			return core.ErrTooManyReleaseSearches
		}
		if err := q.create(ctx, search, string(query)); err != nil {
			return err
		}
		for _, site := range search.Sites {
			if err := q.addSite(ctx, search.ID, site); err != nil {
				return err
			}
		}
		return nil
	}))
}

func (s *releaseSearches) FinishReleaseSearchSite(ctx context.Context, searchID string, site core.ReleaseSearchSite, results []core.StoredRelease) error {
	skipped, err := json.Marshal(site.Skipped)
	if site.Skipped == nil {
		skipped = []byte("{}")
	}
	if err != nil {
		return fmt.Errorf("finish release search: %w", err)
	}
	row := postgres.FinishReleaseSearchSiteParams{
		SearchID: searchID, Position: int64(site.Position), State: string(site.State), Reason: site.Reason, Host: site.Host,
		UntilAt: normalizedNullableTime(site.Until), Found: int64(len(results)), Skipped: string(skipped),
	}
	return wrapDB("finish release search", s.write(ctx, func(q releaseQueries) error {
		changed, err := q.finish(ctx, row)
		if err != nil || changed == 0 {
			return err
		}
		for index, result := range results {
			if err := addReleaseResult(ctx, q, searchID, core.ReleaseNumber(site.Position, index), result); err != nil {
				return err
			}
		}
		return nil
	}))
}

func normalizedNullableTime(value *time.Time) sql.NullTime {
	if value == nil {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: core.NormalizeTime(*value), Valid: true}
}

func addReleaseResult(ctx context.Context, q releaseQueries, searchID string, number int, result core.StoredRelease) error {
	categories, err := json.Marshal(result.Categories)
	if err != nil {
		return err
	}
	return q.addResult(ctx, postgres.AddReleaseResultParams{
		SearchID: searchID, Number: int64(number), SiteID: result.SiteID, SiteName: result.SiteName, Protocol: string(result.Protocol),
		Title: result.Title, Size: result.Size, PublishedAt: core.NormalizeTime(result.PublishedAt), Categories: string(categories),
		Seeders: nullableInt(result.Seeders), Peers: nullableInt(result.Peers), Fingerprint: []byte(result.Fingerprint),
		Sealed: []byte(result.Ref.Sealed.Reveal()), FoundAt: core.NormalizeTime(result.FoundAt),
		SeedMinutes: int64(result.Seeding.Time / time.Minute), SeedPercent: int64(result.Seeding.Percent),
	})
}

func (s *releaseSearches) ForgetReleaseSearches(ctx context.Context, now time.Time) error {
	expired, gone := core.NormalizeTime(now.Add(-core.ReleaseLifetime)), core.NormalizeTime(now.Add(-core.ReleaseSearchMemory))
	return wrapDB("forget release searches", s.write(ctx, func(q releaseQueries) error { return q.forget(ctx, expired, gone) }))
}

func (s *releaseSearches) GetReleaseSearch(ctx context.Context, id string) (core.ReleaseSearch, error) {
	row, err := s.get(ctx, id)
	if err != nil {
		return core.ReleaseSearch{}, mapNotFound("get release search", err)
	}
	search := core.ReleaseSearch{
		ID: row.ID, AccountID: row.AccountID, CreatedAt: core.NormalizeTime(row.CreatedAt), EndsAt: core.NormalizeTime(row.EndsAt),
	}
	sites, err := s.sites(ctx, id)
	if err == nil {
		err = json.Unmarshal([]byte(row.Query), &search.Query)
	}
	for _, site := range sites {
		one := core.ReleaseSearchSite{
			Position: int(site.Position), SiteID: site.SiteID, SiteName: site.SiteName, State: core.ReleaseSearchState(site.State),
			Reason: site.Reason, Host: site.Host, Found: int(site.Found),
		}
		if site.UntilAt.Valid {
			until := core.NormalizeTime(site.UntilAt.Time)
			one.Until = &until
		}
		err = errors.Join(err, json.Unmarshal([]byte(site.Skipped), &one.Skipped))
		search.Sites = append(search.Sites, one)
	}
	return search, wrapDB("get release search", err)
}

func (s *releaseSearches) ListReleases(ctx context.Context, searchID string, after *core.ReleaseCursor, pageSize int) ([]core.StoredRelease, error) {
	if pageSize < 1 || pageSize > maxReleasePageSize {
		return nil, core.ErrInvalidArgument
	}
	if after == nil {
		after = &core.ReleaseCursor{PublishedAt: neverCalled()} // later than every date
	}
	rows, err := s.results(ctx, postgres.ListReleaseResultsParams{
		SearchID: searchID, PublishedAt: core.NormalizeTime(after.PublishedAt), Number: int64(after.Number), PageSize: int32(pageSize),
	})
	if err != nil {
		return nil, fmt.Errorf("list releases: %w", err)
	}
	releases := make([]core.StoredRelease, 0, len(rows))
	for _, row := range rows {
		release, err := storedRelease(row)
		if err != nil {
			return nil, fmt.Errorf("list releases: %w", err)
		}
		releases = append(releases, release)
	}
	return releases, nil
}

func (s *releaseSearches) GetRelease(ctx context.Context, searchID string, number int) (core.StoredRelease, error) {
	row, err := s.result(ctx, searchID, int64(number))
	if err != nil {
		return core.StoredRelease{}, mapNotFound("get release", err)
	}
	return storedRelease(row)
}

func seedingOf(minutes, percent int64) core.Seeding {
	return core.Seeding{Time: time.Duration(minutes) * time.Minute, Percent: int(percent)}
}

func storedRelease(row postgres.ReleaseResult) (core.StoredRelease, error) {
	release := core.StoredRelease{
		ID: core.ReleaseID(row.SearchID, int(row.Number)), SiteID: row.SiteID, SiteName: row.SiteName,
		Protocol: core.IndexerProtocol(row.Protocol), Title: row.Title, Size: row.Size, FoundAt: core.NormalizeTime(row.FoundAt),
		Fingerprint: string(row.Fingerprint), Ref: core.ReleaseRef{SiteID: row.SiteID, Sealed: core.NewSecretText(string(row.Sealed))},
		Seeders: dailyLimit(row.Seeders), Peers: dailyLimit(row.Peers), Seeding: seedingOf(row.SeedMinutes, row.SeedPercent),
	}
	if published := core.NormalizeTime(row.PublishedAt); published.Year() > 1 {
		release.PublishedAt = published
	}
	return release, json.Unmarshal([]byte(row.Categories), &release.Categories)
}
