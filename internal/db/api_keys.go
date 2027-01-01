package db

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// apiKeyQueries is the part of authorityQueries that only API keys need.
type apiKeyQueries interface {
	createAPIKey(ctx context.Context, key core.APIKey, hash core.APIKeyHash) error
	apiKeyByHash(ctx context.Context, hash core.APIKeyHash) (core.APIKey, error)
	accountAPIKeys(ctx context.Context, accountID string, limit int) ([]core.APIKey, error)
	deleteAPIKey(ctx context.Context, accountID, keyID string) (int64, error)
	countAccountIdentities(ctx context.Context, accountID, issuer string) (int64, error)
	accountSignInLinks(ctx context.Context, accountID string, limit int) ([]core.APIKeyLink, error)
}

// FindAPIKey implements core.APIKeyStore.
func (s *authorityStore) FindAPIKey(ctx context.Context, hash core.APIKeyHash) (core.APIKeyHolder, error) {
	key, err := s.read.apiKeyByHash(ctx, hash)
	if err != nil {
		return core.APIKeyHolder{}, err
	}
	account, err := s.read.account(ctx, key.AccountID)
	if err != nil {
		return core.APIKeyHolder{}, err
	}
	holder := core.APIKeyHolder{Key: key, Account: account}
	if account.PasswordHash != nil {
		return holder, nil
	}
	if s.oidc.Issuer != "" {
		identities, countErr := s.read.countAccountIdentities(ctx, account.ID, s.oidc.Issuer)
		if countErr != nil {
			return core.APIKeyHolder{}, fmt.Errorf("look for single sign-on of an account: %w", countErr)
		}
		if identities > 0 {
			return holder, nil
		}
	}
	holder.MediaOnly = true
	holder.Links, err = s.read.accountSignInLinks(ctx, account.ID, core.MaxAccountSignInLinks)
	if err != nil {
		return core.APIKeyHolder{}, fmt.Errorf("list sign-in links of an account: %w", err)
	}
	return holder, nil
}

// CreateAPIKey implements core.APIKeyStore.
func (s *authorityStore) CreateAPIKey(
	ctx context.Context, owner core.SessionProof, key core.APIKey, hash core.APIKeyHash,
) error {
	if !core.ValidID(key.ID) || key.AccountID != owner.AccountID || !core.ValidAPIKeyName(key.Name) || key.CreatedAt.IsZero() {
		return fmt.Errorf("create API key: %w", core.ErrInvalidArgument)
	}
	return s.run(ctx, func(q authorityQueries) error {
		if _, err := proveSession(ctx, q, owner); err != nil {
			return err
		}
		if _, err := loadActor(ctx, q, owner.AccountID, core.PermissionAPIKeysManageOwn); err != nil {
			return err
		}
		keys, err := q.accountAPIKeys(ctx, owner.AccountID, core.MaxAccountAPIKeys)
		if err != nil {
			return fmt.Errorf("count API keys: %w", err)
		}
		if len(keys) >= core.MaxAccountAPIKeys {
			return core.ErrAPIKeyLimit
		}
		if err = q.createAPIKey(ctx, key, hash); err != nil {
			return fmt.Errorf("create API key: %w", err)
		}
		return nil
	})
}

// ListAPIKeys implements core.APIKeyStore.
func (s *authorityStore) ListAPIKeys(ctx context.Context, actorID, accountID string) ([]core.APIKey, error) {
	if err := authorizeAPIKeys(ctx, s.read, actorID, accountID); err != nil {
		return nil, err
	}
	keys, err := s.read.accountAPIKeys(ctx, accountID, core.MaxAccountAPIKeys)
	if err != nil {
		return nil, fmt.Errorf("list API keys: %w", err)
	}
	return keys, nil
}

// RevokeAPIKey implements core.APIKeyStore.
func (s *authorityStore) RevokeAPIKey(ctx context.Context, actorID, accountID, keyID string) error {
	return s.run(ctx, func(q authorityQueries) error {
		if err := authorizeAPIKeys(ctx, q, actorID, accountID); err != nil {
			return err
		}
		rows, err := q.deleteAPIKey(ctx, accountID, keyID)
		return requireOneRow(rows, err, "revoke API key")
	})
}

// authorizeAPIKeys allows the owner, and somebody who manages accounts and has
// every permission of the owner.
func authorizeAPIKeys(ctx context.Context, q authorityQueries, actorID, accountID string) error {
	if !core.ValidID(accountID) {
		return core.ErrInvalidArgument
	}
	required := core.PermissionUsersManage
	if actorID == accountID {
		actor, err := loadAuthority(ctx, q, actorID)
		if err != nil {
			return err
		}
		if actor.Holds(core.PermissionAPIKeysManageOwn) {
			return nil
		}
		return actor.Require(required)
	}
	actor, err := loadActor(ctx, q, actorID, required)
	if err != nil {
		return err
	}
	return authorizeTarget(ctx, q, actor, accountID)
}
