package http

import (
	"net/http"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// IndexersRoutes are the routes of the indexers module. It has a switch, so the wiring
// also gives them SwitchedRoutes.
func IndexersRoutes() []Route { return slices.Clone(indexersRoutes) }

// A route that calls a site can take longer than BLOOM_HTTP_WRITE_TIMEOUT, so it streams
// and moves its deadline. It writes no session back after that time.
var indexersRoutes = []apiRoute{
	{method: http.MethodGet, path: "/api/v1/indexers/sites", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListIndexerSites},
	{method: http.MethodPost, path: "/api/v1/indexers/sites", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleCreateIndexerSite},
	{method: http.MethodPut, path: "/api/v1/indexers/sites/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleUpdateIndexerSite},
	{method: http.MethodDelete, path: "/api/v1/indexers/sites/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteIndexerSite},
	{method: http.MethodGet, path: "/api/v1/indexers/sites/{id}/form", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetStoredSiteForm},
	{method: http.MethodPut, path: "/api/v1/indexers/sites/{id}/enabled", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSwitchIndexerSite},
	{method: http.MethodPost, path: "/api/v1/indexers/sites/{id}/definition/retry", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleTryUpdateAgain},
	{method: http.MethodPost, path: "/api/v1/indexers/sites/{id}/test", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleTestIndexerSite},
	{method: http.MethodGet, path: "/api/v1/indexers/definitions", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetDefinitions},
	{method: http.MethodGet, path: "/api/v1/indexers/definitions/sites", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListAvailableSites},
	{method: http.MethodGet, path: "/api/v1/indexers/definitions/sites/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetSiteForm},
	{method: http.MethodPut, path: "/api/v1/indexers/definitions/source", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetDefinitionSource},
	{method: http.MethodPost, path: "/api/v1/indexers/definitions/before", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleUseDefinitionsBefore},
	{method: http.MethodPost, path: "/api/v1/indexers/definitions/retry", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleRetryDefinitions},
	{method: http.MethodPut, path: "/api/v1/indexers/definitions/set", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleUploadDefinitions},
	{method: http.MethodGet, path: indexerHelperRoute, access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetIndexerHelper},
	{method: http.MethodPut, path: indexerHelperRoute, access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleSaveIndexerHelper},
	{method: http.MethodDelete, path: indexerHelperRoute, access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleRemoveIndexerHelper},
	{method: http.MethodPost, path: "/api/v1/indexers/searches", access: routePermission, permission: core.PermissionReleasesSearch, authRequired: true, handler: (*Server).handleStartReleaseSearch},
	{method: http.MethodGet, path: "/api/v1/indexers/searches/{id}", access: routePermission, permission: core.PermissionReleasesSearch, authRequired: true, handler: (*Server).handleGetReleaseSearch},
	{method: http.MethodGet, path: "/api/v1/indexers/searches/{id}/results", access: routePermission, permission: core.PermissionReleasesSearch, authRequired: true, handler: (*Server).handleListReleases},
	{method: http.MethodPost, path: "/api/v1/indexers/releases/{id}/file", access: routePermission, permission: core.PermissionReleasesSearch, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleSaveRelease},
}
