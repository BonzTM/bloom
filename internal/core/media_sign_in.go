package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// MaxMediaSignInServers bounds the sign-in choices offered by the login page.
	MaxMediaSignInServers = 20
	fallbackMediaUsername = "media-user"
)

var (
	// ErrMediaAccountConflict reports a verified media user whose username or
	// unproven link belongs to an existing Bloom account. Bloom never signs the
	// media user in to that account.
	ErrMediaAccountConflict = errors.New("a Bloom account already uses this username; sign in to it and link the media server from your account page, or ask an administrator")
	// ErrMediaUserUnlinked reports a media user whose link an administrator removed.
	ErrMediaUserUnlinked = errors.New("an administrator removed the link for this media user")
	// ErrMediaSignInProvisioningDisabled reports a verified media user without a
	// Bloom account while the server has no default role.
	ErrMediaSignInProvisioningDisabled = errors.New("this media user has no Bloom account; ask an administrator to link one")
	// ErrMediaSignInChanged reports that Bloom changed a user of the server while
	// the server checked the password, so the answer may be out of date.
	ErrMediaSignInChanged = errors.New("the media server's users changed during the sign-in; try again")
	// ErrMediaSignInDisabled reports a server that does not offer sign-in.
	ErrMediaSignInDisabled = fmt.Errorf("media-server sign-in: %w", ErrNotFound)
)

// MediaServerSignIn is one server's sign-in configuration.
type MediaServerSignIn struct {
	MediaServerID string
	Name          string
	Enabled       bool
	// DefaultRoleID and DefaultRole are empty when sign-in must not create accounts.
	DefaultRoleID string
	DefaultRole   string
	// MatchUsernames trusts that an equal username is the same person.
	MatchUsernames bool
	// Epoch rises with every change that Bloom makes to a user of the server.
	Epoch int64
}

// MediaSignInServer is one public sign-in choice.
type MediaSignInServer struct {
	ID   string
	Name string
}

// MediaServerSignInChange replaces one server's sign-in configuration.
type MediaServerSignInChange struct {
	MediaServerID  string
	Enabled        bool
	DefaultRoleID  string
	MatchUsernames bool
	Now            time.Time
}

// MediaSignInSettings reads and changes per-server sign-in configuration.
type MediaSignInSettings interface {
	ListMediaServerSignIns(ctx context.Context) ([]MediaSignInServer, error)
	GetMediaServerSignIn(ctx context.Context, mediaServerID string) (MediaServerSignIn, error)
	SetMediaServerSignIn(ctx context.Context, actorID string, change MediaServerSignInChange) (MediaServerSignIn, error)
}

// VerifiedMediaUser is a media user whose password the media server confirmed.
type VerifiedMediaUser struct {
	MediaServerID string
	User          MediaUser
	Now           time.Time
	// Epoch is the server's sign-in epoch from before the password was checked.
	Epoch int64
}

// Valid reports whether the identity is safe to persist.
func (u VerifiedMediaUser) Valid() bool {
	return ValidID(u.MediaServerID) && ValidAccountMediaUserID(u.User.ID) &&
		ValidMediaUsername(u.User.Name) && !u.Now.IsZero()
}

// MediaUserSignInResult reports the resolved Bloom principal.
type MediaUserSignInResult struct {
	Account     Account
	Provisioned bool
	// Role is the default role given to a provisioned account.
	Role string
	// Epoch is the link's sign-in epoch, which the new session must carry.
	Epoch int64
}

// MediaUserAccountStore atomically resolves, provisions, and links accounts for
// verified media users. The implementation owns transaction boundaries.
type MediaUserAccountStore interface {
	SignInMediaUser(ctx context.Context, user VerifiedMediaUser) (MediaUserSignInResult, error)
	LinkMediaUser(ctx context.Context, holder SessionProof, user VerifiedMediaUser) error
}

// MediaUserAuthenticator checks one media-server password.
type MediaUserAuthenticator interface {
	AuthenticateUser(ctx context.Context, mediaServerID, username, password string) (MediaUser, error)
}

