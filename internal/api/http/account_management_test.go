package http

import (
	"net/http"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

func accountPath(account core.Account) string { return "/api/v1/accounts/" + account.ID }

func ownerRolePath(account core.Account) string {
	return accountPath(account) + "/roles/" + authorityOwnerRole
}

func TestDisablingAnAccountEndsItsLiveSession(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	mia := h.addAccount("mia", "member")
	owner, session := h.login("owner"), h.login("mia")
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, session), http.StatusOK, "")

	disabled := decodeBody[adminAccountResponse](t, h.want(
		h.call(http.MethodPatch, accountPath(mia), map[string]any{"disabled": true}, owner), http.StatusOK, ""))
	if !disabled.Disabled {
		t.Fatalf("account = %+v", disabled)
	}
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, session), http.StatusUnauthorized, codeUnauthorized)
	h.want(h.call(http.MethodPost, "/api/v1/auth/login", loginRequest{Username: "mia", Password: authorityPassword}, nil),
		http.StatusUnauthorized, codeLoginRejected)

	h.want(h.call(http.MethodPatch, accountPath(mia), map[string]any{"disabled": false}, owner), http.StatusOK, "")
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, session), http.StatusUnauthorized, codeUnauthorized)
	h.login("mia")
	h.findAudit("account.disable")
	h.findAudit("account.enable")
}

func TestRoleAssignmentAppliesToLiveSessions(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	mia := h.addAccount("mia", "member")
	owner, session := h.login("owner"), h.login("mia")
	h.want(h.call(http.MethodPut, ownerRolePath(mia), nil, owner), http.StatusNoContent, "")
	h.want(h.call(http.MethodGet, "/api/v1/accounts", nil, session), http.StatusOK, "")
	h.want(h.call(http.MethodDelete, ownerRolePath(mia), nil, owner), http.StatusNoContent, "")
	h.want(h.call(http.MethodGet, "/api/v1/accounts", nil, session), http.StatusForbidden, codeForbidden)
	if event := h.findAudit(telemetry.AuditActionRoleRemove); event.Role != "owner" || event.Resource != "account:"+mia.ID {
		t.Fatalf("role removal audit = %+v", event)
	}
}

func TestAccountManagementRefusals(t *testing.T) {
	h := newAuthorityHarness(t)
	first := h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.createRole(owner, "Managers", core.PermissionUsersManage, core.PermissionAdminRoles, core.PermissionAdminSettings)
	manager := h.addAccount("manager", "Managers")
	limited := h.login("manager")

	h.want(h.call(http.MethodPatch, accountPath(first), map[string]any{"disabled": true}, limited), http.StatusForbidden, codePermissionNotHeld)
	h.want(h.call(http.MethodDelete, accountPath(first), nil, limited), http.StatusForbidden, codePermissionNotHeld)
	h.want(h.call(http.MethodPut, ownerRolePath(manager), nil, limited), http.StatusForbidden, codePermissionNotHeld)
	h.want(h.call(http.MethodPut, accountPath(first)+"/media-users/"+authorityServerID,
		setAccountMediaUserRequest{MediaUserID: "attacker"}, limited), http.StatusForbidden, codePermissionNotHeld)
	h.want(h.call(http.MethodDelete, accountPath(manager), nil, limited), http.StatusConflict, codeOwnAccount)
	h.want(h.call(http.MethodPatch, accountPath(first), map[string]any{"disabled": true}, owner), http.StatusConflict, codeOwnAccount)
	h.want(h.call(http.MethodPatch, accountPath(first), map[string]any{}, owner), http.StatusUnprocessableEntity, codeValidationFailed)
	h.want(h.call(http.MethodDelete, accountPath(manager), nil, owner), http.StatusNoContent, "")
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, limited), http.StatusUnauthorized, codeUnauthorized)
	h.want(h.call(http.MethodDelete, ownerRolePath(first), nil, owner), http.StatusConflict, codeLastRoleAdministrator)
	h.want(h.call(http.MethodDelete, accountPath(manager), nil, owner), http.StatusNotFound, codeNotFound)
}

func TestCreateLocalAccount(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	input := createAccountRequest{Username: "Mia", Password: authorityPassword, RoleIDs: []string{authorityMember}}
	created := decodeBody[adminAccountResponse](t, h.want(h.call(http.MethodPost, "/api/v1/accounts", input, owner), http.StatusCreated, ""))
	if created.Username != "mia" || len(created.Roles) != 1 || created.Roles[0].ID != authorityMember ||
		!slices.Equal(created.SignInMethods, []core.AccountSignInMethod{core.AccountSignInLocal}) {
		t.Fatalf("created account = %+v", created)
	}
	h.login("mia")
	h.want(h.call(http.MethodPost, "/api/v1/accounts", input, owner), http.StatusConflict, codeAlreadyExists)
	for _, invalid := range []createAccountRequest{
		{Username: "x", Password: authorityPassword},
		{Username: "noah", Password: "short"},
		{Username: "noah", Password: authorityPassword, RoleIDs: []string{"bad"}},
	} {
		h.want(h.call(http.MethodPost, "/api/v1/accounts", invalid, owner), http.StatusUnprocessableEntity, codeValidationFailed)
	}
	h.findAudit("account.create")
	h.assertNoSecrets(authorityPassword)
}

// Nothing changes for an account that is enabled already, so nobody is signed out.
func TestEnablingAnEnabledAccountKeepsItsSessions(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	member := h.addAccount("member", "member")
	owner, session := h.login("owner"), h.login("member")
	change := func(disabled bool) {
		h.want(h.call(http.MethodPatch, "/api/v1/accounts/"+member.ID, map[string]bool{"disabled": disabled}, owner), http.StatusOK, "")
	}
	change(false)
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, session), http.StatusOK, "")
	change(true)
	change(false)
	h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, session), http.StatusUnauthorized, codeUnauthorized)
}
