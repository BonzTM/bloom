package db

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

func (a sqliteAuthorityQueries) createAPIKey(ctx context.Context, key core.APIKey, hash core.APIKeyHash) error {
	return a.q.CreateAPIKey(ctx, sqlite.CreateAPIKeyParams{
		ID: key.ID, AccountID: key.AccountID, Name: key.Name, KeyHash: hash[:],
		CreatedAt: formatSQLiteTime(key.CreatedAt), ExpiresAt: sqliteNullableTime(key.ExpiresAt),
	})
}

func (a sqliteAuthorityQueries) apiKeyByHash(ctx context.Context, hash core.APIKeyHash) (core.APIKey, error) {
	row, err := a.q.GetAPIKeyByHash(ctx, hash[:])
	if err = rowFound(err, "find API key"); err != nil {
		return core.APIKey{}, err
	}
	return sqliteAPIKey(row)
}

func (a sqliteAuthorityQueries) accountAPIKeys(ctx context.Context, accountID string, limit int) ([]core.APIKey, error) {
	rows, err := a.q.ListAccountAPIKeys(ctx, sqlite.ListAccountAPIKeysParams{AccountID: accountID, PageSize: int64(limit)})
	if err != nil {
		return nil, err
	}
	keys := make([]core.APIKey, 0, len(rows))
	for _, row := range rows {
		key, err := sqliteAPIKey(sqlite.GetAPIKeyByHashRow(row))
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func sqliteAPIKey(row sqlite.GetAPIKeyByHashRow) (core.APIKey, error) {
	created, err := parseSQLiteTime(row.CreatedAt)
	if err != nil {
		return core.APIKey{}, fmt.Errorf("parse created_at of an API key: %w", err)
	}
	expires, err := parseSQLiteNullableTime(row.ExpiresAt)
	if err != nil {
		return core.APIKey{}, fmt.Errorf("parse expires_at of an API key: %w", err)
	}
	return core.APIKey{ID: row.ID, AccountID: row.AccountID, Name: row.Name, CreatedAt: created, ExpiresAt: expires}, nil
}

func (a sqliteAuthorityQueries) deleteAPIKey(ctx context.Context, accountID, keyID string) (int64, error) {
	return a.q.DeleteAPIKey(ctx, sqlite.DeleteAPIKeyParams{ID: keyID, AccountID: accountID})
}

func (a sqliteAuthorityQueries) countAccountIdentities(ctx context.Context, accountID, issuer string) (int64, error) {
	return a.q.CountAccountIdentities(ctx, sqlite.CountAccountIdentitiesParams{AccountID: accountID, Issuer: issuer})
}

func (a sqliteAuthorityQueries) accountSignInLinks(ctx context.Context, accountID string, limit int) ([]core.APIKeyLink, error) {
	rows, err := a.q.ListAccountSignInLinks(ctx, sqlite.ListAccountSignInLinksParams{AccountID: accountID, Enabled: 1, PageSize: int64(limit)})
	if err != nil {
		return nil, err
	}
	links := make([]core.APIKeyLink, 0, len(rows))
	for _, row := range rows {
		link := core.APIKeyLink{
			Refused:   row.SignInRefusedAt.Valid,
			AccountID: accountID, MediaServerID: row.MediaServerID, MediaUserID: row.MediaUserID, Epoch: row.SignInEpoch,
		}
		confirmed, err := parseSQLiteNullableTime(row.SignInConfirmedAt)
		if err != nil {
			return nil, fmt.Errorf("parse sign_in_confirmed_at: %w", err)
		}
		if confirmed != nil {
			link.AuthenticatedAt = *confirmed
		}
		links = append(links, link)
	}
	return links, nil
}
