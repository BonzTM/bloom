package db

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	signInLinkPageSize = 500
	// confirmationInterval spares a write for each link and answer.
	confirmationInterval = time.Hour
)

// signInLinkState is what Bloom knows about one link's way in.
type signInLinkState struct {
	accountID, mediaUserID string
	refused                bool
	confirmedAt            time.Time
}

// BeginMediaUserRemoval implements core.MediaUserSignInRecorder.
func (s *authorityStore) BeginMediaUserRemoval(
	ctx context.Context, actorID, serverID, mediaUserID string, now time.Time,
) error {
	return s.run(ctx, func(q authorityQueries) error {
		if actorID != "" {
			if _, err := s.authorizeRemoval(ctx, q, actorID, serverID, mediaUserID); err != nil {
				return err
			}
		}
		err := s.keepingRoleAdministrator(ctx, q, func() error { return q.refuseSignIn(ctx, serverID, mediaUserID, now) })
		if err != nil {
			return err
		}
		return advanceServerEpoch(ctx, q, serverID)
	})
}

// EndMediaUserSignIn implements core.MediaUserSignInRecorder. The epoch also ends
// a session that is stored only after this transaction.
func (s *authorityStore) EndMediaUserSignIn(
	ctx context.Context, serverID, mediaUserID string, refused bool, now time.Time,
) error {
	if !core.ValidID(serverID) || !core.ValidMediaItemID(mediaUserID) {
		return fmt.Errorf("end media user sign-in: %w", core.ErrInvalidArgument)
	}
	return s.run(ctx, func(q authorityQueries) error {
		if refused {
			// The server has already done it, so no rule can refuse the record.
			if err := q.refuseSignIn(ctx, serverID, mediaUserID, now); err != nil {
				return fmt.Errorf("record refused media user: %w", err)
			}
		}
		if err := q.advanceMediaUserEpoch(ctx, serverID, mediaUserID); err != nil {
			return fmt.Errorf("advance media user epoch: %w", err)
		}
		if err := q.deleteMediaUserSessions(ctx, serverID, mediaUserID); err != nil {
			return fmt.Errorf("delete media user sessions: %w", err)
		}
		return advanceServerEpoch(ctx, q, serverID)
	})
}

// AllowMediaUserSignIn implements core.MediaUserSignInRecorder.
func (s *authorityStore) AllowMediaUserSignIn(ctx context.Context, serverID, mediaUserID string, now time.Time) error {
	return s.run(ctx, func(q authorityQueries) error {
		if err := q.confirmSignIn(ctx, serverID, mediaUserID, now); err != nil {
			return fmt.Errorf("record allowed media user: %w", err)
		}
		return advanceServerEpoch(ctx, q, serverID)
	})
}

func advanceServerEpoch(ctx context.Context, q authorityQueries, serverID string) error {
	if err := q.advanceServerEpoch(ctx, serverID); err != nil {
		return fmt.Errorf("advance server sign-in epoch: %w", err)
	}
	return nil
}

// confirmUnlessChanging records a sign that the media user can sign in. While
// another operation changes the user, that operation knows better: it marked the
// user before it asked the server, and this sign may be older than its effect.
func confirmUnlessChanging(ctx context.Context, q authorityQueries, serverID, mediaUserID string, now time.Time) error {
	changing, err := q.mediaUserLocked(ctx, serverID, mediaUserID, now)
	if err != nil {
		return fmt.Errorf("check media user lock: %w", err)
	}
	if changing {
		return nil
	}
	if err = q.confirmSignIn(ctx, serverID, mediaUserID, now); err != nil {
		return fmt.Errorf("confirm media user sign-in: %w", err)
	}
	return nil
}

// refuseWhileChanging marks a new link whose media user is being disabled or
// deleted right now: the running operation did not see the link.
func refuseWhileChanging(ctx context.Context, q authorityQueries, link core.AccountMediaUser) error {
	changing, err := q.mediaUserLocked(ctx, link.MediaServerID, link.MediaUserID, link.UpdatedAt)
	if err != nil {
		return fmt.Errorf("check media user lock: %w", err)
	}
	if !changing {
		return nil
	}
	if err = q.refuseSignIn(ctx, link.MediaServerID, link.MediaUserID, link.UpdatedAt); err != nil {
		return fmt.Errorf("mark changing media user: %w", err)
	}
	return nil
}

// MediaSignInEpoch implements core.MediaUserStatusRecorder.
func (s *authorityStore) MediaSignInEpoch(ctx context.Context, serverID string) (int64, error) {
	settings, err := s.read.signInSettings(ctx, serverID)
	return settings.Epoch, err
}

// RecordMediaUserStatuses implements core.MediaUserStatusRecorder.
func (s *authorityStore) RecordMediaUserStatuses(ctx context.Context, answer core.MediaUserStatusAnswer) error {
	disabled := make(map[string]bool, len(answer.Disabled))
	for id, value := range answer.Disabled {
		disabled[core.CanonicalMediaID(id)] = value
	}
	return s.run(ctx, func(q authorityQueries) error {
		settings, err := q.signInSettings(ctx, answer.MediaServerID)
		if err != nil || settings.Epoch != answer.Epoch {
			return err
		}
		after := ""
		for {
			links, err := q.signInLinks(ctx, answer.MediaServerID, after, signInLinkPageSize)
			if err != nil {
				return fmt.Errorf("list sign-in links: %w", err)
			}
			for _, link := range links {
				value, known := disabled[core.CanonicalMediaID(link.mediaUserID)]
				if err = recordLinkState(ctx, q, answer, link, value || !known); err != nil {
					return err
				}
				after = link.accountID
			}
			if len(links) < signInLinkPageSize {
				return nil
			}
		}
	})
}

func recordLinkState(
	ctx context.Context, q authorityQueries, answer core.MediaUserStatusAnswer, link signInLinkState, refused bool,
) error {
	switch {
	case refused && !link.refused:
		if err := q.refuseSignIn(ctx, answer.MediaServerID, link.mediaUserID, answer.AskedAt); err != nil {
			return fmt.Errorf("record refused media user: %w", err)
		}
		return nil
	case refused, !link.refused && answer.AskedAt.Sub(link.confirmedAt) < confirmationInterval:
		return nil
	default:
		return confirmUnlessChanging(ctx, q, answer.MediaServerID, link.mediaUserID, answer.AskedAt)
	}
}
