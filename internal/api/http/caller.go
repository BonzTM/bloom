package http

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// A caller is an account. It signed in with a session or with an API key, and only
// this file knows which one (ADR 0017). Handlers ask accountFrom. A route that needs
// a person in a browser says so with sessionOnly.

const (
	apiKeyHeader        = "X-Api-Key" //nolint:gosec // The name of a header, no credential.
	authorizationHeader = "Authorization"
	apiKeyCallsPerMin   = 600

	reasonMediaSignInEnded = "media_sign_in_ended"
)

// apiKeyCall marks a request that came with a key instead of a session.
type apiKeyCall struct{}

// callerHandler sends a request with a key past the session, so a cookie beside it
// does not count. bySession reads the session before it calls handler.
func (s *Server) callerHandler(bySession, handler http.Handler) http.Handler {
	if s.apiKeys == nil {
		return bySession
	}
	byKey := s.apiKeyMiddleware(handler)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(presentedAPIKeys(r.Header)) > 0 {
			byKey.ServeHTTP(w, r)
			return
		}
		bySession.ServeHTTP(w, r)
	})
}

// presentedAPIKeys returns the different keys of a request. A Bearer token without
// the prefix is no key: a sign-in proxy can add its own to each request of a browser.
func presentedAPIKeys(header http.Header) []string {
	keys := slices.Clone(header.Values(apiKeyHeader))
	for _, value := range header.Values(authorizationHeader) {
		scheme, token, _ := strings.Cut(strings.TrimSpace(value), " ")
		if token = strings.TrimSpace(token); strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(token, core.APIKeyPrefix) {
			keys = append(keys, token)
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// apiKeyMiddleware finds the account of a key, or refuses the request.
func (s *Server) apiKeyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Add("Vary", apiKeyHeader+", "+authorizationHeader)
		holder, refusal := s.identifyAPIKey(r)
		if refusal.err == nil {
			allowed, retry := s.apiKeyCalls.allow(holder.Key.ID)
			if !allowed {
				refusal = apiKeyRefusal{reason: "rate_limited", err: errAPIKeyRateLimited, retry: retry}
			}
		}
		if refusal.err != nil {
			s.refuseAPIKey(w, r, holder, refusal)
			return
		}
		ctx := context.WithValue(r.Context(), accountKey, holder.Account)
		ctx = context.WithValue(ctx, apiKeyCallKey, apiKeyCall{})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// apiKeyRefusal says in the security log why a key does not work. The caller only
// learns that it does not.
type apiKeyRefusal struct {
	reason string
	err    error
	retry  time.Duration
}

func (s *Server) identifyAPIKey(r *http.Request) (core.APIKeyHolder, apiKeyRefusal) {
	keys := presentedAPIKeys(r.Header)
	if len(keys) != 1 {
		return core.APIKeyHolder{}, apiKeyRefusal{reason: "several_keys", err: errAuthenticationRequired}
	}
	hash, err := core.ParseAPIKey(keys[0])
	if err != nil {
		return core.APIKeyHolder{}, s.wrongAPIKey(r)
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.authOperationTimeout)
	defer cancel()
	holder, err := s.apiKeys.FindAPIKey(ctx, hash)
	if errors.Is(err, core.ErrNotFound) {
		return core.APIKeyHolder{}, s.wrongAPIKey(r)
	}
	if err != nil {
		return core.APIKeyHolder{}, apiKeyRefusal{reason: "internal_error", err: err}
	}
	refusal := s.endedAPIKey(ctx, holder)
	if refusal.reason != reasonMediaSignInEnded || !holder.Refused() {
		return holder, refusal
	}
	// Asking the media server about a refused user can lift the refusal, so look again.
	if holder, err = s.apiKeys.FindAPIKey(ctx, hash); err != nil {
		return core.APIKeyHolder{}, apiKeyRefusal{reason: "internal_error", err: err}
	}
	return holder, s.endedAPIKey(ctx, holder)
}

// wrongAPIKey counts an unknown key against its address, as a wrong password. Bloom
// has looked for the key already, so a valid one never waits for a wrong one.
func (s *Server) wrongAPIKey(r *http.Request) apiKeyRefusal {
	allowed, retry := s.wrongAPIKeys.allowOne("ip:" + clientIP(r, s.trustedProxyCIDRs))
	if !allowed {
		return apiKeyRefusal{reason: "rate_limited", err: errAPIKeyRateLimited, retry: retry}
	}
	return apiKeyRefusal{reason: "unknown_key", err: errAuthenticationRequired}
}

// endedAPIKey refuses a known key whose time is over or whose account cannot sign in.
func (s *Server) endedAPIKey(ctx context.Context, holder core.APIKeyHolder) apiKeyRefusal {
	switch {
	case holder.Key.Ended(s.clockNow()):
		return apiKeyRefusal{reason: "key_expired", err: errAuthenticationRequired}
	case holder.Account.Disabled:
		return apiKeyRefusal{reason: "account_disabled", err: errAuthenticationRequired}
	case !holder.MediaOnly:
		return apiKeyRefusal{}
	}
	allowed, err := s.mediaUserMaySignIn(ctx, holder.Links)
	if err != nil {
		return apiKeyRefusal{reason: "internal_error", err: err}
	}
	if !allowed {
		return apiKeyRefusal{reason: reasonMediaSignInEnded, err: errAuthenticationRequired}
	}
	return apiKeyRefusal{}
}

// mediaUserMaySignIn asks about the media users of an account without another way to
// sign in.
func (s *Server) mediaUserMaySignIn(ctx context.Context, links []core.APIKeyLink) (bool, error) {
	for _, link := range links {
		if s.mediaSessions != nil {
			err := s.mediaSessions.Check(ctx, link.MediaSession)
			if errors.Is(err, core.ErrMediaSessionEnded) {
				continue
			}
			if err != nil {
				return false, err
			}
		}
		if !link.Refused {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) refuseAPIKey(w http.ResponseWriter, r *http.Request, holder core.APIKeyHolder, refusal apiKeyRefusal) {
	if refusal.retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(refusal.retry)))
	}
	s.emitAPIKeyAudit(r, holder.Account.ID, "auth.api_key", apiKeyResource(holder.Key.ID), telemetry.AuditFailure, refusal.reason)
	writeError(w, r, s.logger, refusal.err)
}

func retryAfterSeconds(retry time.Duration) int {
	return max(1, int((retry+time.Second-1)/time.Second))
}

// requireSession refuses a key on a route that changes how people sign in.
func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.refusesAPIKey(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// refusesAPIKey answers a request with a key, and nobody else. A handler asks it itself
// when only the body tells whether the change is one for a person in a browser.
func (s *Server) refusesAPIKey(w http.ResponseWriter, r *http.Request) bool {
	if _, byKey := r.Context().Value(apiKeyCallKey).(apiKeyCall); !byKey {
		return false
	}
	account, _ := accountFrom(r.Context())
	s.emitAPIKeyAudit(r, account.ID, "auth.api_key", routeResource(r), telemetry.AuditDenied, codeSessionRequired)
	writeError(w, r, s.logger, core.ErrSessionRequired)
	return true
}

// sessionToken returns the token of the browser session, or nothing for a key.
func (s *Server) sessionToken(ctx context.Context) string {
	if sessionState(ctx) == nil {
		return ""
	}
	return s.sessions.Token(ctx)
}
