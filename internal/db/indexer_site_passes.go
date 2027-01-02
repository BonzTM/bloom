package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// IndexerPass implements core.IndexerPasses.
func (s *indexerSites) IndexerPass(ctx context.Context, siteID string) (core.IndexerPass, error) {
	var pass core.IndexerPass
	var err error
	if s.postgres != nil {
		var row postgres.GetIndexerPassRow
		row, err = s.postgres.GetIndexerPass(ctx, siteID)
		pass = core.IndexerPass{Sealed: row.Sealed, PassedAt: core.NormalizeTime(row.PassedAt), EndsAt: core.NormalizeTime(row.EndsAt)}
	} else {
		var row sqlite.GetIndexerPassRow
		if row, err = s.sqlite.GetIndexerPass(ctx, siteID); err == nil {
			passedAt, passedErr := parseSQLiteTime(row.PassedAt)
			endsAt, endsErr := parseSQLiteTime(row.EndsAt)
			pass, err = core.IndexerPass{Sealed: row.Sealed, PassedAt: passedAt, EndsAt: endsAt}, errors.Join(passedErr, endsErr)
		}
	}
	if err != nil {
		return core.IndexerPass{}, mapNotFound("read the pass of an indexer site", err)
	}
	return pass, nil
}

// SaveIndexerPass implements core.IndexerPasses.
func (s *indexerSites) SaveIndexerPass(ctx context.Context, siteID string, pass core.IndexerPass) error {
	passedAt, endsAt := core.NormalizeTime(pass.PassedAt), core.NormalizeTime(pass.EndsAt)
	var saved int64
	var err error
	if s.postgres != nil {
		saved, err = s.postgres.SaveIndexerPass(ctx, postgres.SaveIndexerPassParams{SiteID: siteID, Sealed: pass.Sealed, PassedAt: passedAt, EndsAt: endsAt})
	} else {
		saved, err = s.sqlite.SaveIndexerPass(ctx, sqlite.SaveIndexerPassParams{SiteID: siteID, Sealed: pass.Sealed, PassedAt: formatSQLiteTime(passedAt), EndsAt: formatSQLiteTime(endsAt)})
	}
	if err == nil && saved == 0 {
		err = core.ErrIndexerSiteChanged
	}
	return passError("save", err)
}

// ChangeIndexerPass implements core.IndexerPasses.
func (s *indexerSites) ChangeIndexerPass(ctx context.Context, siteID string, passedAt time.Time, sealed []byte) error {
	passedAt = core.NormalizeTime(passedAt)
	if s.postgres != nil {
		return passError("change", s.postgres.ChangeIndexerPass(ctx, postgres.ChangeIndexerPassParams{SiteID: siteID, Sealed: sealed, PassedAt: passedAt}))
	}
	return passError("change", s.sqlite.ChangeIndexerPass(ctx, sqlite.ChangeIndexerPassParams{SiteID: siteID, Sealed: sealed, PassedAt: formatSQLiteTime(passedAt)}))
}

// DeleteIndexerPass implements core.IndexerPasses.
func (s *indexerSites) DeleteIndexerPass(ctx context.Context, siteID string, passedAt time.Time) error {
	passedAt = core.NormalizeTime(passedAt)
	if s.postgres != nil {
		return passError("delete", s.postgres.DeleteIndexerPass(ctx, postgres.DeleteIndexerPassParams{SiteID: siteID, PassedAt: passedAt}))
	}
	return passError("delete", s.sqlite.DeleteIndexerPass(ctx, sqlite.DeleteIndexerPassParams{SiteID: siteID, PassedAt: formatSQLiteTime(passedAt)}))
}

// deleteUnusedPasses belongs into the change of a site, which can take the helper away from it.
func (s *indexerSites) deleteUnusedPasses(ctx context.Context) error {
	if s.postgres != nil {
		return passError("delete", s.postgres.DeletePassesWithoutHelper(ctx))
	}
	return passError("delete", s.sqlite.DeletePassesWithoutHelper(ctx))
}

func passError(action string, err error) error {
	if err != nil {
		return fmt.Errorf("%s the pass of an indexer site: %w", action, err)
	}
	return nil
}
