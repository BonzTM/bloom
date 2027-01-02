package http

import (
	"net/http"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// DownloadersRoutes are the routes of the downloaders module. It has a switch, so the
// wiring also gives them SwitchedRoutes.
func DownloadersRoutes() []Route { return slices.Clone(downloadersRoutes) }

const downloadClientsRoute = "/api/v1/downloaders/clients"

// A route that calls a client can take longer than BLOOM_HTTP_WRITE_TIMEOUT, so it streams
// and moves its deadline. It writes no session back after that time.
var downloadersRoutes = []apiRoute{
	{method: http.MethodGet, path: downloadClientsRoute, access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListDownloadClients},
	{method: http.MethodPost, path: downloadClientsRoute, access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleCreateDownloadClient},
	{method: http.MethodPost, path: downloadClientsRoute + "/check", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleCheckDownloadClient},
	{method: http.MethodPut, path: downloadClientsRoute + "/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleUpdateDownloadClient},
	{method: http.MethodDelete, path: downloadClientsRoute + "/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteDownloadClient},
	{method: http.MethodPost, path: downloadClientsRoute + "/{id}/test", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, streaming: true, passiveSession: true, handler: (*Server).handleTestDownloadClient},
}
