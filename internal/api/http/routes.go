package http

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/BonzTM/bloom/internal/core"
)

type routeAccess uint8

const (
	routePublic routeAccess = iota + 1
	routeAuthenticated
	routePermission
)

type apiHandler func(*Server, http.ResponseWriter, *http.Request)

type apiRoute struct {
	method, path   string
	access         routeAccess
	permission     core.Permission
	anyPermissions []core.Permission
	// alsoPermission is required in addition to permission.
	alsoPermission  core.Permission
	sessions        bool
	authRequired    bool
	snapshot        bool
	oidc            bool
	optionalAccount bool
	streaming       bool
	// passiveSession loads the session without extending its idle expiry, so
	// the request never writes the session back.
	passiveSession bool
	handler        apiHandler
}

// Route is one API route with its access rule. Its fields are private, so only
// this package can define one, and New refuses one without a valid access rule.
type Route = apiRoute

// Key names the route by what makes it unique: the method and the path.
func (r apiRoute) Key() string { return r.method + " " + r.path }

// String gives the whole rule of the route. The checked-in route table has one
// such line for each route.
func (r apiRoute) String() string {
	access := map[routeAccess]string{
		routePublic: "public", routeAuthenticated: "authenticated", routePermission: "permission",
	}[r.access]
	parts := []string{
		r.Key(), "access=" + access, "permission=" + string(r.permission),
		"also=" + string(r.alsoPermission), fmt.Sprintf("any=%v", r.anyPermissions),
	}
	for _, flag := range []struct {
		name string
		set  bool
	}{
		{"sessions", r.sessions},
		{"authRequired", r.authRequired},
		{"snapshot", r.snapshot},
		{"oidc", r.oidc},
		{"optionalAccount", r.optionalAccount},
		{"streaming", r.streaming},
		{"passiveSession", r.passiveSession},
	} {
		if flag.set {
			parts = append(parts, flag.name)
		}
	}
	return strings.Join(parts, " ")
}

// Routes lists every API route.
func Routes() []Route { return slices.Clone(apiRouteInventory) }

