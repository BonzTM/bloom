package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"golang.org/x/text/cases"

	"github.com/BonzTM/bloom/internal/core"
)

// CreateRole creates one custom role from permissions the actor holds.
func (s *authorityStore) CreateRole(
	ctx context.Context, actorID string, change core.RoleChange, now time.Time,
) (core.Role, error) {
	if err := change.Validate(); err != nil {
		return core.Role{}, err
	}
	id, err := core.NewID()
	if err != nil {
		return core.Role{}, err
	}
	role := core.Role{
		ID: id, Name: change.Name, Description: change.Description,
		CreatedAt: core.NormalizeTime(now), Permissions: change.Permissions,
	}
	err = s.run(ctx, func(q authorityQueries) error {
		actor, actorErr := loadActor(ctx, q, actorID, core.PermissionAdminRoles)
		if actorErr != nil {
			return actorErr
		}
		if err = core.AuthorizeGrant(actor, change.Permissions); err != nil {
			return err
		}
		if err = checkRoleName(ctx, q, "", change.Name); err != nil {
			return err
		}
		if err = q.createRole(ctx, role); err != nil {
			return fmt.Errorf("create role: %w", err)
		}
		return saveRoleGrants(ctx, q, role)
	})
	return role, err
}

// roleColumnGrants holds the permissions that are columns of roles. An older binary
// fails on a stored permission that it does not know, for every account with the
// role, so each permission after migration 00037 is a column and never a
// role_permissions row. Migration 00041 says how to add one.
type roleColumnGrants struct {
	manageOwnAccount     bool
	autoApproveRequests  bool
	handleProblemReports bool
	manageOwnAPIKeys     bool
	makeBackups          bool
	searchReleases       bool
	manageDownloads      bool
}

// splitRoleGrants separates the permissions stored as rows from those in columns.
func splitRoleGrants(permissions []core.Permission) ([]core.Permission, roleColumnGrants) {
	rows, columns := make([]core.Permission, 0, len(permissions)), roleColumnGrants{}
	for _, permission := range permissions {
		switch permission {
		case core.PermissionAccountManageOwn:
			columns.manageOwnAccount = true
		case core.PermissionRequestsAutoApprove:
			columns.autoApproveRequests = true
		case core.PermissionReportsManage:
			columns.handleProblemReports = true
		case core.PermissionAPIKeysManageOwn:
			columns.manageOwnAPIKeys = true
		case core.PermissionAdminBackup:
			columns.makeBackups = true
		case core.PermissionReleasesSearch:
			columns.searchReleases = true
		case core.PermissionDownloadsManage:
			columns.manageDownloads = true
		default:
			rows = append(rows, permission)
		}
	}
	return rows, columns
}

// saveRoleGrants stores a role's permissions.
func saveRoleGrants(ctx context.Context, q authorityQueries, role core.Role) error {
	rows, columns := splitRoleGrants(role.Permissions)
	if err := q.replaceRolePermissions(ctx, role.ID, rows); err != nil {
		return err
	}
	if err := q.setRoleColumnGrants(ctx, role.ID, columns); err != nil {
		return fmt.Errorf("store column permissions: %w", err)
	}
	return nil
}

// checkRoleName rejects a name that differs from another role's only by case,
// because two such roles look the same to an operator.
func checkRoleName(ctx context.Context, q authorityQueries, roleID, name string) error {
	names, err := q.roleNames(ctx, core.MaxRoles)
	if err != nil {
		return fmt.Errorf("list role names: %w", err)
	}
	if roleID == "" && len(names) >= core.MaxRoles {
		return core.ErrRoleLimit
	}
	folder := cases.Fold()
	for id, existing := range names {
		if id != roleID && folder.String(existing) == folder.String(name) {
			return fmt.Errorf("role name: %w", core.ErrAlreadyExists)
		}
	}
	return nil
}

