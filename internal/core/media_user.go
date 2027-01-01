package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	// MaxMediaUserSessions bounds the concurrent-session limit Bloom may set.
	MaxMediaUserSessions = 100
	// MinMediaUserBitrate is the smallest non-zero remote bitrate limit, in bits per second.
	MinMediaUserBitrate = 64_000
	// MaxMediaUserBitrate is the largest value the media-server policy field holds.
	MaxMediaUserBitrate = 1<<31 - 1
	// MaxMediaServerAccountLinks bounds one server's account-link read.
	MaxMediaServerAccountLinks = 4 * MaxMediaServerUsers
)

var (
	// ErrMediaUserAdministrator reports a refused change to a media-server administrator.
	ErrMediaUserAdministrator = errors.New("media-server administrators cannot be changed from Bloom")
	// ErrMediaUserManagementUnsupported reports an adapter without the needed capability.
	ErrMediaUserManagementUnsupported = errors.New("the media server does not support this user operation")
	// ErrMediaUserLibrariesBlocked reports a user whose block list the media
	// server applies instead of the libraries Bloom would set.
	ErrMediaUserLibrariesBlocked = errors.New("the media server blocks libraries for this user in a way only it can change")
	// ErrMediaUserRemovalUnconfirmed reports a user the media server did not
	// find but whose absence its user list does not prove.
	ErrMediaUserRemovalUnconfirmed = errors.New("the media server did not confirm that the user is gone")
)

// MediaUserLibraryAccess selects every library or an explicit, possibly empty, set.
type MediaUserLibraryAccess struct {
	All bool
	IDs []string
}

// MediaUserLimits holds optional policy limits. A nil field keeps the media
// server's current value; zero sessions or bitrate means no limit.
type MediaUserLimits struct {
	AllowDownloads     *bool
	AllowLiveTV        *bool
	MaxActiveSessions  *int
	RemoteBitrateLimit *int64
}

// Empty reports whether no limit is set.
func (l MediaUserLimits) Empty() bool {
	return l.AllowDownloads == nil && l.AllowLiveTV == nil && l.MaxActiveSessions == nil && l.RemoteBitrateLimit == nil
}

// Validate rejects values outside the supported policy range.
func (l MediaUserLimits) Validate() error {
	if l.MaxActiveSessions != nil && (*l.MaxActiveSessions < 0 || *l.MaxActiveSessions > MaxMediaUserSessions) {
		return ErrInvalidArgument
	}
	if l.RemoteBitrateLimit != nil && *l.RemoteBitrateLimit != 0 &&
		(*l.RemoteBitrateLimit < MinMediaUserBitrate || *l.RemoteBitrateLimit > MaxMediaUserBitrate) {
		return ErrInvalidArgument
	}
	return nil
}

// MediaUserPolicyChange is one partial policy update. Nil fields are untouched.
type MediaUserPolicyChange struct {
	Disabled  *bool
	Libraries *MediaUserLibraryAccess
	Limits    MediaUserLimits
}

// Empty reports whether the change has no effect.
func (c MediaUserPolicyChange) Empty() bool {
	return c.Disabled == nil && c.Libraries == nil && c.Limits.Empty()
}

// Validate rejects contradictory, oversized, or out-of-range changes.
func (c MediaUserPolicyChange) Validate() error {
	if c.Libraries != nil {
		if c.Libraries.All && len(c.Libraries.IDs) > 0 {
			return ErrInvalidArgument
		}
		if len(c.Libraries.IDs) > MaxMediaServerLibraries || hasInvalidLibraryID(c.Libraries.IDs) {
			return ErrInvalidArgument
		}
	}
	return c.Limits.Validate()
}

// ManagedMediaUser is one media-server user with the policy facts Bloom manages.
type ManagedMediaUser struct {
	ID            string
	Name          string
	Administrator bool
	Disabled      bool
	LastSeenAt    *time.Time
	Libraries     MediaUserLibraryAccess
	// BlockedLibraryIDs, when not empty, replaces Libraries on the media server:
	// the user sees every library except these.
	BlockedLibraryIDs  []string
	AllowDownloads     bool
	AllowLiveTV        bool
	MaxActiveSessions  int
	RemoteBitrateLimit int64
}

