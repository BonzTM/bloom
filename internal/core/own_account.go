package core

import (
	"context"
	"errors"
	"time"
)

// MaxAccountSessions bounds the sessions listed for one account.
const MaxAccountSessions = 100

var (
	// ErrNoLocalPassword reports a password change on an account without one.
	ErrNoLocalPassword = errors.New("this account has no Bloom password")
	// ErrRecentSignInRequired reports a sensitive change on an account without a
	// password after its sign-in is no longer recent.
	ErrRecentSignInRequired = errors.New("sign out and sign in again, then retry")
	// ErrAccountChanged reports that the account changed since the request read
	// it, for example because another session changed the password first.
	ErrAccountChanged = errors.New("the account changed; sign in again")
)

// SessionProof is what a request knew about its session when it was accepted. A
// change that follows a slow step, such as a password check or a call to a media
// server, proves it again in its own transaction: by then the owner may have
// changed the password, ended the session, or lost the account.
type SessionProof struct {
	AccountID  string
	Generation int64
	// Token is the session's own token. It is never stored or logged.
	Token string
}

// OwnAccountManager changes the signed-in account's credentials and ends its
// sessions. The first two methods end every session that carries the old generation and
// return the account with the new one.
type OwnAccountManager interface {
	// ChangePassword needs the session that asked for it, by its token. It also removes the account's links on the listed servers.
	ChangePassword(ctx context.Context, account Account, token, newHash string, unlinkServerIDs []string, now time.Time) (Account, error)
	EndSessions(ctx context.Context, holder SessionProof) (Account, error)
	// UnlinkMediaUser removes the account's own link.
	UnlinkMediaUser(ctx context.Context, holder SessionProof, mediaServerID string, now time.Time) error
}

// AccountSession is one live browser session as its owner sees it. ID is a
// digest: it neither is nor reveals the session token.
type AccountSession struct {
	ID        string
	UserAgent string
	StartedAt time.Time
	ExpiresAt time.Time
	Current   bool
}

// AccountSessionStore lists and ends the live sessions of one account.
type AccountSessionStore interface {
	ListAccountSessions(ctx context.Context, account Account, currentToken string) ([]AccountSession, error)
	EndAccountSession(ctx context.Context, account Account, sessionID string) error
}
