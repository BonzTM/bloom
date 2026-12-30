package mediauser

import (
	"context"
	"fmt"
	"slices"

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
	if change.Empty() {
		return core.ErrInvalidArgument
	}
	if err := change.Validate(); err != nil {
		return err
	}
	if _, err := s.changeable(ctx, ref); err != nil {
		return err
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
	// An operator who enables someone again has answered an expiry that
	// already ran; one still ahead stays.
	if err := s.deps.Expiries.ForgetMediaUserExpiry(ctx, ref.ServerID, ref.UserID, true); err != nil {
		return fmt.Errorf("forget settled media user expiry: %w", err)
	}
	return nil
}

// Delete removes a user that is not an administrator from the media server.
func (s *Service) Delete(ctx context.Context, ref Ref) error {
	if _, err := s.changeable(ctx, ref); err != nil {
		return err
	}
	if err := s.deps.Servers.DeleteUser(ctx, ref.ServerID, ref.UserID); err != nil {
		return fmt.Errorf("delete media user: %w", err)
	}
	if err := s.deps.Expiries.ForgetMediaUserExpiry(ctx, ref.ServerID, ref.UserID, false); err != nil {
		return fmt.Errorf("forget deleted media user expiry: %w", err)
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
