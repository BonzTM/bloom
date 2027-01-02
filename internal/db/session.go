package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

const (
	sessionCleanupEvery       = 64
	sessionCleanupBatch       = 128
	sessionOperationLimit     = 5 * time.Second
	sessionCleanupBackoffBase = time.Second
	sessionCleanupBackoffCap  = 5 * time.Minute
)

type sessionStore struct {
	pool    *sql.DB
	driver  config.Driver
	metrics SessionCleanupMetrics
	logger  *slog.Logger
	clock   core.Clock

	cleanupMu          sync.Mutex
	cleanupCommits     uint32
	cleanupPending     bool
	cleanupRunning     bool
	cleanupFailures    uint8
	cleanupNextAttempt time.Time
}

// SessionCleanupMetrics records bounded cleanup failures without session labels.
type SessionCleanupMetrics interface {
	IncSessionCleanupFailure()
}

type nopSessionCleanupMetrics struct{}

func (nopSessionCleanupMetrics) IncSessionCleanupFailure() {}

var _ scs.CtxStore = (*sessionStore)(nil)

type oidcFlowStore struct{ pool *sql.DB }

var _ core.OIDCFlowStore = (*oidcFlowStore)(nil)

// NewOIDCFlowStore returns the atomic persistent claim boundary for OIDC flows.
func NewOIDCFlowStore(pool *sql.DB) (core.OIDCFlowStore, error) {
	if pool == nil {
		return nil, errors.New("OIDC flow store: nil database pool")
	}
	return &oidcFlowStore{pool: pool}, nil
}

func (s *oidcFlowStore) ClaimOIDCFlow(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(inTime(ctx), sessionOperationLimit)
	defer cancel()
	digest := sha256.Sum256([]byte(token))
	storedToken := base64.RawURLEncoding.EncodeToString(digest[:])
	result, err := s.pool.ExecContext(ctx, "DELETE FROM sessions WHERE token = $1", storedToken)
	if err != nil {
		return false, fmt.Errorf("claim OIDC flow: %w", errors.Join(core.ErrSessionStore, poolError(s.pool, err)))
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read OIDC flow claim result: %w", errors.Join(core.ErrSessionStore, err))
	}
	if rows > 1 {
		return false, fmt.Errorf("claim OIDC flow removed %d sessions: %w", rows, core.ErrSessionStore)
	}
	return rows == 1, nil
}

// NewSessionStore returns Bloom's context-aware SCS database adapter.
func NewSessionStore(
	pool *sql.DB,
	driver config.Driver,
	metrics SessionCleanupMetrics,
	logger *slog.Logger,
	clock core.Clock,
) (scs.CtxStore, error) {
	if pool == nil {
		return nil, errors.New("session store: nil database pool")
	}
	if logger == nil {
		return nil, errors.New("session store: nil logger")
	}
	if clock == nil {
		return nil, errors.New("session store: nil clock")
	}
	switch driver {
	case config.DriverSQLite, config.DriverPostgres:
		if metrics == nil {
			metrics = nopSessionCleanupMetrics{}
		}
		return &sessionStore{pool: pool, driver: driver, metrics: metrics, logger: logger, clock: clock}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *sessionStore) Find(token string) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sessionOperationLimit)
	defer cancel()
	return s.FindCtx(ctx, token)
}

func (s *sessionStore) Commit(token string, data []byte, expiry time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), sessionOperationLimit)
	defer cancel()
	return s.CommitCtx(ctx, token, data, expiry)
}

func (s *sessionStore) Delete(token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), sessionOperationLimit)
	defer cancel()
	return s.DeleteCtx(ctx, token)
}

func (s *sessionStore) FindCtx(ctx context.Context, token string) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(inTime(ctx), sessionOperationLimit)
	defer cancel()
	query := "SELECT data, account_id, expiry FROM sessions WHERE token = $1 AND expiry > $2"
	var data []byte
	var expiry storedExpiry
	var accountID sql.NullString
	err := s.pool.QueryRowContext(ctx, query, token, s.expiryValue(s.clock.Now())).Scan(&data, &accountID, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find session: %w", errors.Join(core.ErrSessionStore, poolError(s.pool, err)))
	}
	if !accountID.Valid {
		if err = s.adoptSession(ctx, token, data); err != nil {
			return nil, false, err
		}
	}
	core.MarkSessionLoaded(ctx, token, expiry.Time)
	return data, true, nil
}

func (s *sessionStore) CommitCtx(ctx context.Context, token string, data []byte, expiry time.Time) error {
	ctx, cancel := context.WithTimeout(inTime(ctx), sessionOperationLimit)
	defer cancel()
	owner := decodeSessionOwner(data)
	query := sessionUpsertQuery
	if core.SessionTokenWasLoaded(ctx, token) {
		query = sessionUpdateQuery
	}
	if _, err := s.pool.ExecContext(ctx, query, token, data, s.expiryValue(expiry),
		owner.accountID, owner.mediaServerID, owner.mediaUserID); err != nil {
		return fmt.Errorf("commit session: %w", errors.Join(core.ErrSessionStore, poolError(s.pool, err)))
	}
	s.maybeCleanup(ctx)
	return nil
}

const (
	sessionUpsertQuery = "INSERT INTO sessions (token, data, expiry, account_id, media_server_id, media_user_id) VALUES ($1, $2, $3, $4, $5, $6) " +
		"ON CONFLICT (token) DO UPDATE SET data = EXCLUDED.data, expiry = EXCLUDED.expiry, account_id = EXCLUDED.account_id, " +
		"media_server_id = EXCLUDED.media_server_id, media_user_id = EXCLUDED.media_user_id"
	sessionUpdateQuery = "UPDATE sessions SET data = $2, expiry = $3, account_id = $4, " +
		"media_server_id = $5, media_user_id = $6 WHERE token = $1"
)

