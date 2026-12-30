package http

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// sessionOnlyRoutes are the only routes that need a session but no permission.
// Someone without any role must still see that they are signed in and sign out.
var sessionOnlyRoutes = []string{"POST /api/v1/auth/logout", "GET /api/v1/auth/me"}

// unpermittedRoutes returns the routes that break the authorization contract:
// every state-changing or account-scoped route needs a permission.
func unpermittedRoutes(routes []apiRoute) []string {
	broken := make([]string, 0)
	for _, route := range routes {
		name := route.method + " " + route.path
		if route.access == routePermission || slices.Contains(sessionOnlyRoutes, name) {
			continue
		}
		scoped := strings.HasPrefix(route.path, "/api/v1/me/") || route.path == "/api/v1/me"
		if route.access == routeAuthenticated || scoped {
			broken = append(broken, name)
		}
	}
	return broken
}

func TestOnlySignOutAndMeNeedNoPermission(t *testing.T) {
	if broken := unpermittedRoutes(apiRouteInventory); len(broken) != 0 {
		t.Fatalf("routes without RequirePermission or RequireAnyPermission: %v", broken)
	}
	for _, name := range sessionOnlyRoutes {
		if !slices.ContainsFunc(apiRouteInventory, func(route apiRoute) bool { return route.method+" "+route.path == name }) {
			t.Errorf("%s is allowed but does not exist", name)
		}
	}
	violations := []apiRoute{
		{method: http.MethodPost, path: "/api/v1/things", access: routeAuthenticated},
		{method: http.MethodGet, path: "/api/v1/me/things", access: routeAuthenticated},
		{method: http.MethodGet, path: "/api/v1/me/things", access: routePublic},
		{method: http.MethodGet, path: "/api/v1/things", access: routePermission, permission: core.PermissionUsersRead},
	}
	if broken := unpermittedRoutes(violations); len(broken) != 3 {
		t.Fatalf("the check finds %v, want the first three", broken)
	}
}

// ownAccountCalls has one valid request for each route of a person's own account.
func ownAccountCalls() []struct {
	method, path string
	body         any
} {
	return []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v1/me/account", nil},
		{http.MethodPut, "/api/v1/me/password", changePasswordRequest{CurrentPassword: authorityPassword, NewPassword: replacementPassword}},
		{http.MethodGet, "/api/v1/me/sessions", nil},
		{http.MethodDelete, "/api/v1/me/sessions", nil},
		{http.MethodDelete, "/api/v1/me/sessions/" + strings.Repeat("a", 32), nil},
		{http.MethodPut, "/api/v1/me/media-users/" + authorityServerID, linkOwnMediaUserRequest{
			Username: "mia", Password: authorityPassword, CurrentPassword: authorityPassword,
		}},
		{http.MethodDelete, "/api/v1/me/media-users/" + authorityServerID, nil},
	}
}

func TestOwnAccountNeedsItsPermission(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{
		Name: "kiosk", Permissions: []core.Permission{core.PermissionStatsReadOwn},
	}, owner), http.StatusCreated, "")
	h.addAccount("kiosk", "kiosk")
	h.addAccount("nobody", "kiosk")
	if _, err := h.pool.ExecContext(t.Context(), "DELETE FROM account_roles WHERE account_id = (SELECT id FROM accounts WHERE username = 'nobody')"); err != nil {
		t.Fatalf("take every role away: %v", err)
	}
	for _, name := range []string{"kiosk", "nobody"} {
		cookie := h.login(name)
		for _, call := range ownAccountCalls() {
			h.want(h.call(call.method, call.path, call.body, cookie), http.StatusForbidden, codeForbidden)
		}
		h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, cookie), http.StatusOK, "")
		h.want(h.call(http.MethodPost, "/api/v1/auth/logout", nil, cookie), http.StatusNoContent, "")
	}
	h.want(h.call(http.MethodPost, "/api/v1/auth/login", loginRequest{Username: "kiosk", Password: authorityPassword}, nil), http.StatusOK, "")
}
