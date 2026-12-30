package core

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"
)

// MediaUserPasswordResetLifetime is how long a reset link works.
const MediaUserPasswordResetLifetime = 24 * time.Hour

// ErrPasswordResetUnavailable is deliberately opaque across every unusable link.
var ErrPasswordResetUnavailable = errors.New("password reset link not found")

// MediaUserPasswordReset lets one person choose a new media-server password
// once. The link's code is stored only as a digest beside it.
type MediaUserPasswordReset struct {
	MediaServerID string
	MediaUserID   string
	Username      string
	CreatedBy     string
	ExpiresAt     time.Time
	CreatedAt     time.Time
}

// Validate checks a reset before persistence.
func (r MediaUserPasswordReset) Validate() error {
	if !ValidID(r.MediaServerID) || !ValidMediaItemID(r.MediaUserID) || !ValidMediaUsername(r.Username) ||
		!ValidID(r.CreatedBy) || r.CreatedAt.IsZero() || !r.ExpiresAt.After(r.CreatedAt) ||
		r.ExpiresAt.Sub(r.CreatedAt) > MediaUserPasswordResetLifetime {
		return ErrInvalidArgument
	}
	return nil
}

// MediaUserPasswordResetReader finds an unexpired reset by its code's digest.
type MediaUserPasswordResetReader interface {
	FindMediaUserPasswordReset(ctx context.Context, codeHash [sha256.Size]byte, at time.Time) (MediaUserPasswordReset, error)
}

// MediaUserPasswordResetWriter keeps at most one reset for each user. A claim
// belongs to one code: once a newer link replaces the reset, releasing or
// completing the older claim changes nothing, so a voided link stays void.
type MediaUserPasswordResetWriter interface {
	// ReplaceMediaUserPasswordReset stores a reset, voids the user's earlier
	// one, and drops every expired reset.
	ReplaceMediaUserPasswordReset(ctx context.Context, reset MediaUserPasswordReset, codeHash [sha256.Size]byte) error
	// ClaimMediaUserPasswordReset takes an unexpired reset for one caller. It
	// reports ErrNotFound when the link is dead or already claimed.
	ClaimMediaUserPasswordReset(ctx context.Context, codeHash [sha256.Size]byte, token string, at time.Time) error
	// SettleMediaUserPasswordReset ends a claim: used removes the reset,
	// otherwise the link works again.
	SettleMediaUserPasswordReset(ctx context.Context, codeHash [sha256.Size]byte, token string, used bool) error
}
