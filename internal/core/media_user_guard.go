package core

import "context"

// MediaUserAccountGuard protects Bloom accounts from changes to the media users
// that may sign in as them. Each check reads the permissions and links of the
// moment it runs.
type MediaUserAccountGuard interface {
	// AuthorizeMediaUserPassword decides whether the acting account may hand out a
	// new password for a media user. Whoever has the password can sign in as the
	// linked account, or prove the media user is theirs and read its statistics.
	AuthorizeMediaUserPassword(ctx context.Context, actorID, mediaServerID, mediaUserID string) error
	// AuthorizeMediaUserRemoval decides whether the acting account may disable or
	// delete a media user, which takes away a way to sign in.
	AuthorizeMediaUserRemoval(ctx context.Context, actorID, mediaServerID, mediaUserID string) error
	// EndMediaUserSessions ends every Bloom session that a media user signed in to.
	EndMediaUserSessions(ctx context.Context, mediaServerID, mediaUserID string) error
}
