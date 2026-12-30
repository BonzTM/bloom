package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// errCheckOnly rolls back a change that was made only to see its effect.
var errCheckOnly = errors.New("check only")

// AuthorizeMediaUserPassword implements core.MediaUserAccountGuard.
func (s *authorityStore) AuthorizeMediaUserPassword(ctx context.Context, actorID, serverID, mediaUserID string) error {
	return s.run(ctx, func(q authorityQueries) error {
		actor, err := loadActor(ctx, q, actorID, core.PermissionUsersManage)
		if err != nil {
			return err
		}
		link, err := signInLink(ctx, q, serverID, mediaUserID)
		if err != nil {
			return err
		}
		if link != nil {
			if link.AccountID == actorID {
				return nil
			}
			if err = authorizeTarget(ctx, q, actor, link.AccountID); err != nil {
				return err
			}
		}
		settings, err := q.signInSettings(ctx, serverID)
		if err != nil {
			return fmt.Errorf("load media-server sign-in: %w", err)
		}
		if !settings.Enabled {
			return nil
		}
		return core.AuthorizeMediaDataGrant(actor)
	})
}

// AuthorizeMediaUserRemoval implements core.MediaUserAccountGuard.
func (s *authorityStore) AuthorizeMediaUserRemoval(ctx context.Context, actorID, serverID, mediaUserID string) error {
	err := s.run(ctx, func(q authorityQueries) error {
		actor, err := loadActor(ctx, q, actorID, core.PermissionUsersManage)
		if err != nil {
			return err
		}
		link, err := signInLink(ctx, q, serverID, mediaUserID)
		if err != nil || link == nil {
			return err
		}
		if err = authorizeTarget(ctx, q, actor, link.AccountID); err != nil {
			return err
		}
		err = s.keepingRoleAdministrator(ctx, q, func() error {
			rows, linkErr := q.suppressLink(ctx, link.AccountID, serverID, link.UpdatedAt, false)
			return requireOneRow(rows, linkErr, "try without the media user")
		})
		if err != nil {
			return err
		}
		return errCheckOnly
	})
	if errors.Is(err, errCheckOnly) {
		return nil
	}
	return err
}

// EndMediaUserSessions implements core.MediaUserAccountGuard.
func (s *authorityStore) EndMediaUserSessions(ctx context.Context, serverID, mediaUserID string) error {
	if !core.ValidID(serverID) || !core.ValidMediaItemID(mediaUserID) {
		return fmt.Errorf("end media user sessions: %w", core.ErrInvalidArgument)
	}
	return s.run(ctx, func(q authorityQueries) error {
		if err := q.deleteMediaUserSessions(ctx, serverID, mediaUserID); err != nil {
			return fmt.Errorf("delete media user sessions: %w", err)
		}
		return nil
	})
}

// signInLink returns the link that lets a media user sign in, or nil.
func signInLink(ctx context.Context, q authorityQueries, serverID, mediaUserID string) (*core.AccountMediaUser, error) {
	for _, id := range []string{core.CompactMediaID(mediaUserID), core.HyphenatedMediaID(mediaUserID)} {
		_, link, err := q.mediaUserAccount(ctx, serverID, id)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load media user account: %w", err)
		}
		if link.AllowsSignIn() {
			return &link, nil
		}
	}
	return nil, nil
}
