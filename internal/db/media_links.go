package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// SetMediaLink links a media user to an account for an operator and authorizes
// it to sign in. The caller has already confirmed the media user upstream.
func (s *authorityStore) SetMediaLink(ctx context.Context, operator core.SessionProof, link core.AccountMediaUser) error {
	link.Source = core.AccountMediaUserSourceAdmin
	if err := core.ValidateAccountMediaUser(link); err != nil {
		return err
	}
	return s.run(ctx, func(q authorityQueries) error {
		// The media server was asked in between, which may have taken a while.
		if _, err := proveSession(ctx, q, operator); err != nil {
			return err
		}
		actor, err := loadActor(ctx, q, operator.AccountID, core.PermissionAdminSettings)
		if err != nil {
			return err
		}
		if err = core.AuthorizeMediaDataGrant(actor); err != nil {
			return err
		}
		if err = authorizeTarget(ctx, q, actor, link.AccountID); err != nil {
			return err
		}
		return s.keepingRoleAdministrator(ctx, q, func() error {
			// An administrator's choice outranks a link that was removed from another
			// account, so the removed link no longer reserves the media user.
			if blockErr := q.blockOtherMatches(ctx, link); blockErr != nil {
				return fmt.Errorf("block username matches: %w", blockErr)
			}
			if clearErr := q.clearRemovedLinks(ctx, link); clearErr != nil {
				return fmt.Errorf("clear removed media links: %w", clearErr)
			}
			return replaceLink(ctx, q, link)
		})
	})
}

// replaceLink stores an authorized link and ends the sessions of the media user
// that it replaces.
func replaceLink(ctx context.Context, q authorityQueries, link core.AccountMediaUser) error {
	previous, err := optionalLink(q.accountMediaLink(ctx, link.AccountID, link.MediaServerID))
	if err != nil {
		return fmt.Errorf("load media link: %w", err)
	}
	if err = q.authorizeLink(ctx, link); err != nil {
		return fmt.Errorf("store media link: %w", err)
	}
	if err = refuseWhileChanging(ctx, q, link); err != nil {
		return err
	}
	if previous == nil || previous.MediaUserID == link.MediaUserID {
		return nil
	}
	if err = q.deleteMediaSessions(ctx, link.AccountID, link.MediaServerID); err != nil {
		return fmt.Errorf("end sessions of replaced media link: %w", err)
	}
	return nil
}

// RemoveMediaLink removes an account's link for an operator. The row stays, so
// that neither a username match nor the holder restores it.
func (s *authorityStore) RemoveMediaLink(
	ctx context.Context, actorID, accountID, serverID string, now time.Time,
) error {
	if !core.ValidID(accountID) || !core.ValidID(serverID) || now.IsZero() {
		return core.ErrInvalidArgument
	}
	return s.run(ctx, func(q authorityQueries) error {
		actor, err := loadActor(ctx, q, actorID, core.PermissionAdminSettings)
		if err != nil {
			return err
		}
		if err = authorizeTarget(ctx, q, actor, accountID); err != nil {
			return err
		}
		return s.removeLink(ctx, q, accountID, serverID, now, false)
	})
}

func (s *authorityStore) removeLink(
	ctx context.Context, q authorityQueries, accountID, serverID string, now time.Time, byHolder bool,
) error {
	return s.keepingRoleAdministrator(ctx, q, func() error {
		rows, err := q.suppressLink(ctx, accountID, serverID, now, byHolder)
		if err = requireOneRow(rows, err, "remove media link"); err != nil {
			return err
		}
		if err = q.blockMatch(ctx, accountID, serverID); err != nil {
			return fmt.Errorf("block username match: %w", err)
		}
		if err = q.deleteMediaSessions(ctx, accountID, serverID); err != nil {
			return fmt.Errorf("end sessions of removed media link: %w", err)
		}
		return nil
	})
}

// UnlinkMediaUser removes the holder's own link unless it is the only way to
// sign in.
func (s *authorityStore) UnlinkMediaUser(
	ctx context.Context, holder core.SessionProof, serverID string, now time.Time,
) error {
	accountID := holder.AccountID
	if !core.ValidID(accountID) || !core.ValidID(serverID) || now.IsZero() {
		return core.ErrInvalidArgument
	}
	return s.run(ctx, func(q authorityQueries) error {
		if _, err := proveSession(ctx, q, holder); err != nil {
			return err
		}
		if err := s.removeLink(ctx, q, accountID, serverID, now, true); err != nil {
			return err
		}
		usable, err := q.countUsableSignIns(ctx, accountID, s.oidc.Issuer)
		if err != nil {
			return fmt.Errorf("count sign-in methods: %w", err)
		}
		if usable == 0 {
			return core.ErrLastSignInMethod
		}
		return nil
	})
}

// MediaSessionLinked reports whether the link that started a session still lets
// the same media user sign in as the account.
func (s *authorityStore) MediaSessionLinked(ctx context.Context, session core.MediaSession) (bool, error) {
	link, err := s.read.accountMediaLink(ctx, session.AccountID, session.MediaServerID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return link.MediaUserID == session.MediaUserID && link.SignInEpoch == session.Epoch && link.AllowsSignIn(), nil
}

// DeleteMediaServer deletes a registration, its links and the sessions from it. A sign-in
// that stores its session later leaves one that gives no access. Invites keep their server.
func (s *authorityStore) DeleteMediaServer(ctx context.Context, id string) error {
	return s.runIn(ctx, s.serverTx(id), func(q authorityQueries) error {
		invited, err := q.mediaServerHasInvites(ctx, id)
		if err != nil {
			return fmt.Errorf("look for invites of media server: %w", err)
		}
		if invited {
			return core.ErrMediaServerHasInvites
		}
		return s.keepingRoleAdministrator(ctx, q, func() error {
			rows, err := q.deleteMediaServer(ctx, id)
			if err = requireOneRow(rows, err, "delete media server"); err != nil {
				return err
			}
			if err = q.deleteMediaServerSessions(ctx, id); err != nil {
				return fmt.Errorf("end sessions of deleted media server: %w", err)
			}
			return nil
		})
	})
}
