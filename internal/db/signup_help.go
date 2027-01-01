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

type sqliteSignupHelp struct{ q *sqlite.Queries }

type postgresSignupHelp struct{ q *postgres.Queries }

var (
	_ core.SignupHelpStore = sqliteSignupHelp{}
	_ core.SignupHelpStore = postgresSignupHelp{}
)

// NewSignupHelpStore returns the store of the help texts of media servers.
func NewSignupHelpStore(pool *sql.DB, driver config.Driver) (core.SignupHelpStore, error) {
	switch driver {
	case config.DriverSQLite:
		return sqliteSignupHelp{q: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return postgresSignupHelp{q: postgres.New(pool)}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s sqliteSignupHelp) GetSignupHelp(ctx context.Context, id string) (core.SignupHelp, error) {
	row, err := s.q.GetSignupHelp(ctx, id)
	return signupHelp(row.Name, row.PublicUrl, row.SignupHelp, err)
}

func (s postgresSignupHelp) GetSignupHelp(ctx context.Context, id string) (core.SignupHelp, error) {
	row, err := s.q.GetSignupHelp(ctx, id)
	return signupHelp(row.Name, row.PublicUrl, row.SignupHelp, err)
}

func signupHelp(name, url, text string, err error) (core.SignupHelp, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return core.SignupHelp{}, fmt.Errorf("select signup help: %w", core.ErrNotFound)
	}
	if err != nil {
		return core.SignupHelp{}, fmt.Errorf("select signup help: %w", err)
	}
	return core.SignupHelp{MediaServerName: name, MediaServerURL: url, Text: text}, nil
}

func (s sqliteSignupHelp) SetSignupHelp(ctx context.Context, id, text string, at time.Time) error {
	if err := validateSignupHelp(text); err != nil {
		return err
	}
	rows, err := s.q.SetSignupHelp(ctx, sqlite.SetSignupHelpParams{SignupHelp: text, UpdatedAt: formatSQLiteTime(at), ID: id})
	return requireOneRow(rows, err, "update signup help")
}

func (s postgresSignupHelp) SetSignupHelp(ctx context.Context, id, text string, at time.Time) error {
	if err := validateSignupHelp(text); err != nil {
		return err
	}
	rows, err := s.q.SetSignupHelp(ctx, postgres.SetSignupHelpParams{SignupHelp: text, UpdatedAt: core.NormalizeTime(at), ID: id})
	return requireOneRow(rows, err, "update signup help")
}

func validateSignupHelp(text string) error {
	if normalized, err := core.NormalizeSignupHelp(text); err != nil || normalized != text {
		return fmt.Errorf("update signup help: %w", core.ErrInvalidArgument)
	}
	return nil
}
