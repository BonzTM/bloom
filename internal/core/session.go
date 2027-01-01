package core

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrSessionStore classifies a system failure from server-side session persistence.
var ErrSessionStore = errors.New("session store failure")

const (
	// SessionAccountIDKey names the session value that holds the account id. The
	// session store copies it to a column, so an account can find its sessions.
	SessionAccountIDKey = "account_id"
	// SessionGenerationKey names the session value that holds the account's
	// session generation at sign-in. Sessions from before the value existed read
	// as zero, which is the generation every account starts with.
	SessionGenerationKey = "session_generation"
	// SessionMediaServerKey and SessionMediaUserKey name the media identity that
	// signed in. Removing its link ends the session.
	SessionMediaServerKey = "media_server_id"
	// SessionMediaUserKey names the media user of SessionMediaServerKey.
	SessionMediaUserKey = "media_user_id"
	// SessionMediaEpochKey holds the link's sign-in epoch from the sign-in.
	SessionMediaEpochKey = "media_epoch"
	// SessionAuthenticatedKey names the last time the person proved a credential.
	// It does not move when only the session token is renewed.
	SessionAuthenticatedKey = "authenticated_at"
	// SessionStartedKey names the sign-in time that the owner sees.
	SessionStartedKey = "started_at"
	// SessionUserAgentKey names the browser that the owner sees.
	SessionUserAgentKey = "user_agent"
)

type sessionLoadTrackingKey struct{}

type sessionLoadTracking struct {
	mu     sync.Mutex
	tokens map[string]struct{}
	expiry time.Time
}

// WithSessionLoadTracking adds request-local state that lets a session store
// distinguish a new token from a token loaded earlier in the same request.
func WithSessionLoadTracking(ctx context.Context) context.Context {
	tracking := &sessionLoadTracking{tokens: make(map[string]struct{}, 1)}
	return context.WithValue(ctx, sessionLoadTrackingKey{}, tracking)
}

// MarkSessionLoaded records that token existed when the current request read it,
// and when the stored session ends.
func MarkSessionLoaded(ctx context.Context, token string, expiry time.Time) {
	tracking, ok := ctx.Value(sessionLoadTrackingKey{}).(*sessionLoadTracking)
	if !ok {
		return
	}
	tracking.mu.Lock()
	defer tracking.mu.Unlock()
	tracking.tokens[token] = struct{}{}
	tracking.expiry = expiry
}

// LoadedSessionExpiry returns when the stored session of this request ends. It
// reports false when the store did not tell.
func LoadedSessionExpiry(ctx context.Context) (time.Time, bool) {
	tracking, ok := ctx.Value(sessionLoadTrackingKey{}).(*sessionLoadTracking)
	if !ok {
		return time.Time{}, false
	}
	tracking.mu.Lock()
	defer tracking.mu.Unlock()
	return tracking.expiry, !tracking.expiry.IsZero()
}

// SessionTokenWasLoaded reports whether token existed earlier in this request.
func SessionTokenWasLoaded(ctx context.Context, token string) bool {
	tracking, ok := ctx.Value(sessionLoadTrackingKey{}).(*sessionLoadTracking)
	if !ok {
		return false
	}
	tracking.mu.Lock()
	defer tracking.mu.Unlock()
	_, loaded := tracking.tokens[token]
	return loaded
}
