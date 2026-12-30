package http

import (
	"net/http"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

func (h *authorityHarness) createRole(cookie *http.Cookie, name string, permissions ...core.Permission) roleResponse {
	h.t.Helper()
	recorder := h.call(http.MethodPost, "/api/v1/roles", roleRequest{Name: name, Permissions: permissions}, cookie)
	return decodeBody[roleResponse](h.t, h.want(recorder, http.StatusCreated, ""))
}

func TestRoleEditsApplyToLiveSessions(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	role := h.createRole(owner, "Viewers", core.PermissionStatsReadOwn)
	h.addAccount("mia", "Viewers")
	mia := h.login("mia")
	h.want(h.call(http.MethodGet, "/api/v1/roles", nil, mia), http.StatusForbidden, codeForbidden)

	h.want(h.call(http.MethodPut, "/api/v1/roles/"+role.ID, roleRequest{
		Name: "Role admins", Permissions: []core.Permission{core.PermissionAdminRoles},
	}, owner), http.StatusOK, "")
	h.want(h.call(http.MethodGet, "/api/v1/roles", nil, mia), http.StatusOK, "")

	h.want(h.call(http.MethodDelete, "/api/v1/roles/"+role.ID, nil, owner), http.StatusNoContent, "")
	h.want(h.call(http.MethodGet, "/api/v1/roles", nil, mia), http.StatusForbidden, codeForbidden)
	actions := make([]string, 0, 3)
	for _, event := range h.audit.snapshot() {
		if event.Resource == "role:"+role.ID && event.Result == telemetry.AuditSuccess {
			actions = append(actions, event.Action+" "+event.Role)
		}
	}
	if want := []string{"role.create Viewers", "role.update Role admins", "role.delete Role admins"}; !slices.Equal(actions, want) {
		t.Fatalf("role audit = %v, want %v", actions, want)
	}
}

func TestRoleRefusalsHaveDistinctCodes(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.createRole(owner, "Role admins", core.PermissionAdminRoles)
	h.addAccount("limited", "Role admins")
	h.addAccount("member", "member")
	limited, member := h.login("limited"), h.login("member")
	builtIn := "/api/v1/roles/" + authorityOwnerRole
	valid := roleRequest{Name: "New", Permissions: []core.Permission{core.PermissionUsersManage}}

	h.want(h.call(http.MethodPost, "/api/v1/roles", valid, member), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodPost, "/api/v1/roles", valid, limited), http.StatusForbidden, codePermissionNotHeld)
	h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{Name: "OWNER"}, owner), http.StatusConflict, codeAlreadyExists)
	h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{Name: " "}, owner), http.StatusUnprocessableEntity, codeValidationFailed)
	h.want(h.call(http.MethodPut, builtIn, valid, owner), http.StatusConflict, codeRoleBuiltIn)
	h.want(h.call(http.MethodDelete, builtIn, nil, owner), http.StatusConflict, codeRoleBuiltIn)
	h.want(h.call(http.MethodDelete, "/api/v1/roles/bad", nil, owner), http.StatusUnprocessableEntity, codeValidationFailed)
	h.want(h.call(http.MethodDelete, "/api/v1/roles/"+authorityServerID, nil, owner), http.StatusNotFound, codeNotFound)

	used := h.createRole(owner, "Newcomers", core.PermissionRequestsCreate)
	h.enableMediaSignIn(owner, used.ID)
	h.want(h.call(http.MethodDelete, "/api/v1/roles/"+used.ID, nil, owner), http.StatusConflict, codeRoleInUse)
}
