package mediauser

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// SetExpiry schedules, extends, or shortens a person's access. It does not
// enable a user whose earlier expiry already ran.
func (s *Service) SetExpiry(
	ctx context.Context, actorID string, ref Ref, expiresAt time.Time, action core.MediaUserExpiryAction,
) error {
	now := core.NormalizeTime(s.deps.Clock.Now())
	if !action.Valid() || !expiresAt.After(now) {
		return core.ErrInvalidArgument
	}
	user, err := s.changeable(ctx, ref)
	if err != nil {
		return err
	}
	err = s.deps.Accounts.AuthorizeMediaUserRemoval(ctx, actorID, ref.ServerID, ref.UserID)
	if err != nil {
		return fmt.Errorf("authorize media user removal: %w", err)
	}
	expiry, err := core.NewMediaUserExpiry(ref.ServerID, user.ID, user.Name, action, expiresAt, now)
	if err != nil {
		return err
	}
	if err := s.deps.Expiries.SetMediaUserExpiry(ctx, expiry); err != nil {
		return fmt.Errorf("schedule media user expiry: %w", err)
	}
	return nil
}

// ClearExpiry lets a person's access continue. It works while the media server
// is down: it only removes Bloom's own record.
func (s *Service) ClearExpiry(ctx context.Context, ref Ref) error {
	if !ref.valid() {
		return core.ErrInvalidArgument
	}
	now := core.NormalizeTime(s.deps.Clock.Now())
	if err := s.deps.Expiries.ClearMediaUserExpiry(ctx, ref.ServerID, ref.UserID, now); err != nil {
		return fmt.Errorf("clear media user expiry: %w", err)
	}
	return nil
}

func (s *Service) expiriesByUser(ctx context.Context, serverID string) (map[string]core.MediaUserExpiry, error) {
	expiries, err := s.deps.Expiries.ListMediaUserExpiries(ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("list people expiries: %w", err)
	}
	result := make(map[string]core.MediaUserExpiry, len(expiries))
	for _, expiry := range expiries {
		result[core.CompactMediaID(expiry.MediaUserID)] = expiry
	}
	return result, nil
}

var (
	// errExpiryDropped means the record was removed while its worker waited.
	errExpiryDropped = errors.New("access expiry no longer applies")
	errNotDisabled   = errors.New("the media server did not keep the user disabled")
)

// applyExpiry ends one person's access under their lock. holds is asked once
// the lock is held, so an operator who enabled the person meanwhile wins. It
// reports whether the user still existed, and in writes whether a change began.
func (s *Service) applyExpiry(
	ctx context.Context, ref Ref, action core.MediaUserExpiryAction, writes *serverWrites,
	holds func(context.Context) (bool, error),
) (existed bool, retErr error) {
	err := s.deps.Locks.Do(ctx, ref.ServerID, ref.UserID, func(ctx context.Context) error {
		held, err := holds(ctx)
		if err != nil {
			return core.NotAsked(err)
		}
		if !held {
			return errExpiryDropped
		}
		if action == core.MediaUserExpiryDelete {
			existed, err = s.deleteLocked(ctx, "", ref, writes)
			return err
		}
		existed, err = s.disableLocked(ctx, ref, writes)
		return err
	})
	return existed, err
}

// disableLocked disables a user and reads them back: another client of the
// media server may have written an older policy over the change.
func (s *Service) disableLocked(ctx context.Context, ref Ref, writes *serverWrites) (bool, error) {
	disabled := true
	err := s.updateLocked(ctx, "", ref, core.MediaUserPolicyChange{Disabled: &disabled}, writes)
	if errors.Is(err, core.ErrNotFound) {
		if err = s.confirmGone(ctx, ref); err != nil {
			return false, err
		}
		return false, s.endSignIn(ctx, ref, true)
	}
	if err != nil {
		return true, err
	}
	user, err := s.deps.Servers.ManagedUser(ctx, ref.ServerID, ref.UserID)
	if err != nil {
		return true, fmt.Errorf("verify disabled media user: %w", err)
	}
	if !user.Disabled {
		return true, errNotDisabled
	}
	return true, nil
}
