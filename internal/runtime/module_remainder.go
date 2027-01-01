package runtime

import (
	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/core"
)

// remainderModule holds every area that does not describe itself yet: the
// platform, people, and statistics. Each one takes its part with it,
// and the last one removes this file.
func remainderModule(wiring serviceWiring) module {
	return module{
		name:   "remainder",
		routes: httpapi.RemainingRoutes(),
		permissions: []core.Permission{
			core.PermissionUsersRead,
			core.PermissionUsersInvite,
			core.PermissionUsersManage,
			core.PermissionStatsReadOwn,
			core.PermissionStatsReadAll,
			core.PermissionAdminSettings,
			core.PermissionAdminRoles,
			core.PermissionNotificationsManageOwn,
			core.PermissionAccountManageOwn,
		},
		workers: []worker{
			playbackWorker(wiring.playbackManager),
			{name: "notifications", run: wiring.notificationWorker.Run},
			{name: "invite reconciler", run: wiring.inviteReconciler.Run},
			{name: "access expirer", run: wiring.accessExpirer.Run},
			{name: "imports", run: wiring.importWorker.Run},
			{name: "catalog", run: wiring.catalogWorker.Run},
		},
		needs:    []capability{capabilityRequestStates, capabilityOwnedRatings},
		provides: []capability{capabilityMetadata, capabilityRatings, capabilityMediaServers},
	}
}
