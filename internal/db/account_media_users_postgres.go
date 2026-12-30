package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresAccountMediaUsers struct{ q *postgres.Queries }

var (
	_ core.AccountMediaUserReader       = (*postgresAccountMediaUsers)(nil)
	_ core.AccountMediaUserWriter       = (*postgresAccountMediaUsers)(nil)
	_ core.MediaServerAccountLinkReader = (*postgresAccountMediaUsers)(nil)
)

func newPostgresAccountMediaUsers(pool *sql.DB) *postgresAccountMediaUsers {
	return &postgresAccountMediaUsers{q: postgres.New(pool)}
}

func (s *postgresAccountMediaUsers) GetAccountMediaUser(
	ctx context.Context, accountID, serverID string,
) (core.AccountMediaUser, error) {
	if err := validateAccountMediaUserQuery(accountID, serverID); err != nil {
		return core.AccountMediaUser{}, err
	}
	row, err := s.q.GetAccountMediaUser(ctx, postgres.GetAccountMediaUserParams{
		AccountID: accountID, MediaServerID: serverID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return core.AccountMediaUser{}, core.ErrNotFound
	}
	if err != nil {
		return core.AccountMediaUser{}, fmt.Errorf("select account media user: %w", err)
	}
	return postgresAccountMediaUser(row.AccountID, row.MediaServerID, row.MediaServerName,
		row.MediaUserID, row.Username, row.Source, row.CreatedAt, row.UpdatedAt, row.SuppressedAt), nil
}

func (s *postgresAccountMediaUsers) ListAccountMediaUsers(
	ctx context.Context, accountID string, includeSuppressed bool, limit int,
) ([]core.AccountMediaUser, error) {
	if err := validateAccountMediaUserList(accountID, limit); err != nil {
		return nil, err
	}
	rows, err := s.q.ListAccountMediaUsers(ctx, postgres.ListAccountMediaUsersParams{
		AccountID: accountID, IncludeSuppressed: boolInt32(includeSuppressed),
		PageSize: int32(limit), //nolint:gosec // validated at 100.
	})
	if err != nil {
		return nil, fmt.Errorf("list account media users: %w", err)
	}
	links := make([]core.AccountMediaUser, 0, len(rows))
	for _, row := range rows {
		links = append(links, postgresAccountMediaUser(row.AccountID, row.MediaServerID, row.MediaServerName,
			row.MediaUserID, row.Username, row.Source, row.CreatedAt, row.UpdatedAt, row.SuppressedAt))
	}
	return links, nil
}

func (s *postgresAccountMediaUsers) SetAccountMediaUser(ctx context.Context, link core.AccountMediaUser) error {
	if err := core.ValidateAccountMediaUser(link); err != nil {
		return err
	}
	err := s.q.SetAccountMediaUser(ctx, postgresAccountMediaUserParams(link))
	if isPostgresUnique(err) {
		return fmt.Errorf("set account media user: %w", core.ErrAlreadyExists)
	}
	if err != nil {
		return fmt.Errorf("set account media user: %w", err)
	}
	return nil
}

func (s *postgresAccountMediaUsers) CreateAccountMediaUserIfAbsent(
	ctx context.Context, link core.AccountMediaUser,
) (bool, error) {
	if err := core.ValidateAccountMediaUser(link); err != nil {
		return false, err
	}
	rows, err := s.q.CreateAccountMediaUserIfAbsent(ctx, postgres.CreateAccountMediaUserIfAbsentParams(postgresAccountMediaUserParams(link)))
	if err != nil {
		return false, fmt.Errorf("insert account media user: %w", err)
	}
	return rows == 1, nil
}

func (s *postgresAccountMediaUsers) SuppressAccountMediaUser(
	ctx context.Context, accountID, serverID string, suppressedAt time.Time,
) error {
	if err := validateAccountMediaUserQuery(accountID, serverID); err != nil {
		return err
	}
	if suppressedAt.IsZero() {
		return core.ErrInvalidArgument
	}
	value := core.NormalizeTime(suppressedAt)
	rows, err := s.q.SuppressAccountMediaUser(ctx, postgres.SuppressAccountMediaUserParams{
		SuppressedAt: sql.NullTime{Time: value, Valid: true}, UpdatedAt: value,
		AccountID: accountID, MediaServerID: serverID,
	})
	if err != nil {
		return fmt.Errorf("suppress account media user: %w", err)
	}
	if rows != 1 {
		return core.ErrNotFound
	}
	return nil
}

func postgresAccountMediaUserParams(link core.AccountMediaUser) postgres.SetAccountMediaUserParams {
	return postgres.SetAccountMediaUserParams{
		AccountID: link.AccountID, MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID,
		Username: link.Username, Source: string(link.Source), CreatedAt: core.NormalizeTime(link.CreatedAt),
		UpdatedAt: core.NormalizeTime(link.UpdatedAt),
	}
}

func postgresAccountMediaUser(
	accountID, serverID, serverName, mediaUserID, username, source string,
	createdAt, updatedAt time.Time, suppressed sql.NullTime,
) core.AccountMediaUser {
	var suppressedAt *time.Time
	if suppressed.Valid {
		value := core.NormalizeTime(suppressed.Time)
		suppressedAt = &value
	}
	return core.AccountMediaUser{
		AccountID: accountID, MediaServerID: serverID, MediaServerName: serverName,
		MediaUserID: mediaUserID, Username: username, Source: core.AccountMediaUserSource(source),
		CreatedAt: core.NormalizeTime(createdAt), UpdatedAt: core.NormalizeTime(updatedAt), SuppressedAt: suppressedAt,
	}
}

func boolInt32(value bool) int32 {
	if value {
		return 1
	}
	return 0
}

func (s *postgresAccountMediaUsers) ListMediaServerAccountLinks(
	ctx context.Context, mediaServerID string,
) ([]core.MediaServerAccountLink, error) {
	if !core.ValidID(mediaServerID) {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListMediaServerAccountLinks(ctx, postgres.ListMediaServerAccountLinksParams{
		MediaServerID: mediaServerID, PageSize: core.MaxMediaServerAccountLinks,
	})
	if err != nil {
		return nil, fmt.Errorf("list media server account links: %w", err)
	}
	links := make([]core.MediaServerAccountLink, 0, len(rows))
	for _, row := range rows {
		links = append(links, core.MediaServerAccountLink{
			AccountID: row.AccountID, Username: row.AccountUsername, MediaUserID: row.MediaUserID,
		})
	}
	return links, nil
}
