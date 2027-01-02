package http

import (
	"net/http"
	"slices"
	"strings"
)

// routeResources says which part of Bloom a route is about, for the security log. An entry
// names its path and every path below it, and a longer entry wins. So a new route of a part
// that is here needs no entry.
var routeResources = map[string]string{
	"/api/v1/auth/login":                    auditResourceAuthLogin,
	"/api/v1/auth/media-servers/{id}/login": auditResourceAuthMediaLogin,
	"/api/v1/auth/logout":                   auditResourceAuthLogout,
	"/api/v1/auth/me":                       auditResourceAuthMe,
	"/api/v1/auth/permissions":              auditResourceAuthPermissions,
	"/api/v1/auth/providers":                auditResourceAuthProviders,
	"/api/v1/auth/oidc/start":               auditResourceAuthOIDCStart,
	"/api/v1/auth/oidc/callback":            auditResourceAuthOIDCCallback,

	"/api/v1/roles":                       auditResourceRoles,
	"/api/v1/roles/{id}/request-quota":    auditResourceRequestQuotas,
	"/api/v1/accounts":                    auditResourceAccounts,
	"/api/v1/accounts/{id}/media-users":   auditResourceMediaServers,
	"/api/v1/accounts/{id}/request-quota": auditResourceRequestQuotas,

	"/api/v1/me":                               auditResourceOwnAccount,
	"/api/v1/me/contact":                       auditResourceNotifications,
	"/api/v1/me/followed-titles":               auditResourceNotifications,
	"/api/v1/me/notification-preferences":      auditResourceNotifications,
	"/api/v1/me/signup-help":                   auditResourceMediaServers,
	"/api/v1/me/media-users":                   auditResourceStats, // The list is for the own statistics.
	"/api/v1/me/media-users/{media_server_id}": auditResourceOwnAccount,

	"/api/v1/media-servers":                                     auditResourceMediaServers,
	"/api/v1/media-servers/{id}/catalog":                        auditResourceLibrary,
	"/api/v1/media-servers/{id}/libraries/catalog":              auditResourceLibrary,
	"/api/v1/media-servers/{id}/libraries/{library_id}":         auditResourceLibrary,
	"/api/v1/media-servers/{id}/items/{item_id}":                auditResourceLibrary,
	"/api/v1/media-servers/{id}/items/{item_id}/image":          auditResourceMediaServers,
	"/api/v1/media-servers/{id}/exclusions":                     auditResourceExclusions,
	"/api/v1/media-servers/{id}/users/{media_user_id}/timeline": auditResourceActivity,
	"/api/v1/library":                                           auditResourceLibrary,

	"/api/v1/activity":         auditResourceActivity,
	"/api/v1/exports/activity": auditResourceActivity,
	"/api/v1/exports/watches":  auditResourceWatchExports,
	"/api/v1/imports":          auditResourceImports,
	"/api/v1/playback":         auditResourcePlayback,
	"/api/v1/stats":            auditResourceStats,

	"/api/v1/invites":               auditResourceInvites,
	"/api/v1/invite/{code}":         auditResourceInvitePublic,
	"/api/v1/people":                auditResourcePeople,
	"/api/v1/password-reset/{code}": auditResourcePeople,

	"/api/v1/metadata":           auditResourceMetadata,
	"/api/v1/metadata/providers": auditResourceMetadataSettings,
	"/api/v1/download-managers":  auditResourceDownloadManagers,
	"/api/v1/request-profiles":   auditResourceRequestProfiles,
	"/api/v1/requests":           auditResourceRequests,
	"/api/v1/requests/quota":     auditResourceRequestQuotas,
	"/api/v1/problem-reports":    auditResourceRequests,
	"/api/v1/titles":             auditResourceRequests,

	"/api/v1/indexers/sites":       auditResourceIndexerSites,
	"/api/v1/indexers/definitions": auditResourceDefinitions,
	"/api/v1/indexers/searches":    auditResourceReleaseSearches,
	"/api/v1/indexers/releases":    auditResourceReleaseSearches,
	indexerHelperRoute:             auditResourceIndexerHelper,
	downloadClientsRoute:           auditResourceDownloadClients,
	downloadTargetsRoute:           auditResourceDownloads,
	downloadsRoute:                 auditResourceDownloads,
	blockedReleasesRoute:           auditResourceDownloads,

	"/api/v1/notification-channels": auditResourceNotifications,
	"/api/v1/alerts":                auditResourceAlerts,
	"/api/v1/backup":                auditResourceBackup,
	"/api/v1/calendar":              auditResourceCalendar,
	"/api/v1/connections":           auditResourceConnections,
	"/api/v1/modules":               auditResourceModules,
}

// csrfAuditResource names a call from another site, which is rejected before it has a route. As
// in the router, a path that is written out wins over one with a placeholder.
func csrfAuditResource(routes []apiRoute, path string) string {
	pattern := path
	if !slices.ContainsFunc(routes, func(route apiRoute) bool { return route.path == path }) {
		pattern = inventoryPattern(routes, path)
	}
	return routeResource(&http.Request{Pattern: pattern})
}

// routeResource looks for the route of a request, and then for each path above it.
func routeResource(r *http.Request) string {
	for path := r.Pattern; strings.Contains(path, "/"); path = path[:strings.LastIndex(path, "/")] {
		if resource, found := routeResources[path]; found {
			return resource
		}
	}
	return auditResourceRouteUnmatched
}
