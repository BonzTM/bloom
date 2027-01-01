package http

import (
	"net/http"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// StatisticsRoutes are the routes of playback, history, statistics, and the synced
// library, with exclusions, exports, and imports.
func StatisticsRoutes() []Route { return slices.Clone(statisticsRoutes) }

var statisticsRoutes = []apiRoute{
	{method: http.MethodPost, path: "/api/v1/media-servers/{id}/catalog/sync", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCatalogSync},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/catalog", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogLibraries},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/items", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogItems},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/items/{item_id}", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogItem},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/items/{item_id}/children", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogChildren},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/items/{item_id}/history", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogHistory},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/recent", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogRecent},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/genres", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogGenres},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/stale", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogStale},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/growth", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogGrowth},
	{method: http.MethodGet, path: "/api/v1/playback/now", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handlePlaybackNow},
	{method: http.MethodGet, path: "/api/v1/playback/history", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handlePlaybackHistory},
	{method: http.MethodGet, path: "/api/v1/playback/watches/{id}", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handlePlaybackWatch},
	{method: http.MethodGet, path: "/api/v1/playback/watches/{id}/positions", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handlePlaybackPositions},
	{method: http.MethodPost, path: "/api/v1/playback/watches/delete", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteWatches},
	{method: http.MethodPost, path: "/api/v1/playback/watches/{id}/stop", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleStopWatch},
	{method: http.MethodPost, path: "/api/v1/playback/watches/{id}/message", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleMessageWatch},
	{method: http.MethodGet, path: "/api/v1/activity", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleActivity},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/users/{media_user_id}/timeline", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleTimeline},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/exclusions", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetExclusions},
	{method: http.MethodPut, path: "/api/v1/media-servers/{id}/exclusions", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handlePutExclusions},
	{method: http.MethodGet, path: "/api/v1/exports/activity", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, streaming: true, handler: (*Server).handleExportActivity},
	{method: http.MethodGet, path: "/api/v1/exports/watches", access: routePermission, permission: core.PermissionAdminSettings, alsoPermission: core.PermissionStatsReadAll, authRequired: true, streaming: true, handler: (*Server).handleExportWatches},
	{method: http.MethodPost, path: "/api/v1/imports", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCreateImport},
	{method: http.MethodGet, path: "/api/v1/imports", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListImports},
	{method: http.MethodGet, path: "/api/v1/imports/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetImport},
	{method: http.MethodPost, path: "/api/v1/imports/{id}/cancel", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCancelImport},
	{method: http.MethodGet, path: "/api/v1/stats/overview", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleStatsOverview},
	{method: http.MethodGet, path: "/api/v1/stats/daily", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleStatsDaily},
	{method: http.MethodGet, path: "/api/v1/stats/concurrency", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleStatsConcurrency},
	{method: http.MethodGet, path: "/api/v1/stats/patterns", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleStatsPatterns},
	{method: http.MethodGet, path: "/api/v1/stats/titles", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleStatsTitles},
	{method: http.MethodGet, path: "/api/v1/stats/users", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleStatsUsers},
	{method: http.MethodGet, path: "/api/v1/stats/libraries", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleStatsLibraries},
	{method: http.MethodGet, path: "/api/v1/stats/users/{media_server_id}/{media_user_id}", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleStatsUser},
	{method: http.MethodGet, path: "/api/v1/stats/me", access: routePermission, permission: core.PermissionStatsReadOwn, authRequired: true, handler: (*Server).handleStatsMe},
	{method: http.MethodGet, path: "/api/v1/library/recently-added", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleRecentlyAdded},
}