// MediaIdentityProvider signs people in with media-server credentials. Bloom
// owns the account; the media user is a linked identity (ADR 0006 item 1). The
// two steps are separate so that each can have its own deadline.
type MediaIdentityProvider struct {
	settings MediaSignInSettings
	accounts MediaUserAccountStore
	servers  MediaUserAuthenticator
	clock    Clock
}

// NewMediaIdentityProvider validates dependencies.
func NewMediaIdentityProvider(
	settings MediaSignInSettings, accounts MediaUserAccountStore, servers MediaUserAuthenticator, clock Clock,
) (*MediaIdentityProvider, error) {
	if settings == nil || accounts == nil || servers == nil || clock == nil {
		return nil, fmt.Errorf("media identity provider: %w", ErrInvalidArgument)
	}
	return &MediaIdentityProvider{settings: settings, accounts: accounts, servers: servers, clock: clock}, nil
}

// Verify asks the media server to confirm the password. It never sends a
// password to a server on which the operator has not turned sign-in on.
func (p *MediaIdentityProvider) Verify(
	ctx context.Context, mediaServerID, username, password string,
) (VerifiedMediaUser, error) {
	settings, err := p.settings.GetMediaServerSignIn(ctx, mediaServerID)
	if err != nil {
		return VerifiedMediaUser{}, fmt.Errorf("load media-server sign-in: %w", err)
	}
	if !settings.Enabled {
		return VerifiedMediaUser{}, ErrMediaSignInDisabled
	}
	user, err := p.servers.AuthenticateUser(ctx, mediaServerID, username, password)
	if err != nil {
		return VerifiedMediaUser{}, fmt.Errorf("verify media user: %w", err)
	}
	return VerifiedMediaUser{MediaServerID: mediaServerID, User: user, Now: p.clock.Now(), Epoch: settings.Epoch}, nil
}

// SignIn resolves the verified media user to a Bloom account.
func (p *MediaIdentityProvider) SignIn(ctx context.Context, user VerifiedMediaUser) (MediaUserSignInResult, error) {
	return p.accounts.SignInMediaUser(ctx, user)
}

// Link attaches the verified media user to the signed-in account.
func (p *MediaIdentityProvider) Link(ctx context.Context, holder SessionProof, user VerifiedMediaUser) error {
	return p.accounts.LinkMediaUser(ctx, holder, user)
}

// AuthorizeLinkedMediaSignIn decides whether an existing link signs the media
// user in to its account. The caller first drops a link that yields to proof.
func AuthorizeLinkedMediaSignIn(account Account, link AccountMediaUser) error {
	switch {
	case link.SuppressedAt != nil:
		return ErrMediaUserUnlinked
	case !link.AllowsSignIn():
		return ErrMediaAccountConflict
	case account.Disabled:
		return &CredentialFailure{Reason: CredentialDisabled}
	default:
		return nil
	}
}

// AuthorizeMediaLink decides whether an account may link a media user whose
// password it proved. own is the account's current link on that server and other
// is another account's link to the same media user; either may be nil.
func AuthorizeMediaLink(own, other *AccountMediaUser, mediaUserID string) error {
	if own != nil && own.SuppressedAt != nil && !own.RemovedByHolder() ||
		other != nil && other.SuppressedAt != nil && !other.YieldsToProof() {
		return ErrMediaUserUnlinked
	}
	if other != nil && !other.YieldsToProof() ||
		own != nil && !own.YieldsToProof() && own.MediaUserID != mediaUserID {
		return fmt.Errorf("media user or account already has a link on this server: %w", ErrAlreadyExists)
	}
	return nil
}

// MediaUsername derives a Bloom username from a media-server username. A name
// that changes in more than letter case gets a stable suffix, so that two
// different names never look like the same person.
func MediaUsername(name, identityKey string) (string, error) {
	if username, err := CanonicalUsername(name); err == nil && username == strings.ToLower(name) {
		return username, nil
	}
	return SuffixedMediaUsername(name, identityKey)
}

// SuffixedMediaUsername derives a username that is particular to one media user.
func SuffixedMediaUsername(name, identityKey string) (string, error) {
	base := sanitizeOIDCUsername(name)
	if base == "" {
		base = fallbackMediaUsername
	}
	return OIDCUsername(base, identityKey, 1)
}
