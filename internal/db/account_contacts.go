package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// accountContacts runs each query on the one engine that is set.
type accountContacts struct {
	pool     *sql.DB
	sqlite   *sqlite.Queries
	postgres *postgres.Queries
}

var _ core.AccountContactStore = (*accountContacts)(nil)

// NewAccountContactStore returns contact persistence for one engine.
func NewAccountContactStore(pool *sql.DB, driver config.Driver) (core.AccountContactStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("account contact store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return &accountContacts{pool: pool, sqlite: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return &accountContacts{pool: pool, postgres: postgres.New(pool)}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// within runs work in one transaction on the same engine.
func (s *accountContacts) within(ctx context.Context, work func(*accountContacts) error) error {
	return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		if s.sqlite != nil {
			return work(&accountContacts{sqlite: sqlite.New(tx)})
		}
		return work(&accountContacts{postgres: postgres.New(tx)})
	})
}

func (s *accountContacts) GetAccountContact(
	ctx context.Context, accountID string, at time.Time,
) (core.AccountContact, error) {
	if !core.ValidID(accountID) || at.IsZero() {
		return core.AccountContact{}, core.ErrInvalidArgument
	}
	contact, err := s.confirmed(ctx, accountID)
	if err != nil {
		return core.AccountContact{}, mapNotFound("read account contact", err)
	}
	contact.PendingEmail, contact.PendingExpiresAt, err = s.pending(ctx, accountID, at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return core.AccountContact{}, fmt.Errorf("read waiting email address: %w", err)
	}
	return contact, nil
}

func (s *accountContacts) confirmed(ctx context.Context, accountID string) (core.AccountContact, error) {
	if s.sqlite != nil {
		row, err := s.sqlite.GetAccountContact(ctx, accountID)
		return core.AccountContact{Email: row.Email, DiscordID: row.DiscordID, ProblemContacts: core.ProblemContacts{
			Email: row.ProblemEmails != 0, Mention: row.ProblemMentions != 0,
		}}, err
	}
	row, err := s.postgres.GetAccountContact(ctx, accountID)
	return core.AccountContact{Email: row.Email, DiscordID: row.DiscordID, ProblemContacts: core.ProblemContacts{
		Email: row.ProblemEmails, Mention: row.ProblemMentions,
	}}, err
}

