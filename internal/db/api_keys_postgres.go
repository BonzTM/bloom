package db

import (
	"context"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

func (a postgresAuthorityQueries) createAPIKey(ctx context.Context, key core.APIKey, hash core.APIKeyHash) error {
	return a.q.CreateAPIKey(ctx, postgres.CreateAPIKeyParams{
		ID: key.ID, AccountID: key.AccountID, Name: key.Name, KeyHash: hash[:],
		CreatedAt: key.CreatedAt, ExpiresAt: nullableTime(key.ExpiresAt),
	})
}

func (a postgresAuthorityQueries) apiKeyByHash(ctx context.Context, hash core.APIKeyHash) (core.APIKey, error) {
	row, err := a.q.GetAPIKeyByHash(ctx, hash[:])
	if err = rowFound(err, "find API key"); err != nil {
		return core.APIKey{}, err
	}
	return postgresAPIKey(row), nil
}

func (a postgresAuthorityQueries) accountAPIKeys(ctx context.Context, accountID string, limit int) ([]core.APIKey, error) {
	rows, err := a.q.ListAccountAPIKeys(ctx, postgres.ListAccountAPIKeysParams{
		AccountID: accountID, PageSize: int32(limit), //nolint:gosec // the callers pass small constants.
	})
	if err != nil {
		return nil, err
	}
	keys := make([]core.APIKey, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, postgresAPIKey(postgres.GetAPIKeyByHashRow(row)))
	}
	return keys, nil
}

func postgresAPIKey(row postgres.GetAPIKeyByHashRow) core.APIKey {
	key := core.APIKey{ID: row.ID, AccountID: row.AccountID, Name: row.Name, CreatedAt: core.NormalizeTime(row.CreatedAt)}
	if row.ExpiresAt.Valid {
		expires := core.NormalizeTime(row.ExpiresAt.Time)
		key.ExpiresAt = &expires
	}
	return key
}

func (a postgresAuthorityQueries) deleteAPIKey(ctx context.Context, accountID, keyID string) (int64, error) {
	return a.q.DeleteAPIKey(ctx, postgres.DeleteAPIKeyParams{ID: keyID, AccountID: accountID})
}

func (a postgresAuthorityQueries) countAccountIdentities(ctx context.Context, accountID, issuer string) (int64, error) {
	return a.q.CountAccountIdentities(ctx, postgres.CountAccountIdentitiesParams{AccountID: accountID, Issuer: issuer})
}

func (a postgresAuthorityQueries) accountSignInLinks(ctx context.Context, accountID string, limit int) ([]core.APIKeyLink, error) {
	rows, err := a.q.ListAccountSignInLinks(ctx, postgres.ListAccountSignInLinksParams{
		AccountID: accountID, Enabled: true, PageSize: int32(limit), //nolint:gosec // the callers pass small constants.
	})
	if err != nil {
		return nil, err
	}
	links := make([]core.APIKeyLink, 0, len(rows))
	for _, row := range rows {
		links = append(links, core.APIKeyLink{
			Refused:   row.SignInRefusedAt.Valid,
			AccountID: accountID, MediaServerID: row.MediaServerID, MediaUserID: row.MediaUserID, Epoch: row.SignInEpoch,
			AuthenticatedAt: row.SignInConfirmedAt.Time,
		})
	}
	return links, nil
}
