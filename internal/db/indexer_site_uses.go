package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

func (s *indexerSites) IndexerLimitUntil(ctx context.Context, siteID string, kind core.IndexerUseKind, limit int, now time.Time) (time.Time, error) {
	if limit < 1 || limit > core.MaxIndexerDailyLimit {
		return time.Time{}, core.ErrInvalidArgument
	}
	since, skipped := core.NormalizeTime(now.Add(-core.IndexerLimitPeriod)), limit-1
	var used time.Time
	var err error
	if s.postgres != nil {
		used, err = s.postgres.BlockingIndexerUse(ctx, postgres.BlockingIndexerUseParams{
			SiteID: siteID, Kind: string(kind), Since: since, Skipped: int32(skipped),
		})
	} else {
		var text string
		text, err = s.sqlite.BlockingIndexerUse(ctx, sqlite.BlockingIndexerUseParams{
			SiteID: siteID, Kind: string(kind), Since: formatSQLiteTime(since), Skipped: int64(skipped),
		})
		if err == nil {
			used, err = parseSQLiteTime(text)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("read the limit of an indexer site: %w", err)
	}
	return core.NormalizeTime(used.Add(core.IndexerLimitPeriod)), nil
}

func (s *indexerSites) AddIndexerUse(ctx context.Context, use core.IndexerUse) error {
	at := core.NormalizeTime(use.At)
	since := at.Add(-core.IndexerLimitPeriod)
	var err error
	if s.postgres != nil {
		err = errors.Join(
			s.postgres.ForgetIndexerUses(ctx, postgres.ForgetIndexerUsesParams{SiteID: use.SiteID, Since: since}),
			s.postgres.AddIndexerUse(ctx, postgres.AddIndexerUseParams{ID: use.ID, SiteID: use.SiteID, Kind: string(use.Kind), UsedAt: at}),
		)
	} else {
		err = errors.Join(
			s.sqlite.ForgetIndexerUses(ctx, sqlite.ForgetIndexerUsesParams{SiteID: use.SiteID, Since: formatSQLiteTime(since)}),
			s.sqlite.AddIndexerUse(ctx, sqlite.AddIndexerUseParams{ID: use.ID, SiteID: use.SiteID, Kind: string(use.Kind), UsedAt: formatSQLiteTime(at)}),
		)
	}
	if err != nil {
		return fmt.Errorf("count a call to an indexer site: %w", err)
	}
	return nil
}

func (s *indexerSites) RemoveIndexerUse(ctx context.Context, id string) error {
	var err error
	if s.postgres != nil {
		err = s.postgres.RemoveIndexerUse(ctx, id)
	} else {
		err = s.sqlite.RemoveIndexerUse(ctx, id)
	}
	if err != nil {
		return fmt.Errorf("take back a call to an indexer site: %w", err)
	}
	return nil
}
