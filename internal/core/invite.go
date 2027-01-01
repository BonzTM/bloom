package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Invite validation and encoding bounds keep persisted and public input finite.
const (
	MaxInviteLabelBytes             = 100
	MaxInviteUses                   = 1000
	MaxJellyfinUsernameBytes        = 64
	InviteCodeBytes                 = 16
	InviteCodeEncodedBytes          = 26
	MaxInviteLibraries              = MaxMediaServerLibraries
	MaxInviteProvisioningAttempts   = 8
	MaxInviteProvisioningErrorBytes = 512
	// InviteManualResolutionError is the safe operator-facing ambiguous-create detail.
	InviteManualResolutionError = "media user ownership is unconfirmed; manual resolution required"
)

// InviteStatus is derived from persisted invite state at a caller-supplied instant.
type InviteStatus string

// Derived invite states are ordered by Status's precedence rules.
const (
	InviteActive    InviteStatus = "active"
	InviteExpired   InviteStatus = "expired"
	InviteExhausted InviteStatus = "exhausted"
	InviteRevoked   InviteStatus = "revoked"
)

// Invite grants bounded access to one registered media server.
type Invite struct {
	ID            string
	MediaServerID string
	CreatedBy     string
	Label         string
	ExpiresAt     *time.Time
	MaxUses       *int
	UseCount      int
	RevokedAt     *time.Time
	LibraryIDs    []string
	// Limits are the policy limits a new user gets. Unset ones keep the
	// media server's defaults.
	Limits MediaUserLimits
	// AccountDays ends the new user's access that many days after signup.
	AccountDays *int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Status derives the invite state without storing a second source of truth.
func (i Invite) Status(now time.Time) InviteStatus {
	if i.RevokedAt != nil {
		return InviteRevoked
	}
	if i.ExpiresAt != nil && !now.Before(*i.ExpiresAt) {
		return InviteExpired
	}
	if i.MaxUses != nil && i.UseCount >= *i.MaxUses {
		return InviteExhausted
	}
	return InviteActive
}

// PolicyChange returns the media-server policy a new user of this invite gets.
func (i Invite) PolicyChange() MediaUserPolicyChange {
	return invitePolicyChange(i.LibraryIDs, i.Limits)
}

// invitePolicyChange puts access and limits in one write, so a user never has
// one without the other.
func invitePolicyChange(libraryIDs []string, limits MediaUserLimits) MediaUserPolicyChange {
	return MediaUserPolicyChange{
		Libraries: &MediaUserLibraryAccess{All: len(libraryIDs) == 0, IDs: libraryIDs},
		Limits:    limits,
	}
}

// InviteCursor is the stable newest-first keyset position.
type InviteCursor struct {
	CreatedAt time.Time
	ID        string
}

// InviteServer is the least-privilege media-server view used while creating invites.
type InviteServer struct {
	ID   string
	Name string
}

// InviteCodeLookup is the fixed-work result of a public code lookup. Unknown
// digests carry a dummy invite and digest so callers can compare in Go.
type InviteCodeLookup struct {
	Invite   Invite
	CodeHash [sha256.Size]byte
	Blocked  bool
}

// Matches reports whether the requested digest matches the stored digest.
func (l InviteCodeLookup) Matches(digest [sha256.Size]byte) bool {
	return subtle.ConstantTimeCompare(l.CodeHash[:], digest[:]) == 1
}

// InviteSignup is one person's request to use an invite.
type InviteSignup struct {
	// ID names the stored reservation, and the failure that it can become.
	ID       string
	CodeHash [sha256.Size]byte
	// Username is the media-server name the person asked for.
	Username string
	// AccountID is the signed-in Bloom account, or empty.
	AccountID string
}

// InviteRedemption records the external account created by one acceptance.
type InviteRedemption struct {
	ID            string
	InviteID      string
	AccountID     string
	MediaServerID string
	MediaUserID   string
	Username      string
	RedeemedAt    time.Time
}

// InviteProvisioningFailure is a durable cleanup obligation for an acceptance
// that may have left a media-server user behind.
type InviteProvisioningFailure struct {
	ID              string
	InviteID        string
	MediaServerID   string
	MediaUserID     string
	MediaUserOwned  bool
	AccountID       string
	MediaServerName string
	Username        string
	Reason          InviteProvisioningFailureReason
	Attempts        int
	NextAttemptAt   time.Time
	LeaseToken      string
	LeaseExpiresAt  *time.Time
	LastError       string
	Terminal        bool
	LibraryIDs      []string
	Limits          MediaUserLimits
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// PolicyChange returns the policy a recovered signup gets, equal to the invite's.
func (f InviteProvisioningFailure) PolicyChange() MediaUserPolicyChange {
	return invitePolicyChange(f.LibraryIDs, f.Limits)
}

// InviteProvisioningFailureCursor is a stable newest-first page boundary.
type InviteProvisioningFailureCursor struct {
	CreatedAt time.Time
	ID        string
}

// InviteProvisioningLease grants one worker temporary ownership of a failure.
type InviteProvisioningLease struct {
	Token     string
	ExpiresAt time.Time
}

// InviteProvisioningError carries a failure record and is returned by a store
// only after that record replaced the signup's reservation.
type InviteProvisioningError struct {
	Failure InviteProvisioningFailure
	Err     error
}

// InviteReservationError reports a signup whose last write failed while its stored
// reservation still orders what is left to do. The reservation is the only record
// of that: the caller adds none.
type InviteReservationError struct {
	Err error
	// Settle ends the signup after the caller undid the external work. It takes the
	// result of the undo, as the error of an InviteRedeemFunc. It is nil when the
	// signup no longer owns the reservation, or cannot know. Then the caller changes
	// nothing, and the reconciler decides.
	Settle func(ctx context.Context, cause error) error
}

func (e *InviteReservationError) Error() string {
	return "invite signup is not settled: " + e.Err.Error()
}
func (e *InviteReservationError) Unwrap() error { return e.Err }

func (e *InviteProvisioningError) Error() string { return "media user cleanup pending" }

func (e *InviteProvisioningError) Unwrap() []error {
	return []error{ErrInviteProvisioningPending, e.Err}
}

// InviteProvisioningFailureReason is a finite persisted failure classification.
type InviteProvisioningFailureReason string

const (
	// InviteProvisioningCleanupFailed means bounded user deletion was exhausted.
	InviteProvisioningCleanupFailed InviteProvisioningFailureReason = "cleanup_failed"
	// InviteProvisioningCreateAmbiguous means account creation could not be resolved by lookup.
	InviteProvisioningCreateAmbiguous InviteProvisioningFailureReason = "ambiguous_create"
)

// InviteReader supplies administrative and public invite reads.
type InviteReader interface {
	GetInvite(ctx context.Context, id string) (Invite, error)
	GetInviteByCodeHash(ctx context.Context, codeHash [sha256.Size]byte) (InviteCodeLookup, error)
	ListInvites(ctx context.Context, after *InviteCursor, pageSize int) ([]Invite, error)
}

// InviteStore applies invite writes. RedeemInvite stores a reservation of one use,
// runs redeem without an open transaction, and then replaces the reservation by the
// redemption and use count, or by a provisioning failure supplied by redeem.
// Signups for one invite run one after the other. A typed InviteProvisioningError
// proves that the reservation became that failure; an InviteReservationError says
// that the reservation still orders what is left. Once the use is reserved, the signup runs to its end
// within the deadline of ctx, also when ctx is canceled, the invite is revoked, or it
// expires.
type InviteStore interface {
	CreateInvite(ctx context.Context, invite Invite, codeHash [sha256.Size]byte) error
	RevokeInvite(ctx context.Context, id string, revokedAt time.Time) (Invite, error)
	RedeemInvite(ctx context.Context, signup InviteSignup, clock Clock, redeem InviteRedeemFunc) (bool, error)
	RecordInviteProvisioningFailure(ctx context.Context, failure InviteProvisioningFailure) error
}

// InviteProvisioningFailureStore owns lease-based reconciliation and the safe
// administrative failure view.
type InviteProvisioningFailureStore interface {
	ClaimInviteProvisioningFailure(ctx context.Context, lease InviteProvisioningLease, at time.Time) (InviteProvisioningFailure, error)
	CompleteInviteProvisioningCleanup(ctx context.Context, id, leaseToken string) error
	CompleteInviteProvisioningPolicy(ctx context.Context, failure InviteProvisioningFailure, redemption InviteRedemption, at time.Time) error
	// PostponeInviteProvisioningFailure is for a claim that never reached the media
	// server. It does not count as an attempt.
	PostponeInviteProvisioningFailure(ctx context.Context, id, leaseToken, safeError string, at, next time.Time) error
	RescheduleInviteProvisioningFailure(ctx context.Context, id, leaseToken, safeError string, at, next time.Time, terminal bool) error
	ListInviteProvisioningFailures(ctx context.Context, after *InviteProvisioningFailureCursor, pageSize int) ([]InviteProvisioningFailure, error)
	DismissInviteProvisioningFailure(ctx context.Context, id string, at time.Time) error
	InviteProvisioningFailureDepth(ctx context.Context) (int64, error)
}

// InviteRedeemFunc performs the external account work while the use is reserved.
// An error that is ErrMediaUserCreateUnsettled keeps the reservation.
type InviteRedeemFunc func(ctx context.Context, invite Invite, lock InviteUserLock) (InviteRedemption, error)

// InviteUserLock stores which user a signup has created, and keeps every other
// writer off that user until the signup ends. It waits for another writer until the
// deadline of ctx. After an error the signup must not change or delete the user.
// Each later call proves again that the signup owns its reservation and the user, and
// renews both for longer than any single call to the media server. A signup calls it
// right before it deletes the user.
type InviteUserLock func(ctx context.Context, mediaUserID string) error

// MediaUser is a stable media-server identity. Created is true only when the
// current create request received authoritative confirmation that it owns the user.
type MediaUser struct {
	ID      string
	Name    string
	Created bool
}

// MediaUserProvisioner is the consumer-owned adapter seam for invite acceptance.
type MediaUserProvisioner interface {
	CreateUser(ctx context.Context, name, password string) (MediaUser, error)
	MediaUserWriter
}

// MediaUserNameError classifies Jellyfin's 400 response to user creation.
type MediaUserNameError struct{ Err error }

func (e *MediaUserNameError) Error() string { return "media-server username is unavailable" }
func (e *MediaUserNameError) Unwrap() error { return e.Err }

var (
	// ErrInviteUnavailable is deliberately opaque across every unusable-code case.
	ErrInviteUnavailable = errors.New("invite not found")
	// ErrInviteCompensation reports failure to remove a partly provisioned user.
	ErrInviteCompensation = errors.New("media user cleanup failed")
	// ErrInviteProvisioningPending reports a durable unresolved cleanup obligation.
	ErrInviteProvisioningPending = errors.New("media user cleanup pending")
	// ErrInviteProvisioningFailureRecord reports that the durable failure insert failed.
	ErrInviteProvisioningFailureRecord = errors.New("record media user cleanup failure")
	// ErrInviteProvisioningFailureLeased reports an administrator dismissal blocked by live worker ownership.
	ErrInviteProvisioningFailureLeased = errors.New("invite provisioning failure is being reconciled")
	// ErrMediaUserCreateAmbiguous reports that an upstream create may have succeeded.
	ErrMediaUserCreateAmbiguous = errors.New("media user creation outcome is ambiguous")
	// ErrMediaUserCreateUnsettled reports a create request whose outcome nobody can
	// know yet: the media server may still create the user, or it did not answer the
	// lookup after the request.
	ErrMediaUserCreateUnsettled = errors.New("media user creation may still be running")
)

// ValidateInvite validates state supplied at creation time.
func ValidateInvite(invite Invite, now time.Time) error {
	if !ValidID(invite.ID) || !ValidID(invite.MediaServerID) || !ValidID(invite.CreatedBy) {
		return ErrInvalidArgument
	}
	if err := ValidateInviteLabel(invite.Label); err != nil {
		return err
	}
	if invite.ExpiresAt != nil && !invite.ExpiresAt.After(now) {
		return ErrInvalidArgument
	}
	if invite.MaxUses != nil && (*invite.MaxUses < 1 || *invite.MaxUses > MaxInviteUses) {
		return ErrInvalidArgument
	}
	if len(invite.LibraryIDs) > MaxInviteLibraries || hasInvalidLibraryID(invite.LibraryIDs) {
		return ErrInvalidArgument
	}
	if invite.AccountDays != nil && (*invite.AccountDays < 1 || *invite.AccountDays > MaxMediaUserAccessDays) {
		return ErrInvalidArgument
	}
	if err := invite.Limits.Validate(); err != nil {
		return err
	}
	return nil
}

// ValidateInviteLabel validates the operator-visible label.
func ValidateInviteLabel(label string) error {
	if label == "" || len(label) > MaxInviteLabelBytes || !utf8.ValidString(label) || label != strings.TrimSpace(label) {
		return ErrInvalidArgument
	}
	if strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return ErrInvalidArgument
	}
	return nil
}

func hasInvalidLibraryID(ids []string) bool {
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" || len(id) > 128 || !utf8.ValidString(id) || strings.IndexFunc(id, unicode.IsControl) >= 0 {
			return true
		}
		if _, exists := seen[id]; exists {
			return true
		}
		seen[id] = struct{}{}
	}
	return false
}

