package core

import (
	"context"
	"time"
)

// MediaUserAccountGuard protects Bloom accounts from changes to the media users
// that may sign in as them. Each check reads the permissions and links of the
// moment it runs.
type MediaUserAccountGuard interface {
	// AuthorizeMediaUserPassword decides whether the acting account may hand out a
	// new password for a media user. Whoever has the password can sign in as the
	// linked account, or prove the media user is theirs and read its statistics.
	AuthorizeMediaUserPassword(ctx context.Context, actorID, mediaServerID, mediaUserID string) error
	// AuthorizeMediaUserRemoval decides whether the acting account may later disable
	// or delete a media user, which takes away a way to sign in. It changes nothing.
	AuthorizeMediaUserRemoval(ctx context.Context, actorID, mediaServerID, mediaUserID string) error
	// ConfirmSession reports ErrAccountChanged when the session is no longer live.
	ConfirmSession(ctx context.Context, session SessionProof) error
}

// MediaUserSignInRecorder keeps what Bloom knows about whether a media user can
// sign in upstream in step with what Bloom does there. The caller holds the
// user's lock from before the first call until after the last.
type MediaUserSignInRecorder interface {
	// BeginMediaUserRemoval records that the media user cannot sign in, before the
	// media server is asked to disable or delete it. The last-administrator rule is
	// checked in the same transaction, so two removals never each count on the
	// other's administrator. An empty actor is Bloom itself.
	BeginMediaUserRemoval(ctx context.Context, actorID, mediaServerID, mediaUserID string, now time.Time) error
	// EndMediaUserSignIn ends every Bloom session that the media user signed in to.
	// With refused it also records that the user cannot sign in any more.
	EndMediaUserSignIn(ctx context.Context, mediaServerID, mediaUserID string, refused bool, now time.Time) error
	// AllowMediaUserSignIn records that the media server lets the user sign in.
	AllowMediaUserSignIn(ctx context.Context, mediaServerID, mediaUserID string, now time.Time) error
}
