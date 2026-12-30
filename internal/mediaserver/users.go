package mediaserver

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// managementSlotWait lets a user operation queue briefly behind other calls to
// the same server instead of failing an administrator's click at once.
const managementSlotWait = 2 * time.Second

// ManagedUsers lists one server's users with their policy facts, by name.
func (s *Service) ManagedUsers(ctx context.Context, id string) (core.ManagedMediaUsers, error) {
	var users core.ManagedMediaUsers
	err := withUserCapability(ctx, s, id, "list_users", canManageUsers,
		func(callCtx context.Context, directory core.MediaUserDirectory) error {
			var listErr error
			users, listErr = directory.ListManagedUsers(callCtx)
			return listErr
		})
	return users, err
}

// ManagedUser reads one user. A missing user is core.ErrNotFound.
func (s *Service) ManagedUser(ctx context.Context, id, userID string) (core.ManagedMediaUser, error) {
	var user core.ManagedMediaUser
	err := withUserCapability(ctx, s, id, "get_user", canManageUsers,
		func(callCtx context.Context, directory core.MediaUserDirectory) error {
			found := false
			var findErr error
			user, found, findErr = directory.FindManagedUser(callCtx, userID)
			if findErr == nil && !found {
				return core.ErrNotFound
			}
			return findErr
		})
	return user, err
}

// UpdateUserPolicy changes selected policy fields of a user that is not an administrator.
func (s *Service) UpdateUserPolicy(ctx context.Context, id, userID string, change core.MediaUserPolicyChange) error {
	return withUserCapability(ctx, s, id, "set_user_policy", canManageUsers,
		func(callCtx context.Context, writer core.MediaUserWriter) error {
			return writer.UpdateUserPolicy(callCtx, userID, change)
		})
}

// DeleteUser removes a user that is not an administrator.
func (s *Service) DeleteUser(ctx context.Context, id, userID string) error {
	return withUserCapability(ctx, s, id, "delete_user", canManageUsers,
		func(callCtx context.Context, writer core.MediaUserWriter) error {
			return writer.DeleteUser(callCtx, userID)
		})
}

// SetUserPassword replaces the password of a user that is not an administrator.
func (s *Service) SetUserPassword(ctx context.Context, id, userID, password string) error {
	return withUserCapability(ctx, s, id, "set_user_password", canSetPassword,
		func(callCtx context.Context, setter core.MediaUserPasswordSetter) error {
			return setter.SetUserPassword(callCtx, userID, password)
		})
}

func canManageUsers(capabilities core.Capabilities) bool { return capabilities.ManageUsers }

func canSetPassword(capabilities core.Capabilities) bool { return capabilities.SetPassword }

// withUserCapability runs call against the adapter's port when the adapter
// both advertises and implements the capability.
func withUserCapability[Port any](
	ctx context.Context, s *Service, id, operation string, allowed func(core.Capabilities) bool,
	call func(context.Context, Port) error,
) error {
	acquired, err := s.adapterWithin(ctx, id, operation, managementSlotWait)
	if err != nil {
		return err
	}
	defer acquired.release()
	port, ok := acquired.entry.adapter.(Port)
	if !ok || !allowed(acquired.entry.adapter.Capabilities()) {
		return core.ErrMediaUserManagementUnsupported
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	if err := call(callCtx, port); err != nil {
		return fmt.Errorf("media server %s: %w", operation, err)
	}
	return nil
}