// ValidateJellyfinUsername follows Jellyfin's current server-side rule:
// ^(?!\s)[\w\ \-'._@+]+(?<!\s)$, where .NET \w accepts Unicode letters,
// non-spacing marks, decimal digits, and connector punctuation. Jellyfin also
// rejects "." and ".." explicitly. Source:
// https://github.com/jellyfin/jellyfin/blob/master/Jellyfin.Server.Implementations/Users/UserManager.cs#L885-L891
// The byte bound is Bloom's own: Jellyfin's rule has no length limit, but a
// bound keeps request bodies, audit records, and rate-limit keys small.
func ValidateJellyfinUsername(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > MaxJellyfinUsernameBytes ||
		!utf8.ValidString(name) || name != strings.TrimSpace(name) {
		return ErrInvalidArgument
	}
	for _, r := range name {
		if unicode.IsControl(r) || !jellyfinUsernameRune(r) {
			return ErrInvalidArgument
		}
	}
	return nil
}

func jellyfinUsernameRune(r rune) bool {
	if r == ' ' || strings.ContainsRune("-'._@+", r) {
		return true
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Pc, r)
}

// NewInviteCode returns 128 random bits encoded as canonical unpadded base32.
func NewInviteCode() (string, [sha256.Size]byte, error) {
	var raw [InviteCodeBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", [sha256.Size]byte{}, fmt.Errorf("generate invite code: %w", err)
	}
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:])
	return code, sha256.Sum256([]byte(code)), nil
}

// ParseInviteCode validates the canonical public code and returns its storage digest.
func ParseInviteCode(code string) ([sha256.Size]byte, error) {
	if len(code) != InviteCodeEncodedBytes {
		return [sha256.Size]byte{}, ErrInviteUnavailable
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(code)
	if err != nil || len(decoded) != InviteCodeBytes {
		return [sha256.Size]byte{}, ErrInviteUnavailable
	}
	if base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(decoded) != code {
		return [sha256.Size]byte{}, ErrInviteUnavailable
	}
	return sha256.Sum256([]byte(code)), nil
}
