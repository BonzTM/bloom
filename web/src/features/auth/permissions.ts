import type { KnownPermission, Permission } from "./api/auth-schemas.js";

// Permission names the UI gates on, typed against the contract's enum so a
// name the server no longer publishes fails the build. A name the server
// adds later never appears here, so a stale entry fails closed.
export const permissions = {
  adminSettings: "admin.settings",
  adminRoles: "admin.roles",
  adminBackup: "admin.backup",
  releasesSearch: "releases.search",
  downloadsManage: "downloads.manage",
  usersInvite: "users.invite",
  usersManage: "users.manage",
  statsReadAll: "stats.read.all",
  statsReadOwn: "stats.read.own",
  notificationsManageOwn: "notifications.manage.own",
  accountManageOwn: "account.manage.own",
  apiKeysManageOwn: "api_keys.manage.own",
  requestsApprove: "requests.approve",
  requestsCreate: "requests.create",
  requestsReadOwn: "requests.read.own",
  reportsManage: "reports.manage",
} as const satisfies Record<string, KnownPermission>;

// Whose pages can belong to a module with a switch. Only they may read which modules are on,
// as the list of the server says.
export const MODULE_READERS: readonly KnownPermission[] = [
  permissions.adminSettings,
  permissions.releasesSearch,
  permissions.downloadsManage,
];

export const ADMIN_PERMISSIONS: readonly KnownPermission[] = [
  permissions.adminSettings,
  permissions.adminRoles,
  permissions.adminBackup,
  permissions.usersInvite,
  permissions.usersManage,
  permissions.statsReadAll,
  permissions.requestsApprove,
];

export function hasPermission(
  granted: readonly Permission[],
  required: KnownPermission,
): boolean {
  return granted.includes(required);
}

export function hasAnyPermission(
  granted: readonly Permission[],
  required: readonly KnownPermission[],
): boolean {
  return required.some((permission) => hasPermission(granted, permission));
}
