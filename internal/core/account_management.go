package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxRoleDescriptionBytes bounds a role description.
	MaxRoleDescriptionBytes = 256
	// MaxRoles bounds the roles in one installation.
	MaxRoles = 100
	// MaxManualAccountRoles bounds operator-assigned roles on one account. It
	// leaves room for single sign-on grants below MaxAccountRoleAssignments.
	MaxManualAccountRoles = 25
)

// RoleChange carries the editable fields of a custom role.
type RoleChange struct {
	Name        string
	Description string
	Permissions []Permission
}

// Validate checks the fields before persistence.
func (c RoleChange) Validate() error {
	if !ValidRoleName(c.Name) {
		return &InvalidArgumentError{Field: "name", Code: "invalid", Message: "must be 1 to 64 bytes without surrounding spaces or control characters"}
	}
	if len(c.Description) > MaxRoleDescriptionBytes || !utf8.ValidString(c.Description) ||
		strings.ContainsFunc(c.Description, unicode.IsControl) {
		return &InvalidArgumentError{Field: "description", Code: "invalid", Message: "must be at most 256 bytes without control characters"}
	}
	seen := make(map[Permission]struct{}, len(c.Permissions))
	for _, permission := range c.Permissions {
		if _, duplicate := seen[permission]; duplicate || !permission.Valid() {
			return &InvalidArgumentError{Field: "permissions", Code: "invalid", Message: "must list published permissions once each"}
		}
		seen[permission] = struct{}{}
	}
	return nil
}

// RoleManager creates, changes, and deletes custom roles. Every method checks
// the acting account's current permissions in the transaction it commits.
type RoleManager interface {
	CreateRole(ctx context.Context, actorID string, change RoleChange, now time.Time) (Role, error)
	UpdateRole(ctx context.Context, actorID, roleID string, change RoleChange) (Role, error)
	DeleteRole(ctx context.Context, actorID, roleID string) (Role, error)
}

// AccountRoleManager assigns and removes operator-managed roles. The boolean
// reports whether the assignment changed.
type AccountRoleManager interface {
	AssignRole(ctx context.Context, actorID, accountID, roleID string) (Role, bool, error)
	RemoveRole(ctx context.Context, actorID, accountID, roleID string) (Role, bool, error)
}

// AccountManager creates, disables, and deletes accounts for an operator.
type AccountManager interface {
	CreateManagedAccount(ctx context.Context, actorID string, account Account, roleIDs []string) ([]Role, error)
	SetAccountDisabled(ctx context.Context, actorID, accountID string, disabled bool) error
	DeleteAccount(ctx context.Context, actorID, accountID string) error
}

// NewManagedAccount validates and hashes a local account chosen by an operator.
func NewManagedAccount(username, password string, now time.Time) (Account, error) {
	canonical, err := CanonicalUsername(username)
	if err != nil {
		return Account{}, &InvalidArgumentError{Field: "username", Code: "invalid", Message: "must be 3 to 64 letters, digits, dots, dashes or underscores"}
	}
	if err = ValidateNewPassword(password); err != nil {
		return Account{}, &InvalidArgumentError{Field: "password", Code: "invalid", Message: err.Error()}
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Account{}, fmt.Errorf("hash managed account password: %w", err)
	}
	id, err := NewID()
	if err != nil {
		return Account{}, err
	}
	return Account{ID: id, Username: canonical, PasswordHash: &hash, CreatedAt: NormalizeTime(now)}, nil
}

// AuthorizeRoleChange protects built-in roles, and roles that hold permissions
// the acting account does not have.
func AuthorizeRoleChange(actor Authority, role Role) error {
	if err := actor.Require(PermissionAdminRoles); err != nil {
		return err
	}
	if role.BuiltIn {
		return ErrRoleBuiltIn
	}
	return AuthorizeGrant(actor, role.Permissions)
}

// RoleMappedByOIDC reports whether single sign-on claims currently assign the
// role, so that removing it by hand would only last until the next sign-in.
func RoleMappedByOIDC(mapped [][]string, roleName string) bool {
	return slices.ContainsFunc(mapped, func(roles []string) bool { return slices.Contains(roles, roleName) })
}
