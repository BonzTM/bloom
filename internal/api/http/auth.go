package http

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	sessionCookieName    = "bloom_session"
	sessionAccountIDKey  = core.SessionAccountIDKey
	maxSessionAgentBytes = 256
)

var (
	errAuthenticationRequired = errors.New("authentication required")
	errRateLimited            = errors.New("too many login attempts")
	errAPIKeyRateLimited      = errors.New("too many calls with this API key, or too many unknown keys")
	errAuthenticationBusy     = errors.New("authentication capacity exhausted")
	errMethodNotAllowed       = errors.New("method not allowed")
)

type auditEmitter interface {
	Emit(ctx context.Context, event telemetry.AuditEvent) error
}

func accountFrom(ctx context.Context) (core.Account, bool) {
	account, ok := ctx.Value(accountKey).(core.Account)
	return account, ok
}

func permissionsFrom(ctx context.Context) ([]core.Permission, bool) {
	permissions, ok := ctx.Value(permissionsKey).([]core.Permission)
	return permissions, ok
}

func authorizationSnapshotFrom(ctx context.Context) (core.AuthorizationSnapshot, bool) {
	snapshot, ok := ctx.Value(authorizationSnapshotKey).(core.AuthorizationSnapshot)
	return snapshot, ok
}

func (s *Server) sessionAccountMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, reason, err := s.loadSessionAccount(r.Context())
		if reason != "" {
			actor := account.ID
			if actor == "" {
				actor = "anonymous"
			}
			s.emitAuthAudit(r, actor, "auth.session", routeResource(r), telemetry.AuditFailure, reason, clientIP(r, s.trustedProxyCIDRs))
		}
		if err != nil {
			writeError(w, r, s.logger, err)
			return
		}
		ctx := context.WithValue(r.Context(), accountKey, account)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) optionalSessionAccountMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := sessionState(r.Context())
		if state == nil || !state.inbound {
			next.ServeHTTP(w, r)
			return
		}
		account, reason, err := s.loadSessionAccount(r.Context())
		if err != nil {
			actor := account.ID
			if actor == "" {
				actor = "anonymous"
			}
			s.emitAuthAudit(r, actor, "auth.session", routeResource(r), telemetry.AuditFailure, reason, clientIP(r, s.trustedProxyCIDRs))
			writeError(w, r, s.logger, err)
			return
		}
		ctx := context.WithValue(r.Context(), accountKey, account)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) permissionSetMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, ok := accountFrom(r.Context())
		if !ok {
			writeError(w, r, s.logger, errAuthenticationRequired)
			return
		}
		permissions, err := s.loadAccountPermissions(r.Context(), account.ID)
		if err != nil {
			writeError(w, r, s.logger, err)
			return
		}
		ctx := context.WithValue(r.Context(), permissionsKey, permissions)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) authorizationSnapshotMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, ok := accountFrom(r.Context())
		if !ok {
			writeError(w, r, s.logger, errAuthenticationRequired)
			return
		}
		snapshot, err := s.loadAuthorizationSnapshot(r.Context(), account.ID)
		if err != nil {
			writeError(w, r, s.logger, err)
			return
		}
		ctx := context.WithValue(r.Context(), authorizationSnapshotKey, snapshot)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) loadAccountPermissions(ctx context.Context, accountID string) ([]core.Permission, error) {
	authCtx, cancel := context.WithTimeout(ctx, s.authOperationTimeout)
	defer cancel()
	permissions, err := s.authorizer.Permissions(authCtx, accountID)
	if err != nil {
		return nil, err
	}
	return permissions, authCtx.Err()
}

func (s *Server) loadSessionAccount(ctx context.Context) (core.Account, string, error) {
	state := sessionState(ctx)
	id := s.sessions.GetString(ctx, sessionAccountIDKey)
	if id == "" {
		if state != nil && state.inbound {
			if state.resolved {
				return core.Account{}, "invalid_session", s.destroyInvalidSession(ctx)
			}
			state.clearCookie = true
			return core.Account{}, "invalid_session", errAuthenticationRequired
		}
		return core.Account{}, "missing_session", errAuthenticationRequired
	}
	accountCtx, cancel := context.WithTimeout(ctx, s.authOperationTimeout)
	defer cancel()
	account, err := s.accounts.GetAccount(accountCtx, id)
	if errors.Is(err, core.ErrNotFound) {
		return core.Account{ID: id}, "account_deleted", s.destroyInvalidSession(ctx)
	}
	if err != nil {
		return core.Account{ID: id}, "internal_error", err
	}
	if account.Disabled {
		return account, "account_disabled", s.destroyInvalidSession(ctx)
	}
	if s.sessions.GetInt64(ctx, core.SessionGenerationKey) != account.SessionGeneration {
		return account, "session_revoked", s.destroyInvalidSession(ctx)
	}
	if err = s.checkMediaSession(ctx, account.ID); err != nil {
		if errors.Is(err, core.ErrMediaSessionEnded) {
			return account, "media_sign_in_ended", s.destroyInvalidSession(ctx)
		}
		return account, "internal_error", err
	}
	return account, "", nil
}

func (s *Server) destroyInvalidSession(ctx context.Context) error {
	if err := s.sessions.Destroy(ctx); err != nil {
		return err
	}
	return errAuthenticationRequired
}

func (s *Server) checkMediaSession(ctx context.Context, accountID string) error {
	serverID := s.sessions.GetString(ctx, core.SessionMediaServerKey)
	if serverID == "" || s.mediaSessions == nil {
		return nil
	}
	return s.mediaSessions.Check(ctx, core.MediaSession{
		AccountID: accountID, MediaServerID: serverID,
		MediaUserID:     s.sessions.GetString(ctx, core.SessionMediaUserKey),
		Epoch:           s.sessions.GetInt64(ctx, core.SessionMediaEpochKey),
		AuthenticatedAt: time.UnixMicro(s.sessions.GetInt64(ctx, core.SessionAuthenticatedKey)),
	})
}

// putAccountSession starts a new browser session for an account under a fresh
// token. The generation comes from the same read that authenticated the
// account, so a password change or a disable that commits in between ends this
// session too.
func (s *Server) putAccountSession(r *http.Request, account core.Account, media core.MediaSession) error {
	ctx := r.Context()
	if err := s.sessions.RenewToken(ctx); err != nil {
		return err
	}
	s.sessions.Put(ctx, sessionAccountIDKey, account.ID)
	s.sessions.Put(ctx, core.SessionGenerationKey, account.SessionGeneration)
	s.sessions.Put(ctx, core.SessionStartedKey, s.clockNow().UnixMicro())
	s.sessions.Put(ctx, core.SessionAuthenticatedKey, s.clockNow().UnixMicro())
	if media.MediaServerID != "" {
		s.sessions.Put(ctx, core.SessionMediaServerKey, media.MediaServerID)
		s.sessions.Put(ctx, core.SessionMediaUserKey, media.MediaUserID)
		s.sessions.Put(ctx, core.SessionMediaEpochKey, media.Epoch)
	} else {
		s.sessions.Remove(ctx, core.SessionMediaServerKey)
		s.sessions.Remove(ctx, core.SessionMediaUserKey)
		s.sessions.Remove(ctx, core.SessionMediaEpochKey)
	}
	s.sessions.Put(ctx, core.SessionUserAgentKey, boundedUserAgent(r.UserAgent()))
	return nil
}

func boundedUserAgent(value string) string {
	value = strings.ToValidUTF8(value, "")
	if len(value) > maxSessionAgentBytes {
		value = strings.ToValidUTF8(value[:maxSessionAgentBytes], "")
	}
	return value
}
