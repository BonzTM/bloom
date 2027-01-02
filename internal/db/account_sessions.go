package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

const sessionIDContext = "bloom/session-id/v1\x00"

// ChangePassword replaces the password only when the account still has the hash
// and session generation that the caller verified. It removes the account's
// links on the listed servers in the same transaction.
func (s *authorityStore) ChangePassword(
	ctx context.Context, account core.Account, token, newHash string, unlinkServerIDs []string, now time.Time,
) (core.Account, error) {
	if account.PasswordHash == nil {
		return core.Account{}, core.ErrNoLocalPassword
	}
	proof := core.SessionProof{AccountID: account.ID, Generation: account.SessionGeneration, Token: token}
	return s.endSessions(ctx, proof, func(q authorityQueries, _ core.Account) (int64, error) {
		for _, serverID := range unlinkServerIDs {
			removed, err := q.suppressLink(ctx, account.ID, serverID, now, true)
			if err != nil {
				return 0, fmt.Errorf("remove media link: %w", err)
			}
			if removed == 0 {
				continue
			}
			if err = q.blockMatch(ctx, account.ID, serverID); err != nil {
				return 0, fmt.Errorf("block username match: %w", err)
			}
		}
		return q.changePassword(ctx, account, newHash)
	})
}

// EndSessions ends every session of the account.
func (s *authorityStore) EndSessions(ctx context.Context, holder core.SessionProof) (core.Account, error) {
	return s.endSessions(ctx, holder, func(q authorityQueries, account core.Account) (int64, error) {
		return q.advanceSessionGeneration(ctx, account)
	})
}

func (s *authorityStore) endSessions(
	ctx context.Context, holder core.SessionProof, change func(authorityQueries, core.Account) (int64, error),
) (core.Account, error) {
	var updated core.Account
	err := s.run(ctx, func(q authorityQueries) error {
		account, err := proveSession(ctx, q, holder)
		if err != nil {
			return err
		}
		rows, err := change(q, account)
		if err != nil {
			return fmt.Errorf("change account credentials: %w", err)
		}
		if rows != 1 {
			return core.ErrAccountChanged
		}
		if err = q.deleteAccountSessions(ctx, account.ID); err != nil {
			return fmt.Errorf("delete account sessions: %w", err)
		}
		updated, err = q.account(ctx, account.ID)
		return err
	})
	return updated, err
}

type accountSessionStore struct {
	pool   *sql.DB
	driver config.Driver
	clock  core.Clock
}

var _ core.AccountSessionStore = (*accountSessionStore)(nil)

// NewAccountSessionStore returns the owner's view of persisted sessions.
func NewAccountSessionStore(pool *sql.DB, driver config.Driver, clock core.Clock) (core.AccountSessionStore, error) {
	if pool == nil || clock == nil {
		return nil, fmt.Errorf("account session store: %w", core.ErrInvalidArgument)
	}
	if driver != config.DriverSQLite && driver != config.DriverPostgres {
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
	return &accountSessionStore{pool: pool, driver: driver, clock: clock}, nil
}

type storedSession struct {
	token   string
	session core.AccountSession
}

func (s *accountSessionStore) ListAccountSessions(
	ctx context.Context, account core.Account, currentToken string,
) ([]core.AccountSession, error) {
	stored, err := s.load(ctx, account)
	if err != nil {
		return nil, err
	}
	current := storedToken(currentToken)
	sessions := make([]core.AccountSession, 0, len(stored))
	for _, item := range stored {
		item.session.Current = item.token == current
		sessions = append(sessions, item.session)
	}
	return sessions, nil
}

func (s *accountSessionStore) EndAccountSession(ctx context.Context, account core.Account, sessionID string) error {
	stored, err := s.load(ctx, account)
	if err != nil {
		return err
	}
	for _, item := range stored {
		if item.session.ID != sessionID {
			continue
		}
		deleteCtx, cancel := context.WithTimeout(inTime(ctx), sessionOperationLimit)
		defer cancel()
		_, err = s.pool.ExecContext(deleteCtx, "DELETE FROM sessions WHERE token = $1 AND account_id = $2", item.token, account.ID)
		if err != nil {
			return fmt.Errorf("end session: %w", errors.Join(core.ErrSessionStore, poolError(s.pool, err)))
		}
		return nil
	}
	return fmt.Errorf("find session: %w", core.ErrNotFound)
}

func (s *accountSessionStore) load(ctx context.Context, account core.Account) (_ []storedSession, retErr error) {
	ctx, cancel := context.WithTimeout(inTime(ctx), sessionOperationLimit)
	defer cancel()
	now := (&sessionStore{driver: s.driver}).expiryValue(s.clock.Now())
	rows, err := s.pool.QueryContext(ctx,
		"SELECT token, data FROM sessions WHERE account_id = $1 AND expiry > $2 ORDER BY expiry DESC, token LIMIT $3",
		account.ID, now, core.MaxAccountSessions)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", errors.Join(core.ErrSessionStore, poolError(s.pool, err)))
	}
	defer func() { retErr = errors.Join(retErr, rows.Close()) }()
	sessions := make([]storedSession, 0, 4)
	for rows.Next() {
		var token string
		var data []byte
		if err := rows.Scan(&token, &data); err != nil {
			return nil, fmt.Errorf("read session: %w", errors.Join(core.ErrSessionStore, err))
		}
		if session, live := accountSession(token, data, account.SessionGeneration); live {
			sessions = append(sessions, storedSession{token: token, session: session})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read sessions: %w", errors.Join(core.ErrSessionStore, err))
	}
	return sessions, nil
}

// accountSession decodes one session. A session from an older generation is no
// longer accepted, so it is not live.
func accountSession(token string, data []byte, generation int64) (core.AccountSession, bool) {
	expires, values, err := (scs.GobCodec{}).Decode(data)
	if err != nil {
		return core.AccountSession{}, false
	}
	if stored, ok := values[core.SessionGenerationKey].(int64); ok && stored != generation || !ok && generation != 0 {
		return core.AccountSession{}, false
	}
	digest := sha256.Sum256([]byte(sessionIDContext + token))
	session := core.AccountSession{ID: hex.EncodeToString(digest[:16]), ExpiresAt: core.NormalizeTime(expires)}
	if agent, ok := values[core.SessionUserAgentKey].(string); ok {
		session.UserAgent = agent
	}
	if started, ok := values[core.SessionStartedKey].(int64); ok {
		session.StartedAt = time.UnixMicro(started).UTC()
	}
	return session, true
}
