package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteAccountMediaUsers struct {
	q *sqlite.Queries
}

var (
	_ core.AccountMediaUserReader       = (*sqliteAccountMediaUsers)(nil)
	_ core.AccountMediaUserMatcher      = (*sqliteAccountMediaUsers)(nil)
	_ core.MediaServerAccountLinkReader = (*sqliteAccountMediaUsers)(nil)
)

func newSQLiteAccountMediaUsers(pool *sql.DB) *sqliteAccountMediaUsers {
	return &sqliteAccountMediaUsers{q: sqliteQueries(pool)}
}

func (s *sqliteAccountMediaUsers) GetAccountMediaUser(
	ctx context.Context, accountID, serverID string,
) (core.AccountMediaUser, error) {
	if err := validateAccountMediaUserQuery(accountID, serverID); err != nil {
		return core.AccountMediaUser{}, err
	}
	row, err := s.q.GetAccountMediaUser(ctx, sqlite.GetAccountMediaUserParams{
		AccountID: accountID, MediaServerID: serverID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return core.AccountMediaUser{}, core.ErrNotFound
	}
	if err != nil {
		return core.AccountMediaUser{}, fmt.Errorf("select account media user: %w", err)
	}
	link, err := sqliteAccountMediaUser(sqlite.ListAccountMediaUsersRow(row))
	if err == nil && !link.ServesData() {
		return core.AccountMediaUser{}, core.ErrNotFound
	}
	return link, err
}

func (s *sqliteAccountMediaUsers) ListAccountMediaUsers(
	ctx context.Context, accountID string, every bool, limit int,
) ([]core.AccountMediaUser, error) {
	if err := validateAccountMediaUserList(accountID, limit); err != nil {
		return nil, err
	}
	rows, err := s.q.ListAccountMediaUsers(ctx, sqlite.ListAccountMediaUsersParams{
		AccountID: accountID, IncludeSuppressed: boolInt64(every), PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list account media users: %w", err)
	}
	links := make([]core.AccountMediaUser, 0, len(rows))
	for _, row := range rows {
		link, mapErr := sqliteAccountMediaUser(row)
		if mapErr != nil {
			return nil, mapErr
		}
		if every || link.ServesData() {
			links = append(links, link)
		}
	}
	return links, nil
}

func (s *sqliteAccountMediaUsers) CreateMatchedAccountMediaUser(
	ctx context.Context, link core.AccountMediaUser,
) (bool, error) {
	link.Source = core.AccountMediaUserSourceMatch
	if err := core.ValidateAccountMediaUser(link); err != nil {
		return false, err
	}
	rows, err := s.q.CreateMatchedAccountMediaUser(ctx, sqlite.CreateMatchedAccountMediaUserParams{
		AccountID: link.AccountID, MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID,
		Username: link.Username, CreatedAt: formatSQLiteTime(link.CreatedAt), UpdatedAt: formatSQLiteTime(link.UpdatedAt), Matching: 1,
	})
	if err != nil {
		return false, fmt.Errorf("insert matched account media user: %w", sqliteServerError(ctx, s.q, link.MediaServerID, err))
	}
	return rows == 1, nil
}

func sqliteAccountMediaUserParams(link core.AccountMediaUser) sqlite.CreateAccountMediaUserIfAbsentParams {
	return sqlite.CreateAccountMediaUserIfAbsentParams{
		AccountID: link.AccountID, MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID,
		Username: link.Username, Source: string(link.Source), CreatedAt: formatSQLiteTime(link.CreatedAt),
		UpdatedAt: formatSQLiteTime(link.UpdatedAt),
	}
}

func sqliteAccountMediaUser(row sqlite.ListAccountMediaUsersRow) (core.AccountMediaUser, error) {
	link, err := sqliteMediaLink(sqliteLinkState{
		source: row.Source, updated: row.UpdatedAt, authorized: row.SignInAuthorizedAt,
		suppressed: row.SuppressedAt, holderRemoved: row.HolderRemovedAt,
	})
	if err != nil {
		return core.AccountMediaUser{}, err
	}
	link.CreatedAt, err = parseSQLiteTime(row.CreatedAt)
	if err != nil {
		return core.AccountMediaUser{}, fmt.Errorf("parse account media user created_at: %w", err)
	}
	link.AccountID, link.MediaServerID, link.MediaServerName = row.AccountID, row.MediaServerID, row.MediaServerName
	link.MediaUserID, link.Username = row.MediaUserID, row.Username
	link.MatchTrusted = row.MatchUsernames != 0 && row.NeverMatchUsername == 0
	return link, nil
}

func boolInt64(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func (s *sqliteAccountMediaUsers) ListMediaServerAccountLinks(
	ctx context.Context, mediaServerID string,
) ([]core.MediaServerAccountLink, error) {
	if !core.ValidID(mediaServerID) {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListMediaServerAccountLinks(ctx, sqlite.ListMediaServerAccountLinksParams{
		MediaServerID: mediaServerID, Matching: 1, PageSize: core.MaxMediaServerAccountLinks,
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
