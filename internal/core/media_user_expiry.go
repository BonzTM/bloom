package core

import (
	"context"
	"errors"
	"strings"
	"time"
)

const (
	// MaxMediaUserAccessDays bounds an account duration and how far ahead access may end.
	MaxMediaUserAccessDays = 3650
	// MaxMediaUserExpiryErrorBytes bounds the stored operator-facing failure text.
	MaxMediaUserExpiryErrorBytes = 512
)

// ErrMediaUserExpiryLeased reports a change to an expiry a worker is applying now.
var ErrMediaUserExpiryLeased = errors.New("access expiry is being applied")

// MediaUserExpiryAction is what happens to a media user when their access ends.
type MediaUserExpiryAction string

const (
	// MediaUserExpiryDisable keeps the user and refuses their sign-in.
	MediaUserExpiryDisable MediaUserExpiryAction = "disable"
	// MediaUserExpiryDelete removes the user from the media server.
	MediaUserExpiryDelete MediaUserExpiryAction = "delete"
)

// Valid reports whether the action is supported.
func (a MediaUserExpiryAction) Valid() bool {
	return a == MediaUserExpiryDisable || a == MediaUserExpiryDelete
}

// MediaUserExpiryState is the durable progress of one access expiry.
type MediaUserExpiryState string

const (
	// MediaUserExpiryScheduled waits for its date, or for a retry after it.
	MediaUserExpiryScheduled MediaUserExpiryState = "scheduled"
	// MediaUserExpiryApplied means the action was carried out.
	MediaUserExpiryApplied MediaUserExpiryState = "applied"
	// MediaUserExpirySkipped means the user had become an administrator.
	MediaUserExpirySkipped MediaUserExpiryState = "skipped"
)

// MediaUserExpiry is the end of one media user's access.
type MediaUserExpiry struct {
	ID             string
	MediaServerID  string
	MediaUserID    string
	Username       string
	ExpiresAt      time.Time
	Action         MediaUserExpiryAction
	State          MediaUserExpiryState
	Attempts       int
	NextAttemptAt  time.Time
	LeaseToken     string
	LeaseExpiresAt *time.Time
	LastError      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// NewMediaUserExpiry builds a scheduled expiry for one user.
func NewMediaUserExpiry(
	serverID, userID, username string, action MediaUserExpiryAction, expiresAt, now time.Time,
) (MediaUserExpiry, error) {
	id, err := NewID()
	if err != nil {
		return MediaUserExpiry{}, err
	}
	now, expiresAt = NormalizeTime(now), NormalizeTime(expiresAt)
	expiry := MediaUserExpiry{
		ID: id, MediaServerID: serverID, MediaUserID: CanonicalMediaID(userID), Username: username,
		ExpiresAt: expiresAt, Action: action, State: MediaUserExpiryScheduled, NextAttemptAt: expiresAt,
		CreatedAt: now, UpdatedAt: now,
	}
	return expiry, expiry.Validate()
}

// Validate checks a newly scheduled expiry before persistence.
func (e MediaUserExpiry) Validate() error {
	if !ValidID(e.ID) || !ValidID(e.MediaServerID) || !ValidMediaItemID(e.MediaUserID) ||
		!ValidMediaUsername(e.Username) || !e.Action.Valid() || e.State != MediaUserExpiryScheduled {
		return ErrInvalidArgument
	}
	if e.CreatedAt.IsZero() || e.ExpiresAt.IsZero() || e.ExpiresAt.After(e.CreatedAt.AddDate(0, 0, MaxMediaUserAccessDays)) {
		return ErrInvalidArgument
	}
	return nil
}

// MediaUserExpiryOutcome says how one claimed expiry ended.
type MediaUserExpiryOutcome string

const (
	// MediaUserExpiryOutcomeApplied records that the user was disabled.
	MediaUserExpiryOutcomeApplied MediaUserExpiryOutcome = "applied"
	// MediaUserExpiryOutcomeSkipped records that an administrator was left alone.
	MediaUserExpiryOutcomeSkipped MediaUserExpiryOutcome = "skipped"
	// MediaUserExpiryOutcomeRemoved drops the record of a user that no longer exists.
	MediaUserExpiryOutcomeRemoved MediaUserExpiryOutcome = "removed"
	// MediaUserExpiryOutcomeRetry releases the lease until the next attempt.
	MediaUserExpiryOutcomeRetry MediaUserExpiryOutcome = "retry"
)

// MediaUserExpirySettlement releases one claimed expiry with its outcome.
type MediaUserExpirySettlement struct {
	ID            string
	LeaseToken    string
	Outcome       MediaUserExpiryOutcome
	LastError     string
	At            time.Time
	NextAttemptAt time.Time
	// NotAsked says that the media server was never asked. Then the claim does not
	// count as an attempt. It is only for a retry.
	NotAsked bool
}

// MediaUserExpiryLease grants one worker temporary ownership of an expiry.
type MediaUserExpiryLease struct {
	Token     string
	ExpiresAt time.Time
}

// MediaUserExpiryReader lists the expiries of one media server.
type MediaUserExpiryReader interface {
	ListMediaUserExpiries(ctx context.Context, mediaServerID string) ([]MediaUserExpiry, error)
}

// MediaUserExpiryWriter changes one user's expiry. Set and Clear refuse with
// ErrMediaUserExpiryLeased while a worker holds a live lease.
type MediaUserExpiryWriter interface {
	SetMediaUserExpiry(ctx context.Context, expiry MediaUserExpiry) error
	ClearMediaUserExpiry(ctx context.Context, mediaServerID, mediaUserID string, at time.Time) error
	// ForgetMediaUserExpiry drops a record that no longer means anything. With a
	// zero dueBy that is any record of a deleted user; otherwise only one that
	// is settled or was due by then. The caller holds the user's lock, so no
	// worker is acting on the record.
	ForgetMediaUserExpiry(ctx context.Context, mediaServerID, mediaUserID string, dueBy time.Time) error
}

// MediaUserExpiryQueue hands due expiries to workers under expiring leases.
type MediaUserExpiryQueue interface {
	ClaimMediaUserExpiry(ctx context.Context, lease MediaUserExpiryLease, at time.Time) (MediaUserExpiry, error)
	// HoldsMediaUserExpiry reports whether a claim still stands. A worker asks
	// once it holds the user's lock: the record may have been dropped meanwhile.
	HoldsMediaUserExpiry(ctx context.Context, id, leaseToken string) (bool, error)
	SettleMediaUserExpiry(ctx context.Context, settlement MediaUserExpirySettlement) error
}

// CanonicalMediaID returns the lowercase, hyphenated form of a media-server
// GUID, which is how Bloom stores media-user identifiers.
func CanonicalMediaID(id string) string {
	compact := CompactMediaID(id)
	if len(compact) != 32 {
		return id
	}
	return strings.Join([]string{compact[:8], compact[8:12], compact[12:16], compact[16:20], compact[20:]}, "-")
}
