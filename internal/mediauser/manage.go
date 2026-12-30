package mediauser

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// ErrUnknownLibrary reports a selected library the media server does not have.
var ErrUnknownLibrary = fmt.Errorf("unknown library: %w", core.ErrInvalidArgument)

// Ref names one user on one registered media server.
type Ref struct {
	ServerID string
	UserID   string
}

func (r Ref) valid() bool { return core.ValidID(r.ServerID) && core.ValidMediaItemID(r.UserID) }

// Update applies one partial policy change to a user that is not an administrator.
func (s *Service) Update(ctx context.Context, ref Ref, change core.MediaUserPolicyChange) error {
	if change.Empty() || !ref.valid() {
		return core.ErrInvalidArgument
	}
	if err := change.Validate(); err != nil {
		return err
	}
	return s.deps.Locks.Do(ctx, ref.ServerID, ref.UserID, func(ctx context.Context) error {
		return s.updateLocked(ctx, ref, change)
	})
}

func (s *Service) updateLocked(ctx context.Context, ref Ref, change core.MediaUserPolicyChange) error {
	user, err := s.changeable(ctx, ref)
	if err != nil {
		return err
	}
	if change.Libraries != nil && len(user.BlockedLibraryIDs) > 0 {
		return core.ErrMediaUserLibrariesBlocked
	}
	if err := s.checkLibraries(ctx, ref.ServerID, change.Libraries); err != nil {
		return err
	}
	if err := s.deps.Servers.UpdateUserPolicy(ctx, ref.ServerID, ref.UserID, change); err != nil {
		return fmt.Errorf("update media user policy: %w", err)
	}
	if change.Disabled == nil || *change.Disabled {
		return nil
	}
	// An operator who enables someone again has answered every expiry that is
	// already due, even one whose worker has not recorded its result. Without
	// this the next pass would disable the user again. One still ahead stays.
	now := core.NormalizeTime(s.deps.Clock.Now())
	if err := s.deps.Expiries.ForgetMediaUserExpiry(ctx, ref.ServerID, ref.UserID, now); err != nil {
		return fmt.Errorf("forget due media user expiry: %w", err)
	}
	return nil
}

// Delete removes a user that is not an administrator from the media server. It
// succeeds only when the server confirms the removal.
func (s *Service) Delete(ctx context.Context, ref Ref) error {
	if !ref.valid() {
		return core.ErrInvalidArgument
	}
	return s.deps.Locks.Do(ctx, ref.ServerID, ref.UserID, func(ctx context.Context) error {
		_, err := s.deleteLocked(ctx, ref)
		return err
	})
}

// deleteLocked reports whether the user still existed.
func (s *Service) deleteLocked(ctx context.Context, ref Ref) (bool, error) {
	existed := true
	_, err := s.changeable(ctx, ref)
	if err == nil {
		err = s.deps.Servers.DeleteUser(ctx, ref.ServerID, ref.UserID)
	} else {
		existed = false
	}
	if errors.Is(err, core.ErrNotFound) {
		err = s.confirmGone(ctx, ref)
	}
	if err != nil {
		return false, fmt.Errorf("delete media user: %w", err)
	}
	if err := s.deps.Expiries.ForgetMediaUserExpiry(ctx, ref.ServerID, ref.UserID, time.Time{}); err != nil {
		return false, fmt.Errorf("forget deleted media user expiry: %w", err)
	}
	return existed, nil
}

// confirmGone proves a "not found" against the server's complete user list. On
// its own it is no proof: a proxy in front of the server can answer 404 for
// everything.
func (s *Service) confirmGone(ctx context.Context, ref Ref) error {
	users, err := s.deps.Servers.ManagedUsers(ctx, ref.ServerID)
	if err != nil {
		return fmt.Errorf("confirm media user removal: %w", err)
	}
	if !users.ProvesAbsent(ref.UserID) {
		return core.ErrMediaUserRemovalUnconfirmed
	}
	return nil
}

// changeable reads the user as it is now and refuses an administrator. Every
// use case that changes a person starts here.
func (s *Service) changeable(ctx context.Context, ref Ref) (core.ManagedMediaUser, error) {
	if !ref.valid() {
		return core.ManagedMediaUser{}, core.ErrInvalidArgument
	}
	user, err := s.deps.Servers.ManagedUser(ctx, ref.ServerID, ref.UserID)
	if err != nil {
		return core.ManagedMediaUser{}, fmt.Errorf("read media user: %w", err)
	}
	if err := core.GuardMediaUserChange(user.Administrator); err != nil {
		return core.ManagedMediaUser{}, err
	}
	return user, nil
}

func (s *Service) checkLibraries(ctx context.Context, serverID string, access *core.MediaUserLibraryAccess) error {
	if access == nil || len(access.IDs) == 0 {
		return nil
	}
	available, err := s.Libraries(ctx, serverID)
	if err != nil {
		return err
	}
	for _, id := range access.IDs {
		wanted := core.CompactMediaID(id)
		if !slices.ContainsFunc(available, func(library core.Library) bool { return library.ID == wanted }) {
			return ErrUnknownLibrary
		}
	}
	return nil
}

// AuditResource names a person in the audit stream.
func AuditResource(ref Ref) string {
	return "media_server:" + ref.ServerID + "/media_user:" + core.CompactMediaID(ref.UserID)
}
