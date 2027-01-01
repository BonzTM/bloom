package http

import (
	"net/http"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// PlatformRoutes are the routes that every area relies on: sign-in, accounts and
// their links, roles, media servers, metadata keys, and notifications.
func PlatformRoutes() []Route { return slices.Clone(platformRoutes) }

var platformRoutes = []apiRoute{
	{method: http.MethodGet, path: "/api/v1/version", access: routePublic, handler: (*Server).handleVersion},
	{method: http.MethodGet, path: "/api/v1/auth/permissions", access: routePublic, handler: (*Server).handlePermissions},
	{method: http.MethodGet, path: "/api/v1/auth/providers", access: routePublic, handler: (*Server).handleAuthProviders},
	{method: http.MethodPost, path: "/api/v1/auth/oidc/start", access: routePublic, sessions: true, authRequired: true, oidc: true, handler: (*Server).handleOIDCStart},
	{method: http.MethodGet, path: "/api/v1/auth/oidc/callback", access: routePublic, sessions: true, authRequired: true, oidc: true, passiveSession: true, handler: (*Server).handleOIDCCallback},
	{method: http.MethodPost, path: "/api/v1/auth/login", access: routePublic, sessions: true, authRequired: true, handler: (*Server).handleLogin},
	{method: http.MethodPost, path: "/api/v1/auth/media-servers/{id}/login", access: routePublic, sessions: true, authRequired: true, handler: (*Server).handleMediaServerLogin},
	{method: http.MethodPost, path: "/api/v1/auth/logout", access: routeAuthenticated, authRequired: true, handler: (*Server).handleLogout},
	{method: http.MethodGet, path: "/api/v1/auth/me", access: routeAuthenticated, authRequired: true, snapshot: true, handler: (*Server).handleMe},
	{method: http.MethodGet, path: "/api/v1/roles", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleRoles},
	{method: http.MethodGet, path: "/api/v1/accounts", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleAccounts},
	{method: http.MethodGet, path: "/api/v1/accounts/{id}", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleAccount},
	{method: http.MethodPost, path: "/api/v1/media-servers", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCreateMediaServer},
	{method: http.MethodPost, path: "/api/v1/roles", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleCreateRole},
	{method: http.MethodPut, path: "/api/v1/roles/{id}", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleUpdateRole},
	{method: http.MethodDelete, path: "/api/v1/roles/{id}", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleDeleteRole},
	{method: http.MethodPut, path: "/api/v1/accounts/{id}/roles/{role_id}", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleAssignAccountRole},
	{method: http.MethodDelete, path: "/api/v1/accounts/{id}/roles/{role_id}", access: routePermission, permission: core.PermissionAdminRoles, authRequired: true, handler: (*Server).handleRemoveAccountRole},
	{method: http.MethodPost, path: "/api/v1/accounts", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleCreateAccount},
	{method: http.MethodPatch, path: "/api/v1/accounts/{id}", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleUpdateAccount},
	{method: http.MethodDelete, path: "/api/v1/accounts/{id}", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleDeleteAccount},
	{method: http.MethodGet, path: "/api/v1/me/account", access: routePermission, permission: core.PermissionAccountManageOwn, authRequired: true, handler: (*Server).handleOwnAccount},
	{method: http.MethodPut, path: "/api/v1/me/password", access: routePermission, permission: core.PermissionAccountManageOwn, authRequired: true, handler: (*Server).handleChangeOwnPassword},
	{method: http.MethodGet, path: "/api/v1/me/sessions", access: routePermission, permission: core.PermissionAccountManageOwn, authRequired: true, handler: (*Server).handleOwnSessions},
	{method: http.MethodDelete, path: "/api/v1/me/sessions", access: routePermission, permission: core.PermissionAccountManageOwn, authRequired: true, handler: (*Server).handleEndOtherSessions},
	{method: http.MethodDelete, path: "/api/v1/me/sessions/{id}", access: routePermission, permission: core.PermissionAccountManageOwn, authRequired: true, handler: (*Server).handleEndOwnSession},
	{method: http.MethodPut, path: "/api/v1/me/media-users/{media_server_id}", access: routePermission, permission: core.PermissionAccountManageOwn, authRequired: true, handler: (*Server).handleLinkOwnMediaUser},
	{method: http.MethodDelete, path: "/api/v1/me/media-users/{media_server_id}", access: routePermission, permission: core.PermissionAccountManageOwn, authRequired: true, handler: (*Server).handleUnlinkOwnMediaUser},
	{method: http.MethodGet, path: "/api/v1/media-servers", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListMediaServers},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetMediaServer},
	{method: http.MethodPut, path: "/api/v1/media-servers/{id}/public-url", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetMediaServerPublicURL},
	{method: http.MethodPost, path: "/api/v1/media-servers/{id}/probe", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleProbeMediaServer},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleMediaServerLibraries},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/users", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleMediaServerUsers},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/sign-in", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetMediaServerSignIn},
	{method: http.MethodPut, path: "/api/v1/media-servers/{id}/sign-in", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetMediaServerSignIn},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/signup-help", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetSignupHelp},
	{method: http.MethodPut, path: "/api/v1/media-servers/{id}/signup-help", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetSignupHelp},
	{method: http.MethodGet, path: "/api/v1/me/signup-help", access: routePermission, anyPermissions: everyPermission(), authRequired: true, handler: (*Server).handleOwnSignupHelp},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/items/{item_id}/image", access: routePermission, anyPermissions: []core.Permission{core.PermissionStatsReadAll, core.PermissionStatsReadOwn, core.PermissionRequestsReadOwn, core.PermissionRequestsCreate}, authRequired: true, passiveSession: true, handler: (*Server).handleItemImage},
	{method: http.MethodDelete, path: "/api/v1/media-servers/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteMediaServer},
	{method: http.MethodPost, path: "/api/v1/notification-channels", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCreateNotificationChannel},
	{method: http.MethodGet, path: "/api/v1/notification-channels", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListNotificationChannels},
	{method: http.MethodGet, path: "/api/v1/notification-channels/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetNotificationChannel},
	{method: http.MethodPut, path: "/api/v1/notification-channels/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleUpdateNotificationChannel},
	{method: http.MethodDelete, path: "/api/v1/notification-channels/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteNotificationChannel},
	{method: http.MethodPost, path: "/api/v1/notification-channels/{id}/test", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleTestNotificationChannel},
	{method: http.MethodGet, path: "/api/v1/notification-channels/{id}/deliveries", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListNotificationDeliveries},
	{method: http.MethodGet, path: "/api/v1/me/notification-preferences", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleGetNotificationPreferences},
	{method: http.MethodPut, path: "/api/v1/me/notification-preferences", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleUpdateNotificationPreferences},
	{method: http.MethodGet, path: "/api/v1/me/followed-titles", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleListFollowedTitles},
	{method: http.MethodPut, path: "/api/v1/me/followed-titles/{provider}/{provider_id}", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleChooseFollowedKinds},
	{method: http.MethodGet, path: "/api/v1/me/media-users", access: routePermission, permission: core.PermissionStatsReadOwn, authRequired: true, handler: (*Server).handleMyMediaUsers},
	{method: http.MethodGet, path: "/api/v1/accounts/{id}/media-users", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleAccountMediaUsers},
	{method: http.MethodPut, path: "/api/v1/accounts/{id}/media-users/{media_server_id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetAccountMediaUser},
	{method: http.MethodDelete, path: "/api/v1/accounts/{id}/media-users/{media_server_id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteAccountMediaUser},
	{method: http.MethodPost, path: "/api/v1/titles/{provider}/{provider_id}/subscription", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleSubscribeTitle},
	{method: http.MethodDelete, path: "/api/v1/titles/{provider}/{provider_id}/subscription", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleUnsubscribeTitle},
	{method: http.MethodGet, path: "/api/v1/metadata/providers/tmdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleMetadataKeyPresence},
	{method: http.MethodPut, path: "/api/v1/metadata/providers/tmdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetMetadataKey},
	{method: http.MethodDelete, path: "/api/v1/metadata/providers/tmdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteMetadataKey},
	{method: http.MethodGet, path: "/api/v1/metadata/providers/omdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleOMDbKeyPresence},
	{method: http.MethodPut, path: "/api/v1/metadata/providers/omdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetOMDbKey},
	{method: http.MethodDelete, path: "/api/v1/metadata/providers/omdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteOMDbKey},
}
