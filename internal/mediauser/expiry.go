package mediauser

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// SetExpiry schedules, extends, or shortens a person's access. It does not
// enable a user whose earlier expiry already ran.
func (s *Service) SetExpiry(
	ctx context.Context, ref Ref, expiresAt time.Time, action core.MediaUserExpiryAction,
) error {
	now := core.NormalizeTime(s.deps.Clock.Now())
	if !action.Valid() || !expiresAt.After(now) {
		return core.ErrInvalidArgument
	}
	user, err := s.changeable(ctx, ref)
	if err != nil {
		return err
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

// gone reports whether a server's complete user list proves the user no longer
// exists. A bare "not found" is not proof: a proxy in front of the server can
// answer 404 for everything.
func (s *Service) gone(ctx context.Context, ref Ref) (bool, error) {
	users, err := s.deps.Servers.ManagedUsers(ctx, ref.ServerID)
	if err != nil {
		return false, fmt.Errorf("confirm media user removal: %w", err)
	}
	if users.Skipped > 0 || len(users.Users) == 0 {
		return false, nil
	}
	wanted := core.CompactMediaID(ref.UserID)
	for _, user := range users.Users {
		if core.CompactMediaID(user.ID) == wanted {
			return false, nil
		}
	}
	return true, nil
}
