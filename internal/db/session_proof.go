package db

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// proveSession reads the account of a live session inside the transaction that
// relies on it. A new generation, a disabled account, and a session that was
// ended on its own all refuse.
func proveSession(ctx context.Context, q authorityQueries, proof core.SessionProof) (core.Account, error) {
	account, err := q.account(ctx, proof.AccountID)
	if errors.Is(err, core.ErrNotFound) {
		return core.Account{}, core.ErrAccountChanged
	}
	if err != nil {
		return core.Account{}, fmt.Errorf("load session account: %w", err)
	}
	if account.Disabled || account.SessionGeneration != proof.Generation || proof.Token == "" {
		return core.Account{}, core.ErrAccountChanged
	}
	live, err := q.sessionExists(ctx, storedToken(proof.Token), account.ID)
	if err != nil {
		return core.Account{}, fmt.Errorf("check session: %w", errors.Join(core.ErrSessionStore, err))
	}
	if !live {
		return core.Account{}, core.ErrAccountChanged
	}
	return account, nil
}

// storedToken is the form in which the session store keeps a token.
func storedToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// ConfirmSession implements core.MediaUserAccountGuard.
func (s *authorityStore) ConfirmSession(ctx context.Context, session core.SessionProof) error {
	_, err := proveSession(ctx, s.read, session)
	return err
}
