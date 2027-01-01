package http

import (
	"net/http"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// PeopleRoutes are the routes of invites and of the users on the media servers,
// with the public pages for an invite and a password reset.
func PeopleRoutes() []Route { return slices.Clone(peopleModuleRoutes) }

var peopleModuleRoutes = []apiRoute{
	{method: http.MethodPost, path: "/api/v1/invites", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleCreateInvite},
	{method: http.MethodGet, path: "/api/v1/invites", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleListInvites},
	{method: http.MethodGet, path: "/api/v1/invites/servers", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleListInviteServers},
	{method: http.MethodGet, path: "/api/v1/invites/servers/{media_server_id}/libraries", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleListInviteLibraries},
	{method: http.MethodGet, path: "/api/v1/invites/provisioning-failures", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListProvisioningFailures},
	{method: http.MethodDelete, path: "/api/v1/invites/provisioning-failures/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDismissProvisioningFailure},
	{method: http.MethodGet, path: "/api/v1/invites/{id}", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleGetInvite},
	{method: http.MethodDelete, path: "/api/v1/invites/{id}", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleRevokeInvite},
	{method: http.MethodGet, path: "/api/v1/invite/{code}", access: routePublic, handler: (*Server).handlePreviewInvite},
	{method: http.MethodPost, path: "/api/v1/invite/{code}/accept", access: routePublic, sessions: true, authRequired: true, optionalAccount: true, sessionOnly: true, handler: (*Server).handleAcceptInvite},
	{method: http.MethodGet, path: "/api/v1/people/servers", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleListPeopleServers},
	{method: http.MethodGet, path: "/api/v1/people/servers/{media_server_id}/libraries", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleListPeopleLibraries},
	{method: http.MethodGet, path: "/api/v1/people/servers/{media_server_id}/users", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleListPeople},
	{method: http.MethodPatch, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleUpdatePerson},
	{method: http.MethodDelete, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, sessionOnly: true, handler: (*Server).handleDeletePerson},
	{method: http.MethodPut, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}/expiry", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, sessionOnly: true, handler: (*Server).handleSetPersonExpiry},
	{method: http.MethodDelete, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}/expiry", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, sessionOnly: true, handler: (*Server).handleClearPersonExpiry},
	{method: http.MethodPost, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}/password-reset", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, sessionOnly: true, handler: (*Server).handleCreatePasswordReset},
	{method: http.MethodGet, path: "/api/v1/password-reset/{code}", access: routePublic, handler: (*Server).handlePreviewPasswordReset},
	{method: http.MethodPost, path: "/api/v1/password-reset/{code}", access: routePublic, sessionOnly: true, handler: (*Server).handleRedeemPasswordReset},
}
