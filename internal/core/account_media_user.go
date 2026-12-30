package core

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrMediaUserNotLinked reports that an account has no usable media-user link.
	ErrMediaUserNotLinked = errors.New("media user not linked")
	// ErrMediaUserAmbiguous reports multiple exact upstream username matches.
	ErrMediaUserAmbiguous = errors.New("media user lookup is ambiguous")
)

const (
	// MaxAccountMediaUserIDBytes bounds an upstream media-user identifier.
	MaxAccountMediaUserIDBytes = 128
	// MaxMediaUsernameBytes bounds a stored media-server username snapshot.
	MaxMediaUsernameBytes = 64
	// MaxAccountMediaUsers bounds one account-media-user list response.
	MaxAccountMediaUsers = 100
)

// AccountMediaUserSource records how an account-to-media-user link was established.
type AccountMediaUserSource string

const (
	// AccountMediaUserSourceInvite records a signed-in invite acceptance.
	AccountMediaUserSourceInvite AccountMediaUserSource = "invite"
	// AccountMediaUserSourceMatch records an exact on-demand username match.
	AccountMediaUserSourceMatch AccountMediaUserSource = "match"
	// AccountMediaUserSourceAdmin records an administrator assignment.
	AccountMediaUserSourceAdmin AccountMediaUserSource = "admin"
)

// AccountMediaUser links one Bloom account to one user on one media server.
type AccountMediaUser struct {
	AccountID       string
	MediaServerID   string
	MediaServerName string
	MediaUserID     string
	Username        string
	Source          AccountMediaUserSource
	CreatedAt       time.Time
	UpdatedAt       time.Time
	SuppressedAt    *time.Time
	// SignInAuthorizedAt records when Bloom allowed the media user to sign in as
	// the account: its password was proven, or an administrator linked it.
	SignInAuthorizedAt *time.Time
	// HolderRemovedAt equals SuppressedAt when the account holder removed the link.
	HolderRemovedAt *time.Time
	// SignInEpoch rises when the media user's sessions must end.
	SignInEpoch int64
	// MatchTrusted reports that the server lets equal usernames stand for the same
	// person and that the account may be matched that way.
	MatchTrusted bool
}

// AllowsSignIn reports whether the media user may sign in as the account. An
// authorization that is not from the row's last change does not count: a binary
// from before the authorization existed rewrote the link.
func (l AccountMediaUser) AllowsSignIn() bool {
	return l.SuppressedAt == nil && l.SignInAuthorizedAt != nil && l.SignInAuthorizedAt.Equal(l.UpdatedAt)
}

// ServesData reports whether the account may see the media user's personal data.
// The playback-notification query states the same rule in SQL.
func (l AccountMediaUser) ServesData() bool {
	return l.SuppressedAt == nil &&
		(l.Source != AccountMediaUserSourceMatch || l.AllowsSignIn() || l.MatchTrusted)
}

// RemovedByHolder reports whether the account holder removed the link, so that
// they may add it again themselves.
func (l AccountMediaUser) RemovedByHolder() bool {
	return l.SuppressedAt != nil && l.HolderRemovedAt != nil && l.HolderRemovedAt.Equal(*l.SuppressedAt)
}

// YieldsToProof reports whether someone who proves the media-server password
// takes the media user from this link. A link that rests on an equal username
// never outweighs the person who holds the password.
func (l AccountMediaUser) YieldsToProof() bool {
	if l.RemovedByHolder() {
		return true
	}
	return l.Source == AccountMediaUserSourceMatch && !l.AllowsSignIn() &&
		(l.SuppressedAt == nil || l.SignInAuthorizedAt == nil)
}

// ValidateAccountMediaUser validates a link before persistence.
func ValidateAccountMediaUser(link AccountMediaUser) error {
	if !ValidID(link.AccountID) || !ValidID(link.MediaServerID) {
		return ErrInvalidArgument
	}
	if !validBoundedText(link.MediaUserID, MaxAccountMediaUserIDBytes) ||
		!validBoundedText(link.Username, MaxMediaUsernameBytes) {
		return ErrInvalidArgument
	}
	if link.Source != AccountMediaUserSourceInvite && link.Source != AccountMediaUserSourceMatch &&
		link.Source != AccountMediaUserSourceAdmin {
		return ErrInvalidArgument
	}
	if link.CreatedAt.IsZero() || link.UpdatedAt.IsZero() || link.UpdatedAt.Before(link.CreatedAt) {
		return ErrInvalidArgument
	}
	if link.SuppressedAt != nil && link.SuppressedAt.Before(link.CreatedAt) {
		return ErrInvalidArgument
	}
	return nil
}

// ValidAccountMediaUserID reports whether an upstream user identifier is safe to persist.
func ValidAccountMediaUserID(value string) bool {
	return validBoundedText(value, MaxAccountMediaUserIDBytes)
}

// ValidMediaUsername reports whether a media-server username is safe to snapshot.
func ValidMediaUsername(value string) bool {
	return validBoundedText(value, MaxMediaUsernameBytes)
}

func validBoundedText(value string, maxBytes int) bool {
	return value != "" && len(value) <= maxBytes && utf8.ValidString(value) &&
		strings.IndexFunc(value, unicode.IsControl) < 0
}

// AccountMediaUserReader reads account-to-media-user links. It leaves out links
// that serve no data, except when the caller asks for every link.
type AccountMediaUserReader interface {
	GetAccountMediaUser(ctx context.Context, accountID, mediaServerID string) (AccountMediaUser, error)
	ListAccountMediaUsers(ctx context.Context, accountID string, every bool, limit int) ([]AccountMediaUser, error)
}

// AccountMediaUserMatcher stores a link that rests on an equal username. It
// writes nothing unless the server and the account allow matching.
type AccountMediaUserMatcher interface {
	CreateMatchedAccountMediaUser(ctx context.Context, link AccountMediaUser) (bool, error)
}

// AccountMediaLinkManager changes links for an operator. Each method authorizes
// and writes in one transaction.
type AccountMediaLinkManager interface {
	SetMediaLink(ctx context.Context, actor SessionProof, link AccountMediaUser) error
	RemoveMediaLink(ctx context.Context, actorID, accountID, mediaServerID string, now time.Time) error
}