func (s *accountContacts) pending(ctx context.Context, accountID string, at time.Time) (string, time.Time, error) {
	if s.sqlite != nil {
		row, err := s.sqlite.GetPendingAccountEmail(ctx, sqlite.GetPendingAccountEmailParams{
			AccountID: accountID, At: formatSQLiteTime(at),
		})
		if err != nil {
			return "", time.Time{}, err
		}
		expiresAt, err := parseSQLiteTime(row.ExpiresAt)
		return row.Email, expiresAt, err
	}
	row, err := s.postgres.GetPendingAccountEmail(ctx, postgres.GetPendingAccountEmailParams{
		AccountID: accountID, At: core.NormalizeTime(at),
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return row.Email, core.NormalizeTime(row.ExpiresAt), nil
}

func (s *accountContacts) ReplaceEmailConfirmation(
	ctx context.Context, value core.EmailConfirmation, codeHash [sha256.Size]byte,
) error {
	if err := value.Validate(); err != nil {
		return fmt.Errorf("store email confirmation: %w", err)
	}
	return s.within(ctx, func(tx *accountContacts) error {
		if err := tx.replaceConfirmation(ctx, value, codeHash); err != nil {
			return fmt.Errorf("replace email confirmation: %w", err)
		}
		// Last, so that it holds no confirmation of others while it waits for the account.
		return wrapDB("delete expired email confirmations", tx.deleteExpired(ctx, value.CreatedAt))
	})
}

func (s *accountContacts) deleteExpired(ctx context.Context, at time.Time) error {
	if s.sqlite != nil {
		return s.sqlite.DeleteExpiredEmailConfirmations(ctx, formatSQLiteTime(at))
	}
	return s.postgres.DeleteExpiredEmailConfirmations(ctx, core.NormalizeTime(at))
}

func (s *accountContacts) replaceConfirmation(
	ctx context.Context, value core.EmailConfirmation, codeHash [sha256.Size]byte,
) error {
	if s.sqlite != nil {
		return s.sqlite.ReplaceEmailConfirmation(ctx, sqlite.ReplaceEmailConfirmationParams{
			AccountID: value.AccountID, Email: value.Email, CodeHash: codeHash[:],
			ExpiresAt: formatSQLiteTime(value.ExpiresAt), CreatedAt: formatSQLiteTime(value.CreatedAt),
		})
	}
	return s.postgres.ReplaceEmailConfirmation(ctx, postgres.ReplaceEmailConfirmationParams{
		AccountID: value.AccountID, Email: value.Email, CodeHash: codeHash[:],
		ExpiresAt: core.NormalizeTime(value.ExpiresAt), CreatedAt: core.NormalizeTime(value.CreatedAt),
	})
}

// ConfirmEmail deletes the link and stores its address in one transaction, so two
// requests can never both use it.
func (s *accountContacts) ConfirmEmail(
	ctx context.Context, accountID string, codeHash [sha256.Size]byte, at time.Time,
) error {
	if !core.ValidID(accountID) || at.IsZero() {
		return core.ErrInvalidArgument
	}
	return s.within(ctx, func(tx *accountContacts) error {
		email, err := tx.takeConfirmation(ctx, accountID, codeHash, at)
		if err != nil {
			return mapNotFound("use email confirmation", err)
		}
		return tx.setEmail(ctx, accountID, email, at)
	})
}

func (s *accountContacts) takeConfirmation(
	ctx context.Context, accountID string, codeHash [sha256.Size]byte, at time.Time,
) (string, error) {
	if s.sqlite != nil {
		return s.sqlite.TakeEmailConfirmation(ctx, sqlite.TakeEmailConfirmationParams{
			AccountID: accountID, CodeHash: codeHash[:], At: formatSQLiteTime(at),
		})
	}
	return s.postgres.TakeEmailConfirmation(ctx, postgres.TakeEmailConfirmationParams{
		AccountID: accountID, CodeHash: codeHash[:], At: core.NormalizeTime(at),
	})
}

func (s *accountContacts) setEmail(ctx context.Context, accountID, email string, at time.Time) error {
	var rows int64
	var err error
	if s.sqlite != nil {
		rows, err = s.sqlite.SetAccountEmail(ctx, sqlite.SetAccountEmailParams{
			AccountID: accountID, Email: email, UpdatedAt: formatSQLiteTime(at),
		})
	} else {
		rows, err = s.postgres.SetAccountEmail(ctx, postgres.SetAccountEmailParams{
			AccountID: accountID, Email: email, UpdatedAt: core.NormalizeTime(at),
		})
	}
	return requireOneRow(rows, err, "set account email")
}

func (s *accountContacts) DropEmailConfirmation(
	ctx context.Context, accountID string, codeHash [sha256.Size]byte,
) error {
	if s.sqlite != nil {
		return wrapDB("drop email confirmation", s.sqlite.DropEmailConfirmation(ctx,
			sqlite.DropEmailConfirmationParams{AccountID: accountID, CodeHash: codeHash[:]}))
	}
	return wrapDB("drop email confirmation", s.postgres.DropEmailConfirmation(ctx,
		postgres.DropEmailConfirmationParams{AccountID: accountID, CodeHash: codeHash[:]}))
}

func (s *accountContacts) RemoveEmail(ctx context.Context, accountID string, at time.Time) error {
	if !core.ValidID(accountID) || at.IsZero() {
		return core.ErrInvalidArgument
	}
	return s.within(ctx, func(tx *accountContacts) error {
		if err := tx.deleteConfirmations(ctx, accountID); err != nil {
			return fmt.Errorf("delete email confirmations: %w", err)
		}
		return tx.setEmail(ctx, accountID, "", at)
	})
}

func (s *accountContacts) deleteConfirmations(ctx context.Context, accountID string) error {
	if s.sqlite != nil {
		return s.sqlite.DeleteEmailConfirmations(ctx, accountID)
	}
	return s.postgres.DeleteEmailConfirmations(ctx, accountID)
}

func (s *accountContacts) SetDiscordID(ctx context.Context, accountID, discordID string, at time.Time) error {
	if !core.ValidID(accountID) || at.IsZero() || (discordID != "" && !core.ValidDiscordID(discordID)) {
		return core.ErrInvalidArgument
	}
	var rows int64
	var err error
	if s.sqlite != nil {
		rows, err = s.sqlite.SetAccountDiscordID(ctx, sqlite.SetAccountDiscordIDParams{
			AccountID: accountID, DiscordID: discordID, UpdatedAt: formatSQLiteTime(at),
		})
	} else {
		rows, err = s.postgres.SetAccountDiscordID(ctx, postgres.SetAccountDiscordIDParams{
			AccountID: accountID, DiscordID: discordID, UpdatedAt: core.NormalizeTime(at),
		})
	}
	return requireOneRow(rows, err, "set Discord ID")
}

func (s *accountContacts) SetProblemContacts(
	ctx context.Context, accountID string, choice core.ProblemContacts, at time.Time,
) error {
	if !core.ValidID(accountID) || at.IsZero() {
		return core.ErrInvalidArgument
	}
	var rows int64
	var err error
	if s.sqlite != nil {
		rows, err = s.sqlite.SetAccountProblemContacts(ctx, sqlite.SetAccountProblemContactsParams{
			AccountID: accountID, ProblemEmails: boolToInt64(choice.Email), ProblemMentions: boolToInt64(choice.Mention), UpdatedAt: formatSQLiteTime(at),
		})
	} else {
		rows, err = s.postgres.SetAccountProblemContacts(ctx, postgres.SetAccountProblemContactsParams{
			AccountID: accountID, ProblemEmails: choice.Email, ProblemMentions: choice.Mention, UpdatedAt: core.NormalizeTime(at),
		})
	}
	return requireOneRow(rows, err, "set contacts for problem reports")
}
