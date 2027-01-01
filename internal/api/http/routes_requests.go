package http

import (
	"net/http"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// RequestsRoutes are the routes of requests, their profiles and quotas, the
// download managers that receive them, and reports of problems with a title.
func RequestsRoutes() []Route { return slices.Clone(requestsRoutes) }

var requestsRoutes = []apiRoute{
	{method: http.MethodPost, path: "/api/v1/download-managers", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCreateDownloadManager},
	{method: http.MethodGet, path: "/api/v1/download-managers", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListDownloadManagers},
	{method: http.MethodDelete, path: "/api/v1/download-managers/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteDownloadManager},
	{method: http.MethodGet, path: "/api/v1/download-managers/{id}/options", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDownloadManagerOptions},
	{method: http.MethodPost, path: "/api/v1/request-profiles", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCreateRequestProfile},
	{method: http.MethodGet, path: "/api/v1/request-profiles", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionAdminSettings}, authRequired: true, handler: (*Server).handleListRequestProfiles},
	{method: http.MethodPut, path: "/api/v1/request-profiles/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleUpdateRequestProfile},
	{method: http.MethodDelete, path: "/api/v1/request-profiles/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteRequestProfile},
	{method: http.MethodPost, path: "/api/v1/requests", access: routePermission, permission: core.PermissionRequestsCreate, authRequired: true, handler: (*Server).handleCreateRequest},
	{method: http.MethodGet, path: "/api/v1/requests", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsReadOwn, core.PermissionRequestsApprove}, authRequired: true, handler: (*Server).handleListRequests},
	{method: http.MethodGet, path: "/api/v1/requests/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsReadOwn, core.PermissionRequestsApprove}, authRequired: true, handler: (*Server).handleGetRequest},
	{method: http.MethodGet, path: "/api/v1/requests/{id}/progress", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsReadOwn, core.PermissionRequestsApprove}, authRequired: true, handler: (*Server).handleRequestProgress},
	{method: http.MethodPost, path: "/api/v1/requests/{id}/approve", access: routePermission, permission: core.PermissionRequestsApprove, authRequired: true, handler: (*Server).handleApproveRequest},
	{method: http.MethodPost, path: "/api/v1/requests/{id}/decline", access: routePermission, permission: core.PermissionRequestsApprove, authRequired: true, handler: (*Server).handleDeclineRequest},
	{method: http.MethodPost, path: "/api/v1/requests/{id}/cancel", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsReadOwn, core.PermissionRequestsApprove}, authRequired: true, handler: (*Server).handleCancelRequest},
	{method: http.MethodPost, path: "/api/v1/requests/{id}/close", access: routePermission, permission: core.PermissionRequestsApprove, authRequired: true, handler: (*Server).handleCloseRequest},
	{method: http.MethodDelete, path: "/api/v1/requests/{id}", access: routePermission, permission: core.PermissionRequestsApprove, authRequired: true, handler: (*Server).handleDeleteRequest},
	{method: http.MethodGet, path: "/api/v1/requests/requesters", access: routePermission, permission: core.PermissionRequestsApprove, authRequired: true, handler: (*Server).handleListRequesters},
	{method: http.MethodGet, path: "/api/v1/requests/quota", access: routePermission, permission: core.PermissionRequestsCreate, authRequired: true, handler: (*Server).handleRequestAllowance},
	{method: http.MethodGet, path: "/api/v1/roles/{id}/request-quota", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleGetRoleRequestQuota},
	{method: http.MethodPut, path: "/api/v1/roles/{id}/request-quota", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleSetRoleRequestQuota},
	{method: http.MethodDelete, path: "/api/v1/roles/{id}/request-quota", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleDeleteRoleRequestQuota},
	{method: http.MethodGet, path: "/api/v1/accounts/{id}/request-quota", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetAccountRequestQuota},
	{method: http.MethodPut, path: "/api/v1/accounts/{id}/request-quota", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetAccountRequestQuota},
	{method: http.MethodDelete, path: "/api/v1/accounts/{id}/request-quota", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteAccountRequestQuota},
	{method: http.MethodPost, path: "/api/v1/problem-reports", access: routePermission, permission: core.PermissionRequestsCreate, authRequired: true, handler: (*Server).handleCreateProblemReport},
	{method: http.MethodGet, path: "/api/v1/problem-reports", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionReportsManage}, authRequired: true, handler: (*Server).handleListProblemReports},
	{method: http.MethodGet, path: "/api/v1/problem-reports/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionReportsManage}, authRequired: true, handler: (*Server).handleGetProblemReport},
	{method: http.MethodPost, path: "/api/v1/problem-reports/{id}/comments", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionReportsManage}, authRequired: true, handler: (*Server).handleCommentProblemReport},
	{method: http.MethodPost, path: "/api/v1/problem-reports/{id}/resolve", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionReportsManage}, authRequired: true, handler: (*Server).handleResolveProblemReport},
	{method: http.MethodPost, path: "/api/v1/problem-reports/{id}/reopen", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionReportsManage}, authRequired: true, handler: (*Server).handleReopenProblemReport},
}
