package core

import (
	"context"
	"time"
)

// MediaUserLock is one writer's exclusive hold on one media user. It lapses at
// ExpiresAt, so a crashed writer never blocks the others for long.
type MediaUserLock struct {
	MediaServerID string
	MediaUserID   string
	Token         string
	ExpiresAt     time.Time
}

// Validate checks a lock before it is requested.
func (l MediaUserLock) Validate(at time.Time) error {
	if !ValidID(l.MediaServerID) || !ValidMediaItemID(l.MediaUserID) || !ValidID(l.Token) ||
		at.IsZero() || !l.ExpiresAt.After(at) {
		return ErrInvalidArgument
	}
	return nil
}

// MediaUserLockStore shares media-user locks between replicas. A media server
// replaces a user's whole policy on every write, so two writers that overlap
// would undo each other's change.
type MediaUserLockStore interface {
	// AcquireMediaUserLock reports false while another writer holds the user.
	AcquireMediaUserLock(ctx context.Context, lock MediaUserLock, at time.Time) (bool, error)
	ReleaseMediaUserLock(ctx context.Context, lock MediaUserLock) error
}

// NewMediaUserBusyError reports that another change to the same user is still
// running. It is transient: the same request works a moment later.
func NewMediaUserBusyError() error {
	return &MediaServerError{
		Kind: MediaServerSaturated, Operation: "lock_user", Retryable: true, RetryAfter: time.Second,
	}
}
