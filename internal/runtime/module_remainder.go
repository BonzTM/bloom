package runtime

import (
	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/core"
)

// remainderModule holds the one area that does not describe itself yet: the
// platform. It removes this file.
func remainderModule(wiring serviceWiring) module {
	return module{
		name:   "remainder",
		routes: httpapi.RemainingRoutes(),
		permissions: []core.Permission{
			core.PermissionUsersRead,
			core.PermissionUsersManage,
			core.PermissionAdminSettings,
			core.PermissionAdminRoles,
			core.PermissionNotificationsManageOwn,
			core.PermissionAccountManageOwn,
		},
		workers: []worker{
			{name: "notifications", run: wiring.notificationWorker.Run},
		},
		needs:    []capability{capabilityRequestStates, capabilityOwnedRatings},
		provides: []capability{capabilityMetadata, capabilityRatings, capabilityMediaServers, capabilityAccountGuard},
	}
}
