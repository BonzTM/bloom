package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

// pgUniqueViolation is the PostgreSQL SQLSTATE for unique_violation (a
// duplicate key). The adapter matches it on the driver's typed *pgconn.PgError,
// never on the error string, so a message change in the driver or database
// locale cannot silently break the mapping.
const pgUniqueViolation = "23505"

// postgresAccounts adapts the sqlc-generated postgres.Queries to
// core.AccountStore.
type postgresAccounts struct {
	q *postgres.Queries
}

// Compile-time proof that the adapter satisfies the consumer-defined contract.
var (
	_ core.AccountStore       = (*postgresAccounts)(nil)
	_ core.LocalIdentityStore = (*postgresAccounts)(nil)
)

func newPostgresAccounts(pool *sql.DB) *postgresAccounts {
	return &postgresAccounts{q: postgres.New(pool)}
}

// CreateAccount inserts an account. A primary-key or unique collision surfaces
// as core.ErrAlreadyExists by matching SQLSTATE 23505 on the typed driver error.
func (s *postgresAccounts) CreateAccount(ctx context.Context, a core.Account) error {
	username, err := core.CanonicalUsername(a.Username)
	if err != nil {
		return fmt.Errorf("insert account username: %w", errors.Join(core.ErrInvalidArgument, err))
	}
	key, err := core.UsernameKey(a.Username)
	if err != nil {
		return fmt.Errorf("insert account username key: %w", errors.Join(core.ErrInvalidArgument, err))
	}
	err = s.q.CreateAccount(ctx, postgres.CreateAccountParams{
		ID:           a.ID,
		Username:     username,
		UsernameKey:  key,
		PasswordHash: nullableString(a.PasswordHash),
		Disabled:     a.Disabled,
		CreatedAt:    core.NormalizeTime(a.CreatedAt),
	})
	if err != nil {
		if isPostgresUnique(err) {
			return fmt.Errorf("insert account: %w", core.ErrAlreadyExists)
		}
		return fmt.Errorf("insert account: %w", err)
	}
	return nil
}

// GetAccount loads an account by id, mapping sql.ErrNoRows to core.ErrNotFound.
func (s *postgresAccounts) GetAccount(ctx context.Context, id string) (core.Account, error) {
	row, err := s.q.GetAccount(ctx, id)
	return postgresAccountFromRow(row.ID, row.Username, row.PasswordHash, row.Disabled, row.CreatedAt, row.SessionGeneration, row.CreatedByMediaSignIn, row.NeverMatchUsername, err, "select account")
}

// GetAccountByUsername loads an account by username, mapping sql.ErrNoRows to
// core.ErrNotFound.
func (s *postgresAccounts) GetAccountByUsername(ctx context.Context, username string) (core.Account, error) {
	key, err := core.UsernameKey(username)
	if err != nil {
		return core.Account{}, fmt.Errorf("select account by username: %w", errors.Join(core.ErrInvalidArgument, err))
	}
	row, err := s.q.GetAccountByUsername(ctx, key)
	return postgresAccountFromRow(row.ID, row.Username, row.PasswordHash, row.Disabled, row.CreatedAt, row.SessionGeneration, row.CreatedByMediaSignIn, row.NeverMatchUsername, err, "select account by username")
}

// UsernamesByAccountIDs resolves current display usernames for one bounded request page.
func (s *postgresAccounts) UsernamesByAccountIDs(ctx context.Context, accountIDs []string) (map[string]string, error) {
	if len(accountIDs) == 0 {
		return map[string]string{}, nil
	}
	encoded, err := accountIDsJSON(accountIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.UsernamesByAccountIDs(ctx, json.RawMessage(encoded))
	if err != nil {
		return nil, fmt.Errorf("select account usernames: %w", err)
	}
	usernames := make(map[string]string, len(rows))
	for _, row := range rows {
		usernames[row.ID] = row.Username
	}
	return usernames, nil
}

// UpdateAccountPasswordHash upgrades the verified credential. No row changes when the
// password changed since the caller verified it, and that is not an error.
func (s *postgresAccounts) UpdateAccountPasswordHash(ctx context.Context, id, verifiedHash, hash string) error {
	_, err := s.q.UpdateAccountPasswordHash(ctx, postgres.UpdateAccountPasswordHashParams{
		PasswordHash: nullableString(&hash), VerifiedPasswordHash: nullableString(&verifiedHash), ID: id,
	})
	if err != nil {
		return fmt.Errorf("update account password hash: %w", err)
	}
	return nil
}

// postgresAccountFromRow maps a generated row (and its query error) to the
// domain type. The driver returns TIMESTAMPTZ in the session zone; it is
// normalized back to UTC so both engines yield identical values.
func postgresAccountFromRow(
	id, username string,
	passwordHash sql.NullString,
	disabled bool,
	created time.Time,
	sessionGeneration int64,
	createdByMediaSignIn, neverMatchUsername bool,
	err error,
	op string,
) (core.Account, error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return core.Account{}, core.ErrNotFound
	case err != nil:
		return core.Account{}, fmt.Errorf("%s: %w", op, err)
	}
	return core.Account{
		ID: id, Username: username, PasswordHash: stringFromNull(passwordHash),
		Disabled: disabled, CreatedAt: core.NormalizeTime(created), SessionGeneration: sessionGeneration,
		CreatedByMediaSignIn: createdByMediaSignIn,
		NeverMatchUsername:   neverMatchUsername,
	}, nil
}

// isPostgresUnique reports whether err is a unique_violation, keyed on SQLSTATE.
func isPostgresUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation
}
