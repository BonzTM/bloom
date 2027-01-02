package http

import (
	"net/http"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// DownloadersRoutes are the routes of the downloaders module. It has a switch, so the
// wiring also gives them SwitchedRoutes.
func DownloadersRoutes() []Route { return slices.Clone(downloadersRoutes) }

const (
	downloadClientsRoute = "/api/v1/downloaders/clients"
	downloadsRoute       = "/api/v1/downloaders/downloads"
	downloadTargetsRoute = "/api/v1/downloaders/targets"
	blockedReleasesRoute = "/api/v1/downloaders/blocked"
)

// A route that calls a client can take longer than BLOOM_HTTP_WRITE_TIMEOUT, so it streams
// and moves its deadline. It writes no session back after that time.
var downloadersRoutes = []apiRoute{
	{method: http.MethodGet, path: "/api/v1/downloaders/clients", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListDownloadClients},
	{method: http.MethodPost, path: "/api/v1/downloaders/clients", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleCreateDownloadClient},
	{method: http.MethodPost, path: "/api/v1/downloaders/clients/check", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleCheckDownloadClient},
	{method: http.MethodPut, path: "/api/v1/downloaders/clients/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleUpdateDownloadClient},
	{method: http.MethodDelete, path: "/api/v1/downloaders/clients/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteDownloadClient},
	{method: http.MethodPost, path: "/api/v1/downloaders/clients/{id}/test", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleTestDownloadClient},
	{method: http.MethodGet, path: "/api/v1/downloaders/targets", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, handler: (*Server).handleListDownloadTargets},
	{method: http.MethodGet, path: "/api/v1/downloaders/downloads", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, handler: (*Server).handleListDownloads},
	{method: http.MethodPost, path: "/api/v1/downloaders/downloads", access: routePermission, permission: core.PermissionDownloadsManage, alsoPermission: core.PermissionReleasesSearch, authRequired: true, handler: (*Server).handleSendDownload},
	{method: http.MethodGet, path: "/api/v1/downloaders/downloads/{id}", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, handler: (*Server).handleGetDownload},
	{method: http.MethodPost, path: "/api/v1/downloaders/downloads/{id}/send-again", access: routePermission, permission: core.PermissionDownloadsManage, alsoPermission: core.PermissionReleasesSearch, authRequired: true, handler: (*Server).handleSendDownloadAgain},
	{method: http.MethodPost, path: "/api/v1/downloaders/downloads/{id}/retry", access: routePermission, permission: core.PermissionDownloadsManage, alsoPermission: core.PermissionReleasesSearch, authRequired: true, handler: (*Server).handleRetryDownload},
	{method: http.MethodPost, path: "/api/v1/downloaders/downloads/{id}/give-up", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, handler: (*Server).handleGiveUpDownload},
	{method: http.MethodPost, path: "/api/v1/downloaders/downloads/{id}/handled", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, handler: (*Server).handleHandledDownload},
	{method: http.MethodGet, path: "/api/v1/downloaders/downloads/{id}/removal", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handlePlanDownloadRemoval},
	{method: http.MethodPost, path: "/api/v1/downloaders/downloads/{id}/removal", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleRemoveDownload},
	{method: http.MethodPost, path: "/api/v1/downloaders/downloads/{id}/block", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, handler: (*Server).handleBlockDownload},
	{method: http.MethodGet, path: "/api/v1/downloaders/blocked", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, handler: (*Server).handleListBlockedReleases},
	{method: http.MethodPost, path: "/api/v1/downloaders/blocked", access: routePermission, permission: core.PermissionDownloadsManage, alsoPermission: core.PermissionReleasesSearch, authRequired: true, handler: (*Server).handleBlockRelease},
	{method: http.MethodDelete, path: "/api/v1/downloaders/blocked/{id}", access: routePermission, permission: core.PermissionDownloadsManage, authRequired: true, handler: (*Server).handleUnblockRelease},
}