var apiRouteInventory = []apiRoute{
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
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/items/{item_id}/image", access: routePermission, anyPermissions: []core.Permission{core.PermissionStatsReadAll, core.PermissionStatsReadOwn, core.PermissionRequestsReadOwn, core.PermissionRequestsCreate}, authRequired: true, passiveSession: true, handler: (*Server).handleItemImage},
	{method: http.MethodPost, path: "/api/v1/media-servers/{id}/catalog/sync", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCatalogSync},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/catalog", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogLibraries},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/items", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogItems},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/items/{item_id}", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogItem},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/items/{item_id}/children", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogChildren},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/items/{item_id}/history", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogHistory},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/recent", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogRecent},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/genres", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogGenres},
	{method: http.MethodGet, path: "/api/v1/media-servers/{id}/libraries/{library_id}/stale", access: routePermission, permission: core.PermissionStatsReadAll, authRequired: true, handler: (*Server).handleCatalogStale},
	{method: http.MethodDelete, path: "/api/v1/media-servers/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteMediaServer},
	{method: http.MethodPost, path: "/api/v1/download-managers", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCreateDownloadManager},
	{method: http.MethodGet, path: "/api/v1/download-managers", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListDownloadManagers},
	{method: http.MethodDelete, path: "/api/v1/download-managers/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteDownloadManager},
	{method: http.MethodGet, path: "/api/v1/download-managers/{id}/options", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDownloadManagerOptions},
	{method: http.MethodPost, path: "/api/v1/notification-channels", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleCreateNotificationChannel},
	{method: http.MethodGet, path: "/api/v1/notification-channels", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListNotificationChannels},
	{method: http.MethodGet, path: "/api/v1/notification-channels/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleGetNotificationChannel},
	{method: http.MethodPut, path: "/api/v1/notification-channels/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleUpdateNotificationChannel},
	{method: http.MethodDelete, path: "/api/v1/notification-channels/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteNotificationChannel},
	{method: http.MethodPost, path: "/api/v1/notification-channels/{id}/test", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleTestNotificationChannel},
	{method: http.MethodGet, path: "/api/v1/notification-channels/{id}/deliveries", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListNotificationDeliveries},
	{method: http.MethodGet, path: "/api/v1/me/notification-preferences", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleGetNotificationPreferences},
	{method: http.MethodPut, path: "/api/v1/me/notification-preferences", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleUpdateNotificationPreferences},
	{method: http.MethodGet, path: "/api/v1/me/contact", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleGetOwnContact},
	{method: http.MethodPut, path: "/api/v1/me/contact/email", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleEnterOwnEmail},
	{method: http.MethodDelete, path: "/api/v1/me/contact/email", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleRemoveOwnEmail},
	{method: http.MethodPost, path: "/api/v1/me/contact/email/confirm", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleConfirmOwnEmail},
	{method: http.MethodDelete, path: "/api/v1/me/contact/discord", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleRemoveOwnDiscordID},
	{method: http.MethodPut, path: "/api/v1/me/contact/problem-mentions", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleSetOwnProblemMentions},
	{method: http.MethodGet, path: "/api/v1/accounts/{id}/discord", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleGetAccountDiscordID},
	{method: http.MethodPut, path: "/api/v1/accounts/{id}/discord", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleSetAccountDiscordID},
	{method: http.MethodDelete, path: "/api/v1/accounts/{id}/discord", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleRemoveAccountDiscordID},
	{method: http.MethodPost, path: "/api/v1/invites", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleCreateInvite},
	{method: http.MethodGet, path: "/api/v1/invites", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleListInvites},
	{method: http.MethodGet, path: "/api/v1/invites/servers", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleListInviteServers},
	{method: http.MethodGet, path: "/api/v1/invites/servers/{media_server_id}/libraries", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleListInviteLibraries},
	{method: http.MethodGet, path: "/api/v1/invites/provisioning-failures", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleListProvisioningFailures},
	{method: http.MethodDelete, path: "/api/v1/invites/provisioning-failures/{id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDismissProvisioningFailure},
	{method: http.MethodGet, path: "/api/v1/invites/{id}", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleGetInvite},
	{method: http.MethodDelete, path: "/api/v1/invites/{id}", access: routePermission, permission: core.PermissionUsersInvite, authRequired: true, handler: (*Server).handleRevokeInvite},
	{method: http.MethodGet, path: "/api/v1/invite/{code}", access: routePublic, handler: (*Server).handlePreviewInvite},
	{method: http.MethodPost, path: "/api/v1/invite/{code}/accept", access: routePublic, sessions: true, authRequired: true, optionalAccount: true, handler: (*Server).handleAcceptInvite},
	{method: http.MethodGet, path: "/api/v1/people/servers", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleListPeopleServers},
	{method: http.MethodGet, path: "/api/v1/people/servers/{media_server_id}/libraries", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleListPeopleLibraries},
	{method: http.MethodGet, path: "/api/v1/people/servers/{media_server_id}/users", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleListPeople},
	{method: http.MethodPatch, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleUpdatePerson},
	{method: http.MethodDelete, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleDeletePerson},
	{method: http.MethodPut, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}/expiry", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleSetPersonExpiry},
	{method: http.MethodDelete, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}/expiry", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleClearPersonExpiry},
	{method: http.MethodPost, path: "/api/v1/people/servers/{media_server_id}/users/{media_user_id}/password-reset", access: routePermission, permission: core.PermissionUsersManage, authRequired: true, handler: (*Server).handleCreatePasswordReset},
	{method: http.MethodGet, path: "/api/v1/password-reset/{code}", access: routePublic, handler: (*Server).handlePreviewPasswordReset},
	{method: http.MethodPost, path: "/api/v1/password-reset/{code}", access: routePublic, handler: (*Server).handleRedeemPasswordReset},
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
	{method: http.MethodGet, path: "/api/v1/me/media-users", access: routePermission, permission: core.PermissionStatsReadOwn, authRequired: true, handler: (*Server).handleMyMediaUsers},
	{method: http.MethodGet, path: "/api/v1/accounts/{id}/media-users", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleAccountMediaUsers},
	{method: http.MethodPut, path: "/api/v1/accounts/{id}/media-users/{media_server_id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetAccountMediaUser},
	{method: http.MethodDelete, path: "/api/v1/accounts/{id}/media-users/{media_server_id}", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteAccountMediaUser},
	{method: http.MethodGet, path: "/api/v1/library/recently-added", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleRecentlyAdded},
	{method: http.MethodGet, path: "/api/v1/metadata/search", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSearch},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/trending", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataTrending},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies/popular", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMoviesPopular},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series/popular", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeriesPopular},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies/upcoming", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMoviesUpcoming},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series/upcoming", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeriesUpcoming},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies/genres/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMoviesGenre},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series/genres/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeriesGenre},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies/studios/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMoviesStudio},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series/networks/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeriesNetwork},
	{method: http.MethodGet, path: "/api/v1/metadata/genres", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataGenres},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataBrowseMovies},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataBrowseSeries},
	{method: http.MethodGet, path: "/api/v1/metadata/watch-regions", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataWatchRegions},
	{method: http.MethodGet, path: "/api/v1/metadata/watch-providers", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataWatchProviders},
	{method: http.MethodGet, path: "/api/v1/metadata/studios/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataStudio},
	{method: http.MethodGet, path: "/api/v1/metadata/networks/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataNetwork},
	{method: http.MethodGet, path: "/api/v1/metadata/keywords/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataKeyword},
	{method: http.MethodGet, path: "/api/v1/metadata/people/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataPerson},
	{method: http.MethodGet, path: "/api/v1/metadata/collections/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataCollection},
	{method: http.MethodGet, path: "/api/v1/metadata/movies/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMovie},
	{method: http.MethodGet, path: "/api/v1/metadata/series/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeries},
	{method: http.MethodGet, path: "/api/v1/metadata/movies/{id}/ratings", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMovieRatings},
	{method: http.MethodGet, path: "/api/v1/metadata/series/{id}/ratings", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleSeriesRatings},
	{method: http.MethodPost, path: "/api/v1/titles/{provider}/{provider_id}/subscription", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleSubscribeTitle},
	{method: http.MethodDelete, path: "/api/v1/titles/{provider}/{provider_id}/subscription", access: routePermission, permission: core.PermissionNotificationsManageOwn, authRequired: true, handler: (*Server).handleUnsubscribeTitle},
	{method: http.MethodGet, path: "/api/v1/metadata/providers/tmdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleMetadataKeyPresence},
	{method: http.MethodPut, path: "/api/v1/metadata/providers/tmdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetMetadataKey},
	{method: http.MethodDelete, path: "/api/v1/metadata/providers/tmdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteMetadataKey},
	{method: http.MethodGet, path: "/api/v1/metadata/providers/omdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleOMDbKeyPresence},
	{method: http.MethodPut, path: "/api/v1/metadata/providers/omdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleSetOMDbKey},
	{method: http.MethodDelete, path: "/api/v1/metadata/providers/omdb/key", access: routePermission, permission: core.PermissionAdminSettings, authRequired: true, handler: (*Server).handleDeleteOMDbKey},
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

func (r apiRoute) usesSessionAccount() bool {
	return r.access == routeAuthenticated || r.access == routePermission
}

func (r apiRoute) validate() (core.CatalogPermission, error) {
	if r.method == "" || r.path == "" || r.handler == nil {
		return core.CatalogPermission{}, fmt.Errorf("route %q is incomplete", r.path)
	}
	if r.access == routePermission {
		if !r.authRequired {
			return core.CatalogPermission{}, fmt.Errorf("permission route %q is not auth-enabled", r.path)
		}
		if len(r.anyPermissions) > 0 {
			if r.permission != "" || r.alsoPermission != "" {
				return core.CatalogPermission{}, fmt.Errorf("route %q mixes permission modes", r.path)
			}
			for _, item := range r.anyPermissions {
				if _, err := core.NewCatalogPermission(item); err != nil {
					return core.CatalogPermission{}, err
				}
			}
			return core.CatalogPermission{}, nil
		}
		if r.alsoPermission != "" {
			if _, err := core.NewCatalogPermission(r.alsoPermission); err != nil {
				return core.CatalogPermission{}, err
			}
		}
		return core.NewCatalogPermission(r.permission)
	}
	if r.access != routePublic && r.access != routeAuthenticated {
		return core.CatalogPermission{}, fmt.Errorf("route %q has invalid access classification", r.path)
	}
	if r.permission != "" || r.alsoPermission != "" {
		return core.CatalogPermission{}, fmt.Errorf("route %q has permission outside permission access", r.path)
	}
	if r.sessions && (r.access != routePublic || !r.authRequired) {
		return core.CatalogPermission{}, fmt.Errorf("session route %q is not public and auth-enabled", r.path)
	}
	if r.optionalAccount && !r.sessions {
		return core.CatalogPermission{}, fmt.Errorf("optional account route %q has no session", r.path)
	}
	if r.snapshot && !r.usesSessionAccount() {
		return core.CatalogPermission{}, fmt.Errorf("permission-loading route %q is not authenticated", r.path)
	}
	if r.passiveSession && !r.sessions && !r.usesSessionAccount() {
		return core.CatalogPermission{}, fmt.Errorf("passive session route %q has no session", r.path)
	}
	if r.streaming && !r.usesSessionAccount() {
		return core.CatalogPermission{}, fmt.Errorf("streaming route %q is not authenticated", r.path)
	}
	if r.access == routeAuthenticated && !r.authRequired {
		return core.CatalogPermission{}, fmt.Errorf("authenticated route %q is not auth-enabled", r.path)
	}
	return core.CatalogPermission{}, nil
}

func (s *Server) registerAPIRoutes(mux *http.ServeMux) error {
	handlers := make(map[string][]methodHandler)
	paths := make([]string, 0, len(apiRouteInventory))
	for _, route := range apiRouteInventory {
		handler, err := s.routeHandler(route)
		if err != nil {
			return err
		}
		if route.authRequired && s.loginLimiter == nil {
			continue
		}
		if (route.path == "/api/v1/accounts" || route.path == "/api/v1/accounts/{id}") && s.accountAdmin == nil {
			continue
		}
		if !s.authorityRouteAvailable(route) {
			continue
		}
		if route.oidc && (s.oidcProvider == nil || s.oidcAccounts == nil || s.oidcFlows == nil || !s.oidcConfig.Enabled) {
			continue
		}
		if strings.HasPrefix(route.path, "/api/v1/media-servers") && (s.mediaServerReader == nil || s.mediaServerManager == nil) {
			continue
		}
		if strings.Contains(route.path, "/catalog") || strings.Contains(route.path, "/libraries/{library_id}") ||
			(strings.Contains(route.path, "/items/{item_id}") && !strings.HasSuffix(route.path, "/image")) {
			if s.catalog == nil {
				continue
			}
		}
		if route.path == "/api/v1/library/recently-added" && s.recentlyAdded == nil {
			continue
		}
		if strings.HasPrefix(route.path, "/api/v1/download-managers") && (s.downloadManagerReader == nil || s.downloadManagerManager == nil) {
			continue
		}
		if strings.HasPrefix(route.path, "/api/v1/notification-channels") &&
			(s.notificationReader == nil || s.notificationManager == nil || s.notificationTester == nil) {
			continue
		}
		if (route.path == "/api/v1/me/notification-preferences" || strings.HasPrefix(route.path, "/api/v1/titles/")) &&
			s.notificationRouting == nil {
			continue
		}
		if strings.HasPrefix(route.path, "/api/v1/problem-reports") && s.problemReports == nil {
			continue
		}
		if contactRoute(route.path) && (s.contacts == nil || s.accountDiscord == nil) {
			continue
		}
		if strings.HasPrefix(route.path, "/api/v1/invite") &&
			(s.inviteReader == nil || s.inviteManager == nil) {
			continue
		}
		if (strings.HasPrefix(route.path, "/api/v1/people") || strings.HasPrefix(route.path, "/api/v1/password-reset")) && s.people == nil {
			continue
		}
		if strings.HasPrefix(route.path, "/api/v1/playback") && s.playbackReader == nil {
			continue
		}
		if route.path == "/api/v1/playback/watches/delete" && s.watchDeleter == nil {
			continue
		}
		if (strings.HasSuffix(route.path, "/stop") || strings.HasSuffix(route.path, "/message")) && s.sessionController == nil {
			continue
		}
		if strings.HasPrefix(route.path, "/api/v1/stats") && s.statsReader == nil {
			continue
		}
		if (route.path == "/api/v1/stats/me" || strings.Contains(route.path, "/media-users")) && s.accountMediaUsers == nil {
			continue
		}
		if strings.HasPrefix(route.path, "/api/v1/metadata") && (s.metadataReader == nil || s.metadataManager == nil) {
			continue
		}
		if (strings.HasSuffix(route.path, "/ratings") || strings.Contains(route.path, "/omdb/")) && s.ratings == nil {
			continue
		}
		if usesMetadataDiscovery(route.path) && s.metadataDiscovery == nil {
			continue
		}
		if (strings.HasPrefix(route.path, "/api/v1/request") || strings.Contains(route.path, "/request-quota")) && s.requestService == nil {
			continue
		}
		if _, exists := handlers[route.path]; !exists {
			paths = append(paths, route.path)
		}
		handlers[route.path] = append(handlers[route.path], methodHandler{method: route.method, handler: handler})
	}
	for _, path := range paths {
		mux.Handle(path, s.dispatchMethods(handlers[path]))
	}
	return nil
}

// metadataDiscoveryPrefixes are the metadata routes the discovery reader answers.
var metadataDiscoveryPrefixes = []string{
	"search", "discover/", "genres", "watch-regions", "watch-providers", "studios/", "networks/", "keywords/", "collections/", "people/",
}

func usesMetadataDiscovery(path string) bool {
	resource, found := strings.CutPrefix(path, "/api/v1/metadata/")
	return found && slices.ContainsFunc(metadataDiscoveryPrefixes, func(prefix string) bool {
		return strings.HasPrefix(resource, prefix)
	})
}

type methodHandler struct {
	method  string
	handler http.Handler
}

func (s *Server) dispatchMethods(handlers []methodHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed := make([]string, 0, len(handlers))
		for _, candidate := range handlers {
			allowed = append(allowed, candidate.method)
			if r.Method == candidate.method {
				candidate.handler.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		writeError(w, r, s.logger, errMethodNotAllowed)
	})
}

func (s *Server) routeHandler(route apiRoute) (http.Handler, error) {
	permission, err := route.validate()
	if err != nil {
		return nil, err
	}
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route.handler(s, w, r)
	})
	if route.access == routePermission {
		if len(route.anyPermissions) > 0 {
			handler = s.RequireAnyPermission(route.anyPermissions)(handler)
		} else {
			if route.alsoPermission != "" {
				also, alsoErr := core.NewCatalogPermission(route.alsoPermission)
				if alsoErr != nil {
					return nil, alsoErr
				}
				handler = s.RequirePermission(also)(handler)
			}
			handler = s.RequirePermission(permission)(handler)
		}
	}
	if route.access == routePermission {
		handler = s.permissionSetMiddleware(handler)
	}
	if route.snapshot {
		handler = s.authorizationSnapshotMiddleware(handler)
	}
	if route.usesSessionAccount() {
		if route.streaming {
			handler = s.streamingSessionHandler(handler, true)
		} else {
			handler = s.sessionHandler(handler, true)
		}
	} else if route.sessions {
		if route.optionalAccount {
			handler = s.optionalSessionAccountMiddleware(handler)
		}
		handler = s.sessionHandler(handler, false)
	}
	if route.passiveSession {
		handler = passiveSessionMiddleware(handler)
	}
	if boundedAuthorityRoute(route) {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/media-servers") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/download-managers") || strings.HasSuffix(route.path, "/progress") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/notification-channels") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if contactRoute(route.path) {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/invite") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/people") || strings.HasPrefix(route.path, "/api/v1/password-reset") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if carriesOneTimeCode(route.path) {
		handler = sanitizedInviteTrace(route)(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/playback") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if route.path == "/api/v1/activity" || strings.HasSuffix(route.path, "/timeline") ||
		strings.HasSuffix(route.path, "/exclusions") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/stats") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	return handler, nil
}

func contactRoute(pattern string) bool {
	return strings.HasPrefix(pattern, "/api/v1/me/contact") || pattern == "/api/v1/accounts/{id}/discord"
}

func carriesOneTimeCode(pattern string) bool {
	return pattern == "/api/v1/invite/{code}" || pattern == "/api/v1/invite/{code}/accept" ||
		pattern == "/api/v1/password-reset/{code}"
}

func sanitizedInviteTrace(route apiRoute) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, span := otel.Tracer("github.com/BonzTM/bloom/internal/api/http").Start(
				ctx, route.method+" "+route.path,
				trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(attribute.String("http.route", route.path)),
			)
			defer span.End()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
