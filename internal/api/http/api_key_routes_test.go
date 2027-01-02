package http

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// changesWithAPIKey are the routes that change something and that a key may use. Each
// other one must be sessionOnly. Before a route joins this list, somebody decides that
// it follows the rule of ADR 0017: it ends no session, makes and removes no link to a
// media user, no way to sign in and no password, and does not change whether or how
// somebody can sign in. The access check of test/runtime looks at what each call with a
// key really changed, so it also finds a wrong decision.
var changesWithAPIKey = []string{
	"PUT /accounts/{id}/discord",
	"DELETE /accounts/{id}/discord",
	"PUT /accounts/{id}/request-quota",
	"DELETE /accounts/{id}/request-quota",
	"PUT /accounts/{id}/roles/{role_id}",
	"DELETE /accounts/{id}/roles/{role_id}",
	"POST /backup/schedule/confirm-directory",
	"POST /download-managers",
	"POST /downloaders/clients",
	"POST /downloaders/clients/check",
	"PUT /downloaders/clients/{id}",
	"DELETE /downloaders/clients/{id}",
	"POST /downloaders/clients/{id}/test",
	"POST /downloaders/downloads",
	"POST /downloaders/downloads/{id}/send-again",
	"POST /downloaders/downloads/{id}/retry",
	"POST /downloaders/downloads/{id}/block",
	"GET /downloaders/blocked",
	"POST /downloaders/blocked",
	"DELETE /downloaders/blocked/{id}",
	"POST /downloaders/downloads/{id}/give-up",
	"POST /downloaders/downloads/{id}/handled",
	"POST /downloaders/downloads/{id}/removal",
	"DELETE /download-managers/{id}",
	"POST /imports",
	"POST /imports/{id}/cancel",
	"PUT /indexers/definitions/source",
	"PUT /indexers/definitions/set",
	"POST /indexers/definitions/before",
	"POST /indexers/definitions/retry",
	"PUT /indexers/helper",
	"DELETE /indexers/helper",
	"POST /indexers/sites",
	"PUT /indexers/sites/{id}",
	"DELETE /indexers/sites/{id}",
	"PUT /indexers/sites/{id}/enabled",
	"POST /indexers/sites/{id}/definition/retry",
	"POST /indexers/sites/{id}/test",
	"POST /indexers/searches",
	"POST /indexers/releases/{id}/file",
	"POST /invites",
	"DELETE /invites/provisioning-failures/{id}",
	"DELETE /invites/{id}",
	"DELETE /me/contact/discord",
	"PUT /me/contact/email",
	"DELETE /me/contact/email",
	"POST /me/contact/email/confirm",
	"PUT /me/contact/problem-reports",
	"PUT /me/followed-titles/{provider}/{provider_id}",
	"PUT /me/notification-preferences",
	"POST /media-servers",
	"POST /media-servers/{id}/catalog/sync",
	"PUT /media-servers/{id}/exclusions",
	"POST /media-servers/{id}/probe",
	"PUT /media-servers/{id}/public-url",
	"PUT /media-servers/{id}/signup-help",
	"PUT /metadata/providers/omdb/key",
	"DELETE /metadata/providers/omdb/key",
	"PUT /metadata/providers/tmdb/key",
	"DELETE /metadata/providers/tmdb/key",
	"PUT /modules/{name}",
	"POST /notification-channels",
	"PUT /notification-channels/{id}",
	"DELETE /notification-channels/{id}",
	"POST /notification-channels/{id}/test",
	"PATCH /people/servers/{media_server_id}/users/{media_user_id}", // Not with "disabled": the handler refuses that.
	"POST /playback/watches/delete",
	"POST /playback/watches/{id}/message",
	"POST /playback/watches/{id}/stop",
	"POST /problem-reports",
	"POST /problem-reports/{id}/comments",
	"POST /problem-reports/{id}/reopen",
	"POST /problem-reports/{id}/resolve",
	"POST /request-profiles",
	"PUT /request-profiles/{id}",
	"DELETE /request-profiles/{id}",
	"POST /requests",
	"DELETE /requests/{id}",
	"POST /requests/{id}/approve",
	"POST /requests/{id}/cancel",
	"POST /requests/{id}/close",
	"POST /requests/{id}/decline",
	"POST /roles",
	"PUT /roles/{id}",
	"DELETE /roles/{id}",
	"PUT /roles/{id}/request-quota",
	"DELETE /roles/{id}/request-quota",
	"POST /titles/{provider}/{provider_id}/subscription",
	"DELETE /titles/{provider}/{provider_id}/subscription",
}

func TestOP9EachChangeSaysWhetherAKeyMayMakeIt(t *testing.T) {
	t.Parallel()
	if undecided := undecidedChanges(apiRouteInventory); len(undecided) != 0 {
		t.Errorf("decide whether an API key may use these routes, with sessionOnly or in changesWithAPIKey: %q", undecided)
	}
	for _, name := range changesWithAPIKey {
		if !slices.ContainsFunc(apiRouteInventory, func(route apiRoute) bool { return changeName(route) == name }) {
			t.Errorf("%s does not exist", name)
		}
	}
	violations := []apiRoute{
		{method: http.MethodPut, path: "/api/v1/me/passkey", access: routePermission},
		{method: http.MethodPost, path: "/api/v1/requests", access: routePermission, sessionOnly: true},
		{method: http.MethodPut, path: "/api/v1/me/passkey", access: routePermission, sessionOnly: true},
		{method: http.MethodGet, path: "/api/v1/me/passkey", access: routePermission},
		{method: http.MethodPost, path: "/api/v1/auth/passkey", access: routePublic},
	}
	if undecided := undecidedChanges(violations); len(undecided) != 3 {
		t.Errorf("the check finds %q, want the two new ones and the one with two decisions", undecided)
	}
}

func changeName(route apiRoute) string {
	return route.method + " " + strings.TrimPrefix(route.path, "/api/v1")
}

func undecidedChanges(routes []apiRoute) []string {
	var undecided []string
	for _, route := range routes {
		if route.method == http.MethodGet {
			continue
		}
		if route.sessionOnly == slices.Contains(changesWithAPIKey, changeName(route)) {
			undecided = append(undecided, changeName(route))
		}
	}
	return undecided
}

// The contract names a key only where Bloom accepts one.
func TestContractSaysWhereAnAPIKeyWorks(t *testing.T) {
	t.Parallel()
	document := loadOpenAPI(t)
	for _, route := range apiRouteInventory {
		operation := document.validator.Paths.Value(route.path).GetOperation(route.method)
		if operation.Security == nil {
			if route.usesSessionAccount() {
				t.Errorf("%s has no security in the contract", changeName(route))
			}
			continue
		}
		byKey := false
		for _, requirement := range *operation.Security {
			_, header := requirement["apiKeyHeader"]
			byKey = byKey || header
		}
		if want := (route.usesSessionAccount() || route.optionalAccount) && !route.sessionOnly; byKey != want {
			t.Errorf("%s: the contract accepts a key: %t, Bloom: %t", changeName(route), byKey, want)
		}
	}
}
