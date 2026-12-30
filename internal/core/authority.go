package core

import (
	"errors"
	"slices"
)

// Rules for changing who may do what. The storage adapters call them inside the
// serialized transaction that applies the change, so a rule never decides on
// permissions that another request has just taken away.

var (
	// ErrLastRoleAdministrator reports a change that would leave no enabled
	// account able to administer roles.
	ErrLastRoleAdministrator = errors.New("at least one enabled account must be able to sign in and administer roles")
	// ErrPermissionNotHeld reports an attempt to grant or to act on permissions
	// that the acting account does not hold.
	ErrPermissionNotHeld = errors.New("you cannot grant or manage permissions that you do not have")
	// ErrOwnAccount reports an attempt to disable or delete the acting account.
	ErrOwnAccount = errors.New("you cannot disable or delete your own account")
	// ErrRoleBuiltIn reports an attempt to change a built-in role.
	ErrRoleBuiltIn = errors.New("built-in roles cannot be changed or deleted")
	// ErrRoleInUse reports a role that sign-in configuration depends on.
	ErrRoleInUse = errors.New("the role is used by sign-in settings")
	// ErrRoleLimit reports that a role or role-assignment bound is reached.
	ErrRoleLimit = errors.New("the role limit is reached")
	// ErrRoleManagedByOIDC reports a role that single sign-on claims assign.
	ErrRoleManagedByOIDC = errors.New("single sign-on assigns this role; change it at the identity provider")
	// ErrLastSignInMethod reports the removal of an account's only way to sign in.
	ErrLastSignInMethod = errors.New("this link is the account's only way to sign in")
	// ErrAccountHasHistory reports an account that other records still name.
	ErrAccountHasHistory = errors.New("the account has requests, invites or imports; disable it instead")
)

// Authority is one account's effective permissions at decision time.
type Authority struct {
	AccountID   string
	Permissions []Permission
}

// Holds reports whether the authority contains permission.
func (a Authority) Holds(permission Permission) bool {
	return slices.Contains(a.Permissions, permission)
}

// Covers reports whether the authority contains every listed permission.
func (a Authority) Covers(permissions []Permission) bool {
	for _, permission := range permissions {
		if !a.Holds(permission) {
			return false
		}
	}
	return true
}

// Require returns ErrForbidden when the authority lacks permission.
func (a Authority) Require(permission Permission) error {
	if !a.Holds(permission) {
		return ErrForbidden
	}
	return nil
}

// AuthorizeGrant allows handing out permissions only when the acting account
// holds all of them.
func AuthorizeGrant(actor Authority, granted []Permission) error {
	if !actor.Covers(DerivedPermissions(granted)) {
		return ErrPermissionNotHeld
	}
	return nil
}

// AuthorizeAccountChange allows managing an account only when the acting
// account holds everything the target holds. Without it a limited manager could
// disable an owner, or link a media user they control to an owner's account and
// sign in as that owner.
func AuthorizeAccountChange(actor, target Authority) error {
	if actor.AccountID == target.AccountID {
		return nil
	}
	if !actor.Covers(target.Permissions) {
		return ErrPermissionNotHeld
	}
	return nil
}

// AuthorizeMediaDataGrant allows an operator to give an account a media user's
// personal data only when the operator may read everyone's data. Otherwise an
// operator could link any media user to an account of their own and read it.
func AuthorizeMediaDataGrant(actor Authority) error {
	if !actor.Holds(PermissionStatsReadAll) {
		return ErrPermissionNotHeld
	}
	return nil
}

// CheckRoleAdministratorsRemain rejects a change that removes the last enabled
// account able to administer roles.
func CheckRoleAdministratorsRemain(before, after int64) error {
	if before > 0 && after == 0 {
		return ErrLastRoleAdministrator
	}
	return nil
}
