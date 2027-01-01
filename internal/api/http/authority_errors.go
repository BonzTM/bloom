package http

import (
	"errors"
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	codeAccountConflict       = "account_conflict"
	codeMediaUserUnlinked     = "media_user_unlinked"
	codeProvisioningDisabled  = "provisioning_disabled"
	codeLastRoleAdministrator = "last_role_administrator"
	codePermissionNotHeld     = "permission_not_held"
	codeOwnAccount            = "own_account"
	codeRoleBuiltIn           = "role_built_in"
	codeRoleInUse             = "role_in_use"
	codeRoleLimit             = "role_limit"
	codeRoleManagedExternally = "role_managed_externally"
	codeAccountHasHistory     = "account_has_history"
	codeNoLocalPassword       = "no_local_password"
	codeLastSignInMethod      = "last_sign_in_method"
	codeRecentSignInRequired  = "recent_sign_in_required"
	codeSessionRequired       = "session_required"
	codeAPIKeyLimit           = "api_key_limit" //nolint:gosec // An error code, no credential.
)

var authorityErrorClasses = []struct {
	err    error
	status int
	code   string
}{
	{core.ErrMediaAccountConflict, http.StatusConflict, codeAccountConflict},
	{core.ErrMediaUserUnlinked, http.StatusForbidden, codeMediaUserUnlinked},
	{core.ErrMediaSignInProvisioningDisabled, http.StatusForbidden, codeProvisioningDisabled},
	{core.ErrLastRoleAdministrator, http.StatusConflict, codeLastRoleAdministrator},
	{core.ErrPermissionNotHeld, http.StatusForbidden, codePermissionNotHeld},
	{core.ErrOwnAccount, http.StatusConflict, codeOwnAccount},
	{core.ErrRoleBuiltIn, http.StatusConflict, codeRoleBuiltIn},
	{core.ErrRoleInUse, http.StatusConflict, codeRoleInUse},
	{core.ErrRoleLimit, http.StatusConflict, codeRoleLimit},
	{core.ErrRoleManagedByOIDC, http.StatusConflict, codeRoleManagedExternally},
	{core.ErrAccountHasHistory, http.StatusConflict, codeAccountHasHistory},
	{core.ErrNoLocalPassword, http.StatusConflict, codeNoLocalPassword},
	{core.ErrLastSignInMethod, http.StatusConflict, codeLastSignInMethod},
	{core.ErrRecentSignInRequired, http.StatusForbidden, codeRecentSignInRequired},
	{core.ErrSessionRequired, http.StatusForbidden, codeSessionRequired},
	{core.ErrAPIKeyLimit, http.StatusConflict, codeAPIKeyLimit},
	{core.ErrAccountChanged, http.StatusUnauthorized, codeUnauthorized},
}

// authorityErrorClass maps the account, role, and media sign-in rules to the
// documented wire codes.
func authorityErrorClass(err error) (int, string, bool) {
	for _, class := range authorityErrorClasses {
		if errors.Is(err, class.err) {
			return class.status, class.code, true
		}
	}
	return 0, "", false
}

// authorityFailureReason names a refused change in the audit stream with a
// finite value.
func authorityFailureReason(err error) string {
	if _, code, ok := authorityErrorClass(err); ok {
		return code
	}
	if invalid, ok := errors.AsType[*core.InvalidArgumentError](err); ok && invalid.Code == "incorrect" {
		return string(core.CredentialBadPassword)
	}
	switch {
	case errors.Is(err, core.ErrForbidden):
		return "permission_missing"
	case errors.Is(err, core.ErrNotFound):
		return "not_found"
	case errors.Is(err, core.ErrAlreadyExists):
		return "already_exists"
	case errors.Is(err, core.ErrInvalidArgument):
		return "invalid_input"
	case errors.Is(err, errRateLimited):
		return "rate_limited"
	case errors.Is(err, core.ErrProblemAlreadyReported):
		return "already_exists"
	case errors.Is(err, core.ErrProblemReportLimit), errors.Is(err, core.ErrProblemReportFull):
		return "limit_exceeded"
	case errors.Is(err, core.ErrEmailConfirmationUnavailable), errors.Is(err, core.ErrNoEmailChannel):
		return "unavailable"
	default:
		return "internal_error"
	}
}
