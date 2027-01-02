package http

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// unnamedRoutes returns the routes whose refusal the security log could not name.
func unnamedRoutes(routes []apiRoute) []string {
	var found []string
	for _, route := range routes {
		if routeResource(&http.Request{Pattern: route.path}) == auditResourceRouteUnmatched {
			found = append(found, route.Key())
		}
	}
	return found
}

func TestTheSecurityLogNamesEveryRoute(t *testing.T) {
	t.Parallel()
	// Everybody may read the version, so nobody is refused there.
	if found := unnamedRoutes(apiRouteInventory); !slices.Equal(found, []string{"GET /api/v1/version"}) {
		t.Errorf("routeResources has no name for:\n%s", strings.Join(found, "\n"))
	}
	// The check finds one that nobody named, also when its path only begins like a known one.
	unknown := []apiRoute{{method: http.MethodPost, path: "/api/v1/nobody"}, {method: http.MethodGet, path: "/api/v1/requests-of-nobody"}}
	if found := unnamedRoutes(unknown); len(found) != len(unknown) {
		t.Errorf("of two routes without a name, the check finds %q", found)
	}
}

func TestTheLongestEntryNamesARoute(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"/api/v1/accounts/{id}/discord":                             auditResourceAccounts,
		"/api/v1/accounts/{id}/media-users/{media_server_id}":       auditResourceMediaServers,
		"/api/v1/accounts/{id}/request-quota":                       auditResourceRequestQuotas,
		"/api/v1/me/contact/email/confirm":                          auditResourceNotifications,
		"/api/v1/me/media-users":                                    auditResourceStats,
		"/api/v1/me/media-users/{media_server_id}":                  auditResourceOwnAccount,
		"/api/v1/media-servers/{id}/libraries":                      auditResourceMediaServers,
		"/api/v1/media-servers/{id}/libraries/{library_id}/genres":  auditResourceLibrary,
		"/api/v1/media-servers/{id}/items/{item_id}/children":       auditResourceLibrary,
		"/api/v1/media-servers/{id}/items/{item_id}/image":          auditResourceMediaServers,
		"/api/v1/media-servers/{id}/users":                          auditResourceMediaServers,
		"/api/v1/media-servers/{id}/users/{media_user_id}/timeline": auditResourceActivity,
		"/api/v1/metadata/providers/tmdb/key":                       auditResourceMetadataSettings,
		"/api/v1/requests/quota":                                    auditResourceRequestQuotas,
		"/api/v1/requests/{id}/a-new-route":                         auditResourceRequests,
		"":                                                          auditResourceRouteUnmatched,
		"/":                                                         auditResourceRouteUnmatched,
	} {
		if got := routeResource(&http.Request{Pattern: path}); got != want {
			t.Errorf("%q is %s, want %s", path, got, want)
		}
	}
}

// An entry without a route is a typing error, or its route is gone.
func TestEachNamedPathHasARoute(t *testing.T) {
	t.Parallel()
	for path := range routeResources {
		if !slices.ContainsFunc(apiRouteInventory, func(route apiRoute) bool {
			return route.path == path || strings.HasPrefix(route.path, path+"/")
		}) {
			t.Errorf("no route begins with %s", path)
		}
	}
}

// A call from another site is rejected before it has a route, so its name comes from the path.
func TestARejectedCallFromAnotherSiteHasTheNameOfItsRoute(t *testing.T) {
	t.Parallel()
	for _, route := range apiRouteInventory {
		path := strings.NewReplacer("{", "", "}", "").Replace(route.path)
		want := routeResource(&http.Request{Pattern: route.path})
		if got := csrfAuditResource(apiRouteInventory, path); got != want {
			t.Errorf("%s is %s from another site, want %s", route.Key(), got, want)
		}
	}
	for _, path := range []string{"", "/", "/api/v1/nobody", "/api/v1/requests/one/of-nobody", "/private/customer"} {
		if got := csrfAuditResource(apiRouteInventory, path); got != auditResourceRouteUnmatched {
			t.Errorf("%q has no route, and is %s", path, got)
		}
	}
}
