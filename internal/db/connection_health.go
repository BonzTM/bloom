package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// maxConnectionClockSkew is how far the clock of another replica can be ahead.
// A stored time beyond it is wrong, and the next check replaces it. It is also
// how long a corrected clock can hide an answer, so it is well below the 2
// minutes in which an answer has to show.
const maxConnectionClockSkew = time.Minute

type connectionHealth struct {
	sqlite   *sqlite.Queries
	postgres *postgres.Queries
}

// NewConnectionHealthStore constructs the connection-health store for one engine.
func NewConnectionHealthStore(pool *sql.DB, driver config.Driver) (core.ConnectionHealthStore, error) {
	switch driver {
	case config.DriverSQLite:
		return &connectionHealth{sqlite: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return &connectionHealth{postgres: postgres.New(pool)}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *connectionHealth) ListConnectionHealth(ctx context.Context) ([]core.ConnectionHealth, error) {
	var result []core.ConnectionHealth
	if s.sqlite != nil {
		rows, err := s.sqlite.ListConnectionHealth(ctx)
		if err != nil {
			return nil, fmt.Errorf("list connection health: %w", err)
		}
		for _, row := range rows {
			health, err := sqliteConnectionHealth(row)
			if err != nil {
				return nil, fmt.Errorf("list connection health: %w", err)
			}
			result = append(result, health)
		}
		return result, nil
	}
	rows, err := s.postgres.ListConnectionHealth(ctx)
	if err != nil {
		return nil, fmt.Errorf("list connection health: %w", err)
	}
	for _, row := range rows {
		result = append(result, postgresConnectionHealth(row))
	}
	return result, nil
}

func (s *connectionHealth) RecordConnectionCheck(
	ctx context.Context, check core.ConnectionCheck,
) (core.ConnectionHealth, bool, error) {
	if !check.Kind.Valid() || !core.ValidID(check.ID) || check.At.IsZero() || check.WrittenAt.IsZero() ||
		(check.Failure != "" && !check.Failure.Valid()) {
		return core.ConnectionHealth{}, false, core.ErrInvalidArgument
	}
	health, err := s.recordCheck(ctx, check)
	if errors.Is(err, sql.ErrNoRows) {
		return core.ConnectionHealth{}, false, nil
	}
	if err != nil {
		return core.ConnectionHealth{}, false, fmt.Errorf("record connection check: %w", err)
	}
	return health, true, nil
}

func (s *connectionHealth) recordCheck(ctx context.Context, check core.ConnectionCheck) (core.ConnectionHealth, error) {
	at, plausible := core.NormalizeTime(check.At), core.NormalizeTime(check.WrittenAt.Add(maxConnectionClockSkew))
	answered, failed := &at, (*time.Time)(nil)
	if check.Failure != "" {
		answered, failed = nil, &at
	}
	if s.sqlite != nil {
		row, err := s.sqlite.RecordConnectionCheck(ctx, sqlite.RecordConnectionCheckParams{
			Kind: string(check.Kind), ConnectionID: check.ID, CheckedAt: formatSQLiteTime(at),
			AnsweredAt: sqliteNullableTime(answered), FailedSince: sqliteNullableTime(failed),
			Failure: string(check.Failure), PlausibleUntil: formatSQLiteTime(plausible),
		})
		if err != nil {
			return core.ConnectionHealth{}, err
		}
		return sqliteConnectionHealth(row)
	}
	row, err := s.postgres.RecordConnectionCheck(ctx, postgres.RecordConnectionCheckParams{
		Kind: string(check.Kind), ConnectionID: check.ID, CheckedAt: at,
		AnsweredAt: nullableTime(answered), FailedSince: nullableTime(failed),
		Failure: string(check.Failure), PlausibleUntil: plausible,
	})
	if err != nil {
		return core.ConnectionHealth{}, err
	}
	return postgresConnectionHealth(row), nil
}

func (s *connectionHealth) ForgetConnection(ctx context.Context, kind core.ConnectionKind, id string) error {
	var err error
	if s.sqlite != nil {
		err = s.sqlite.ForgetConnection(ctx, sqlite.ForgetConnectionParams{Kind: string(kind), ConnectionID: id})
	} else {
		err = s.postgres.ForgetConnection(ctx, postgres.ForgetConnectionParams{Kind: string(kind), ConnectionID: id})
	}
	if err != nil {
		return fmt.Errorf("forget connection: %w", err)
	}
	return nil
}

func sqliteConnectionHealth(row sqlite.ConnectionHealth) (core.ConnectionHealth, error) {
	checked, checkedErr := parseSQLiteTime(row.CheckedAt)
	answered, answeredErr := parseNullableSQLiteTime(row.AnsweredAt)
	failed, failedErr := parseNullableSQLiteTime(row.FailedSince)
	return core.ConnectionHealth{
		Kind: core.ConnectionKind(row.Kind), ID: row.ConnectionID, CheckedAt: checked,
		AnsweredAt: answered, FailedSince: failed, Failure: storedConnectionFailure(row.Failure),
	}, errors.Join(checkedErr, answeredErr, failedErr)
}

func postgresConnectionHealth(row postgres.ConnectionHealth) core.ConnectionHealth {
	return core.ConnectionHealth{
		Kind: core.ConnectionKind(row.Kind), ID: row.ConnectionID, CheckedAt: core.NormalizeTime(row.CheckedAt),
		AnsweredAt: timeFromNull(row.AnsweredAt), FailedSince: timeFromNull(row.FailedSince),
		Failure: storedConnectionFailure(row.Failure),
	}
}

// storedConnectionFailure keeps a code of a later version from reaching a client
// that does not know it.
func storedConnectionFailure(value string) core.ConnectionFailure {
	if failure := core.ConnectionFailure(value); value == "" || failure.Valid() {
		return failure
	}
	return core.ConnectionCheckFailed
}