// UpdateRole replaces a custom role's name, description, and permissions.
func (s *authorityStore) UpdateRole(
	ctx context.Context, actorID, roleID string, change core.RoleChange,
) (core.Role, error) {
	if err := change.Validate(); err != nil {
		return core.Role{}, err
	}
	var updated core.Role
	err := s.run(ctx, func(q authorityQueries) error {
		actor, role, err := loadChangeableRole(ctx, q, actorID, roleID)
		if err != nil {
			return err
		}
		if err := core.AuthorizeGrant(actor, change.Permissions); err != nil {
			return err
		}
		if role.Name != change.Name {
			if err := s.checkRename(ctx, q, role, change.Name); err != nil {
				return err
			}
		}
		updated = role
		updated.Name, updated.Description, updated.Permissions = change.Name, change.Description, change.Permissions
		return s.keepingRoleAdministrator(ctx, q, func() error {
			rows, err := q.updateRole(ctx, updated)
			if err = requireOneRow(rows, err, "update role"); err != nil {
				return err
			}
			return saveRoleGrants(ctx, q, updated)
		})
	})
	if err != nil {
		return core.Role{}, err
	}
	return updated, nil
}

// checkRename keeps names that single sign-on refers to. Stored claim mappings
// name roles, so a rename would leave an OIDC grant that no sign-in can remove.
func (s *authorityStore) checkRename(ctx context.Context, q authorityQueries, role core.Role, name string) error {
	if configured := role.Name; slices.Contains(s.oidc.Roles, configured) {
		return core.ErrRoleInUse
	}
	assigned, err := q.countRoleOIDCAssignments(ctx, role.ID)
	if err != nil {
		return fmt.Errorf("count single sign-on role assignments: %w", err)
	}
	if assigned > 0 {
		return core.ErrRoleInUse
	}
	return checkRoleName(ctx, q, role.ID, name)
}

// DeleteRole deletes a custom role and every assignment of it.
func (s *authorityStore) DeleteRole(ctx context.Context, actorID, roleID string) (core.Role, error) {
	var deleted core.Role
	err := s.run(ctx, func(q authorityQueries) error {
		_, role, err := loadChangeableRole(ctx, q, actorID, roleID)
		if err != nil {
			return err
		}
		if configured := role.Name; slices.Contains(s.oidc.Roles, configured) {
			return core.ErrRoleInUse
		}
		defaults, err := q.countRoleSignInDefaults(ctx, roleID)
		if err != nil {
			return fmt.Errorf("count media-server default roles: %w", err)
		}
		if defaults > 0 {
			return core.ErrRoleInUse
		}
		deleted = role
		return s.keepingRoleAdministrator(ctx, q, func() error {
			rows, err := q.deleteRole(ctx, roleID)
			return requireOneRow(rows, err, "delete role")
		})
	})
	if err != nil {
		return core.Role{}, err
	}
	return deleted, nil
}

func loadChangeableRole(
	ctx context.Context, q authorityQueries, actorID, roleID string,
) (core.Authority, core.Role, error) {
	if !core.ValidID(roleID) {
		return core.Authority{}, core.Role{}, core.ErrInvalidArgument
	}
	actor, err := loadActor(ctx, q, actorID, core.PermissionAdminRoles)
	if err != nil {
		return core.Authority{}, core.Role{}, err
	}
	role, err := q.role(ctx, roleID)
	if err != nil {
		return core.Authority{}, core.Role{}, err
	}
	return actor, role, core.AuthorizeRoleChange(actor, role)
}

// loadAssignment authorizes one change to an account's roles.
func loadAssignment(
	ctx context.Context, q authorityQueries, actorID, accountID, roleID string,
) (core.Role, error) {
	if !core.ValidID(accountID) || !core.ValidID(roleID) {
		return core.Role{}, core.ErrInvalidArgument
	}
	actor, err := loadActor(ctx, q, actorID, core.PermissionAdminRoles)
	if err != nil {
		return core.Role{}, err
	}
	role, err := q.role(ctx, roleID)
	if err != nil {
		return core.Role{}, err
	}
	if err := core.AuthorizeGrant(actor, role.Permissions); err != nil {
		return core.Role{}, err
	}
	return role, authorizeTarget(ctx, q, actor, accountID)
}