// GuardMediaUserChange refuses every change to a media-server administrator.
// Services and adapters both call it, so the rule also holds when a user is
// promoted between the service's read and the adapter's write.
func GuardMediaUserChange(administrator bool) error {
	if administrator {
		return ErrMediaUserAdministrator
	}
	return nil
}

// WithChange returns the user as it is after change has been applied.
func (u ManagedMediaUser) WithChange(change MediaUserPolicyChange) ManagedMediaUser {
	if change.Disabled != nil {
		u.Disabled = *change.Disabled
	}
	if change.Libraries != nil {
		u.Libraries = MediaUserLibraryAccess{All: change.Libraries.All, IDs: slices.Clone(change.Libraries.IDs)}
	}
	if change.Limits.AllowDownloads != nil {
		u.AllowDownloads = *change.Limits.AllowDownloads
	}
	if change.Limits.AllowLiveTV != nil {
		u.AllowLiveTV = *change.Limits.AllowLiveTV
	}
	if change.Limits.MaxActiveSessions != nil {
		u.MaxActiveSessions = *change.Limits.MaxActiveSessions
	}
	if change.Limits.RemoteBitrateLimit != nil {
		u.RemoteBitrateLimit = *change.Limits.RemoteBitrateLimit
	}
	return u
}

// ManagedMediaUsers is one server's bounded user list. Skipped counts records
// the server sent that Bloom could not use.
type ManagedMediaUsers struct {
	Users   []ManagedMediaUser
	Skipped int
}

// ProvesAbsent reports whether this list proves that a user no longer exists. A list
// with unreadable records, or an empty one, proves nothing.
func (u ManagedMediaUsers) ProvesAbsent(userID string) bool {
	if u.Skipped > 0 || len(u.Users) == 0 {
		return false
	}
	wanted := CompactMediaID(userID)
	return !slices.ContainsFunc(u.Users, func(user ManagedMediaUser) bool {
		return CompactMediaID(user.ID) == wanted
	})
}

// ProvesNameAbsent reports whether this list proves that no user has this name.
// Media servers compare names without case.
func (u ManagedMediaUsers) ProvesNameAbsent(name string) bool {
	return u.Skipped == 0 && len(u.Users) > 0 && !u.HasName(name)
}

// HasName reports whether a user with this name is in the list.
func (u ManagedMediaUsers) HasName(name string) bool {
	return slices.ContainsFunc(u.Users, func(user ManagedMediaUser) bool { return strings.EqualFold(user.Name, name) })
}

// CompactMediaID returns the lowercase, hyphen-free form of a media-server
// GUID, so identifiers from different upstream responses compare equal. Any
// other identifier is returned as it is.
func CompactMediaID(id string) string {
	if !ValidMediaItemID(id) {
		return id
	}
	return strings.ToLower(strings.ReplaceAll(id, "-", ""))
}

// MediaUserDirectory is an optional adapter capability for reading managed users.
type MediaUserDirectory interface {
	ListManagedUsers(ctx context.Context) (ManagedMediaUsers, error)
	FindManagedUser(ctx context.Context, userID string) (ManagedMediaUser, bool, error)
}

// MediaUserWriter is an optional adapter capability for changing existing
// users. Implementations check the user again for every attempt, refuse
// administrators with ErrMediaUserAdministrator, and report a user the server
// does not find as ErrNotFound.
type MediaUserWriter interface {
	UpdateUserPolicy(ctx context.Context, userID string, change MediaUserPolicyChange) error
	DeleteUser(ctx context.Context, userID string) error
}

// MediaUserPasswordSetter is an optional adapter capability for replacing a
// password. Implementations never log or store the value.
type MediaUserPasswordSetter interface {
	SetUserPassword(ctx context.Context, userID, password string) error
}

// MediaServerAccountLink names the Bloom account linked to one media-server user.
type MediaServerAccountLink struct {
	AccountID   string
	Username    string
	MediaUserID string
}

// MediaServerAccountLinkReader lists the active account links of one media server.
type MediaServerAccountLinkReader interface {
	ListMediaServerAccountLinks(ctx context.Context, mediaServerID string) ([]MediaServerAccountLink, error)
}