// sessionOwner holds the session values that are copied to columns, so that
// sessions can be found by account and by media identity.
type sessionOwner struct {
	accountID, mediaServerID, mediaUserID sql.NullString
}

// decodeSessionOwner reads the owner from encoded session data. Every value is
// NULL for a session without an account, such as one that carries an OIDC flow.
func decodeSessionOwner(data []byte) sessionOwner {
	_, values, err := (scs.GobCodec{}).Decode(data)
	if err != nil {
		return sessionOwner{}
	}
	column := func(key string) sql.NullString {
		value, ok := values[key].(string)
		return sql.NullString{String: value, Valid: ok && value != ""}
	}
	return sessionOwner{
		accountID:     column(core.SessionAccountIDKey),
		mediaServerID: column(core.SessionMediaServerKey), mediaUserID: column(core.SessionMediaUserKey),
	}
}

// adoptSession fills the account of a session that was stored before the column
// existed. Until then the session is neither listed nor deleted by account.
func (s *sessionStore) adoptSession(ctx context.Context, token string, data []byte) error {
	owner := decodeSessionOwner(data)
	if !owner.accountID.Valid {
		return nil
	}
	_, err := s.pool.ExecContext(ctx,
		"UPDATE sessions SET account_id = $2 WHERE token = $1 AND account_id IS NULL", token, owner.accountID)
	if err != nil {
		return fmt.Errorf("record session account: %w", errors.Join(core.ErrSessionStore, poolError(s.pool, err)))
	}
	return nil
}

func (s *sessionStore) DeleteCtx(ctx context.Context, token string) error {
	ctx, cancel := context.WithTimeout(inTime(ctx), sessionOperationLimit)
	defer cancel()
	if _, err := s.pool.ExecContext(ctx, "DELETE FROM sessions WHERE token = $1", token); err != nil {
		return fmt.Errorf("delete session: %w", errors.Join(core.ErrSessionStore, poolError(s.pool, err)))
	}
	return nil
}

func (s *sessionStore) maybeCleanup(parent context.Context) {
	if !s.beginCleanup() {
		return
	}
	err := s.cleanupExpired(parent)
	firstFailure := s.finishCleanup(err)
	if err != nil {
		s.metrics.IncSessionCleanupFailure()
	}
	if firstFailure {
		s.logger.Error("session cleanup failed", "error", err)
	}
}

func (s *sessionStore) beginCleanup() bool {
	s.cleanupMu.Lock()
	defer s.cleanupMu.Unlock()
	if s.cleanupCommits < sessionCleanupEvery {
		s.cleanupCommits++
	}
	if s.cleanupRunning {
		return false
	}
	if s.cleanupPending && s.clock.Now().Before(s.cleanupNextAttempt) {
		return false
	}
	if !s.cleanupPending && s.cleanupCommits < sessionCleanupEvery {
		return false
	}
	s.cleanupRunning = true
	s.cleanupCommits = 0
	return true
}

func (s *sessionStore) finishCleanup(err error) bool {
	s.cleanupMu.Lock()
	defer s.cleanupMu.Unlock()
	firstFailure := err != nil && !s.cleanupPending
	s.cleanupRunning = false
	if err == nil {
		s.cleanupPending = false
		s.cleanupFailures = 0
		s.cleanupNextAttempt = time.Time{}
		return firstFailure
	}
	s.cleanupPending = true
	if s.cleanupFailures < 255 {
		s.cleanupFailures++
	}
	s.cleanupNextAttempt = s.clock.Now().Add(sessionCleanupBackoff(s.cleanupFailures))
	return firstFailure
}

func sessionCleanupBackoff(failures uint8) time.Duration {
	if failures <= 1 {
		return sessionCleanupBackoffBase
	}
	shift := min(failures-1, 9)
	delay := sessionCleanupBackoffBase * time.Duration(1<<shift)
	return min(delay, sessionCleanupBackoffCap)
}

func (s *sessionStore) cleanupExpired(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, sessionOperationLimit)
	defer cancel()
	expired := "SELECT token FROM sessions WHERE expiry < $1 ORDER BY expiry LIMIT $2"
	if s.driver == config.DriverPostgres {
		// The delete of a media server can hold some of them. The next cleanup takes those.
		expired += " FOR UPDATE SKIP LOCKED"
	}
	query := "DELETE FROM sessions WHERE token IN (" + expired + ")"
	if _, err := s.pool.ExecContext(ctx, query, s.expiryValue(s.clock.Now()), sessionCleanupBatch); err != nil {
		return fmt.Errorf("cleanup expired sessions: %w", err)
	}
	return nil
}

// storedExpiry reads what expiryValue wrote: microseconds from SQLite, a time from
// PostgreSQL.
type storedExpiry struct{ time.Time }

// Scan implements sql.Scanner.
func (e *storedExpiry) Scan(value any) error {
	switch value := value.(type) {
	case int64:
		e.Time = time.UnixMicro(value).UTC()
	case time.Time:
		e.Time = value.UTC()
	default:
		return fmt.Errorf("session expiry has type %T", value)
	}
	return nil
}

func (s *sessionStore) expiryValue(expiry time.Time) any {
	normalized := core.NormalizeTime(expiry)
	if s.driver == config.DriverSQLite {
		return normalized.UnixMicro()
	}
	return normalized
}
