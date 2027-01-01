package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresAccountMediaUsers struct {
	q *postgres.Queries
}

var (
	_ core.AccountMediaUserReader       = (*postgresAccountMediaUsers)(nil)
	_ core.AccountMediaUserMatcher      = (*postgresAccountMediaUsers)(nil)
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
	link := postgresAccountMediaUser(postgres.ListAccountMediaUsersRow(row))
	if !link.ServesData() {
		return core.AccountMediaUser{}, core.ErrNotFound
	}
	return link, nil
}

func (s *postgresAccountMediaUsers) ListAccountMediaUsers(
	ctx context.Context, accountID string, every bool, limit int,
) ([]core.AccountMediaUser, error) {
	if err := validateAccountMediaUserList(accountID, limit); err != nil {
		return nil, err
	}
	rows, err := s.q.ListAccountMediaUsers(ctx, postgres.ListAccountMediaUsersParams{
		AccountID: accountID, IncludeSuppressed: boolInt32(every),
		PageSize: int32(limit), //nolint:gosec // validated at 100.
	})
	if err != nil {
		return nil, fmt.Errorf("list account media users: %w", err)
	}
	links := make([]core.AccountMediaUser, 0, len(rows))
	for _, row := range rows {
		if link := postgresAccountMediaUser(row); every || link.ServesData() {
			links = append(links, link)
		}
	}
	return links, nil
}

func (s *postgresAccountMediaUsers) CreateMatchedAccountMediaUser(
	ctx context.Context, link core.AccountMediaUser,
) (bool, error) {
	link.Source = core.AccountMediaUserSourceMatch
	if err := core.ValidateAccountMediaUser(link); err != nil {
		return false, err
	}
	rows, err := s.q.CreateMatchedAccountMediaUser(ctx, postgres.CreateMatchedAccountMediaUserParams{
		AccountID: link.AccountID, MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID,
		Username: link.Username, CreatedAt: core.NormalizeTime(link.CreatedAt), UpdatedAt: core.NormalizeTime(link.UpdatedAt), Matching: true,
	})
	if err != nil {
		return false, fmt.Errorf("insert matched account media user: %w", postgresServerError(err))
	}
	return rows == 1, nil
}

func postgresAccountMediaUserParams(link core.AccountMediaUser) postgres.CreateAccountMediaUserIfAbsentParams {
	return postgres.CreateAccountMediaUserIfAbsentParams{
		AccountID: link.AccountID, MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID,
		Username: link.Username, Source: string(link.Source), CreatedAt: core.NormalizeTime(link.CreatedAt),
		UpdatedAt: core.NormalizeTime(link.UpdatedAt),
	}
}

func postgresAccountMediaUser(row postgres.ListAccountMediaUsersRow) core.AccountMediaUser {
	return core.AccountMediaUser{
		AccountID: row.AccountID, MediaServerID: row.MediaServerID, MediaServerName: row.MediaServerName,
		MediaUserID: row.MediaUserID, Username: row.Username, Source: core.AccountMediaUserSource(row.Source),
		CreatedAt: core.NormalizeTime(row.CreatedAt), UpdatedAt: core.NormalizeTime(row.UpdatedAt),
		SuppressedAt: pointerTime(row.SuppressedAt), SignInAuthorizedAt: pointerTime(row.SignInAuthorizedAt),
		HolderRemovedAt: pointerTime(row.HolderRemovedAt),
		MatchTrusted:    row.MatchUsernames && !row.NeverMatchUsername,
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
		MediaServerID: mediaServerID, Matching: true, PageSize: core.MaxMediaServerAccountLinks,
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