// authorizeTarget reads the permissions a disabled target would have again, so
// that disabling an owner does not open the account to a limited manager.
func authorizeTarget(ctx context.Context, q authorityQueries, actor core.Authority, accountID string) error {
	if _, err := q.account(ctx, accountID); err != nil {
		return err
	}
	permissions, err := q.permissions(ctx, accountID)
	if err != nil {
		return fmt.Errorf("load target permissions: %w", err)
	}
	return core.AuthorizeAccountChange(actor, core.Authority{AccountID: accountID, Permissions: permissions})
}

// AssignRole adds one operator-managed role to an account.
func (s *authorityStore) AssignRole(
	ctx context.Context, actorID, accountID, roleID string,
) (core.Role, bool, error) {
	var role core.Role
	assigned := false
	err := s.run(ctx, func(q authorityQueries) error {
		var err error
		role, err = loadAssignment(ctx, q, actorID, accountID, roleID)
		if err != nil {
			return err
		}
		assigned, err = assignManualRole(ctx, q, accountID, roleID)
		return err
	})
	return role, assigned, err
}

func assignManualRole(ctx context.Context, q authorityQueries, accountID, roleID string) (bool, error) {
	rows, err := q.assignManualRole(ctx, accountID, roleID)
	if err != nil {
		return false, fmt.Errorf("assign role: %w", err)
	}
	count, err := q.countManualRoles(ctx, accountID)
	if err != nil {
		return false, fmt.Errorf("count assigned roles: %w", err)
	}
	if rows > 0 && count > core.MaxManualAccountRoles {
		return false, core.ErrRoleLimit
	}
	return rows == 1, nil
}

// RemoveRole removes an operator-managed role. A grant that single sign-on gave
// at account creation goes too; a grant that claims map stays, because the
// identity provider owns it.
func (s *authorityStore) RemoveRole(
	ctx context.Context, actorID, accountID, roleID string,
) (core.Role, bool, error) {
	var role core.Role
	removed := false
	err := s.run(ctx, func(q authorityQueries) error {
		var err error
		role, err = loadAssignment(ctx, q, actorID, accountID, roleID)
		if err != nil {
			return err
		}
		return s.keepingRoleAdministrator(ctx, q, func() error {
			removed, err = s.removeAccountRole(ctx, q, accountID, role)
			return err
		})
	})
	if err != nil {
		return role, false, err
	}
	return role, removed, nil
}

func (s *authorityStore) removeAccountRole(
	ctx context.Context, q authorityQueries, accountID string, role core.Role,
) (bool, error) {
	manual, err := q.removeManualRole(ctx, accountID, role.ID)
	if err != nil {
		return false, fmt.Errorf("remove role: %w", err)
	}
	mapped, err := s.accountMappedRoles(ctx, q, accountID)
	if err != nil {
		return false, err
	}
	if core.RoleMappedByOIDC(mapped, role.Name) {
		if manual == 0 {
			return false, core.ErrRoleManagedByOIDC
		}
		return true, nil
	}
	external, err := q.removeOIDCRole(ctx, accountID, role.ID)
	if err != nil {
		return false, fmt.Errorf("remove single sign-on role: %w", err)
	}
	return manual+external > 0, nil
}

// accountMappedRoles returns the mappings of the configured provider. While
// single sign-on is off no claim can assign a role, so there are none.
func (s *authorityStore) accountMappedRoles(
	ctx context.Context, q authorityQueries, accountID string,
) ([][]string, error) {
	if s.oidc.Issuer == "" {
		return nil, nil
	}
	encoded, err := q.mappedRoles(ctx, accountID, s.oidc.Issuer)
	if err != nil {
		return nil, fmt.Errorf("list mapped roles: %w", err)
	}
	mapped := make([][]string, 0, len(encoded))
	for _, value := range encoded {
		roles, err := decodeMappedRoles(value)
		if err != nil {
			return nil, err
		}
		mapped = append(mapped, roles)
	}
	return mapped, nil
}

var errAuthorityForeignKey = errors.New("a stored record refers to the account")
