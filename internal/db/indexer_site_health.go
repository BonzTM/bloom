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

// neverCalled is the last call of a site that is off. It is later than every time with
// which an older version compares it, so that version makes no call of its own either.
func neverCalled() time.Time { return time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC) }

// longAgo is the last call of a site that goes on, so that the next look calls it.
func longAgo() time.Time { return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC) }

// storedFailure has the columns of a failure.
func storedFailure(failure core.IndexerFailure) postgres.RecordIndexerFailureParams {
	since, wait := core.NormalizeTime(failure.Since), core.NormalizeTime(failure.WaitUntil)
	return postgres.RecordIndexerFailureParams{
		Failures: int64(failure.Count), NeedsSearch: failure.NeedsSearch, FailedSince: nullableTime(&since),
		FailureReason: failure.Reason, FailureHost: failure.Host, WaitUntil: nullableTime(&wait),
	}
}

func indexerFailure(row postgres.GetIndexerSiteRow) *core.IndexerFailure {
	if row.Failures == 0 {
		return nil
	}
	return &core.IndexerFailure{
		Count: int(row.Failures), Since: core.NormalizeTime(row.FailedSince.Time), NeedsSearch: row.NeedsSearch, Reason: row.FailureReason,
		Host: row.FailureHost, WaitUntil: core.NormalizeTime(row.WaitUntil.Time),
	}
}

func sqliteNullTime(value sql.NullTime) sql.NullString {
	if !value.Valid {
		return sql.NullString{}
	}
	return sqliteNullableTime(&value.Time)
}

// sqliteNullTimes reads optional times.
func sqliteNullTimes(values ...sql.NullString) ([]sql.NullTime, error) {
	times := make([]sql.NullTime, len(values))
	failures := make([]error, 0, len(values))
	for index, value := range values {
		parsed, err := parseSQLiteNullableTime(value)
		times[index] = nullableTime(parsed)
		failures = append(failures, err)
	}
	return times, errors.Join(failures...)
}

func (s *indexerSites) RecordIndexerFailure(ctx context.Context, id string, connection int64, failure core.IndexerFailure) error {
	const operation = "record the failure of an indexer site"
	values := storedFailure(failure)
	values.ID, values.Connection = id, connection
	var changed int64
	var err error
	if s.postgres != nil {
		changed, err = s.postgres.RecordIndexerFailure(ctx, values)
	} else {
		changed, err = s.sqlite.RecordIndexerFailure(ctx, sqlite.RecordIndexerFailureParams{
			ID: id, Connection: connection, NeedsSearch: boolInt64(failure.NeedsSearch), Failures: values.Failures, FailedSince: sqliteNullTime(values.FailedSince),
			FailureReason: values.FailureReason, FailureHost: values.FailureHost, WaitUntil: sqliteNullTime(values.WaitUntil),
		})
	}
	switch {
	case err != nil:
		return fmt.Errorf("%s: %w", operation, err)
	case changed == 0:
		return s.notChanged(ctx, operation, id)
	}
	return nil
}

func (s *indexerSites) SwitchIndexerSite(ctx context.Context, id string, on bool, at time.Time) (bool, error) {
	changed, err := s.switchRow(ctx, id, on, core.NormalizeTime(at))
	if err == nil && changed == 0 {
		changed, err = s.switchDefinitionSite(ctx, id, on, core.NormalizeTime(at))
	}
	if err != nil {
		return false, fmt.Errorf("switch indexer site: %w", err)
	}
	if changed == 0 {
		_, err = s.GetIndexerSite(ctx, id)
	}
	return changed == 1, err
}

func (s *indexerSites) switchRow(ctx context.Context, id string, on bool, at time.Time) (int64, error) {
	switch {
	case s.postgres != nil && on:
		return s.postgres.TurnIndexerSiteOn(ctx, postgres.TurnIndexerSiteOnParams{ID: id, LongAgo: longAgo()})
	case s.postgres != nil:
		return s.postgres.TurnIndexerSiteOff(ctx, postgres.TurnIndexerSiteOffParams{ID: id, TurnedOffAt: nullableTime(&at), NeverAt: neverCalled()})
	case on:
		return s.sqlite.TurnIndexerSiteOn(ctx, sqlite.TurnIndexerSiteOnParams{ID: id, LongAgo: formatSQLiteTime(longAgo())})
	default:
		return s.sqlite.TurnIndexerSiteOff(ctx, sqlite.TurnIndexerSiteOffParams{ID: id, TurnedOffAt: sqliteNullableTime(&at), NeverAt: formatSQLiteTime(neverCalled())})
	}
}
