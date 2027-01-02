import type {
  KnownPermission,
  Permission,
} from "../features/auth/api/auth-schemas.js";
import { hasAnyPermission, permissions } from "../features/auth/permissions.js";
import type { IconName } from "./nav-icons.js";

// One page a navigation group leads to. Its label is the page's own heading,
// so a tab and the page it opens always carry the same name.
export type NavPage = Readonly<{
  to: string;
  label: string;
  anyOf: readonly KnownPermission[];
  // The module that the page belongs to. While it is off, no menu shows the page.
  module?: string;
}>;

// A sidebar entry. A group with more than one page shows its pages as tabs
// above whichever of them is open; the sidebar link opens the first page the
// person may see.
export type NavGroup = Readonly<{
  label: string;
  icon: IconName;
  pages: readonly NavPage[];
}>;

// Every signed-in area of the app, in sidebar order. Home and About are not
// listed: Home is the root, where discovery lives, and About is open to
// everyone.
export const NAV_GROUPS: readonly NavGroup[] = [
  {
    label: "Movies",
    icon: "film",
    pages: [
      { to: "/movies", label: "Movies", anyOf: [permissions.requestsCreate] },
    ],
  },
  {
    label: "Series",
    icon: "tv",
    pages: [
      { to: "/series", label: "Series", anyOf: [permissions.requestsCreate] },
    ],
  },
  {
    label: "Calendar",
    icon: "calendar",
    pages: [
      {
        to: "/calendar",
        label: "Calendar",
        anyOf: [permissions.requestsCreate, permissions.requestsReadOwn],
      },
    ],
  },
  {
    label: "Requests",
    icon: "inbox",
    pages: [
      {
        to: "/admin/requests",
        label: "Requests",
        anyOf: [permissions.requestsApprove],
      },
      {
        to: "/my-requests",
        label: "My requests",
        anyOf: [permissions.requestsReadOwn],
      },
      {
        to: "/followed-titles",
        label: "Followed titles",
        anyOf: [permissions.notificationsManageOwn],
      },
      {
        to: "/problem-reports",
        label: "Problem reports",
        anyOf: [permissions.requestsCreate, permissions.reportsManage],
      },
    ],
  },
  {
    label: "Find releases",
    icon: "search",
    pages: [
      {
        to: "/releases",
        label: "Find releases",
        anyOf: [permissions.releasesSearch],
        module: "indexers",
      },
    ],
  },
  {
    label: "Downloads",
    icon: "download",
    pages: [
      {
        to: "/downloads",
        label: "Downloads",
        anyOf: [permissions.downloadsManage],
        module: "downloaders",
      },
    ],
  },
  {
    label: "Playback",
    icon: "play",
    pages: [
      {
        to: "/admin/playback",
        label: "Playback",
        anyOf: [permissions.statsReadAll],
      },
      {
        to: "/admin/activity",
        label: "Activity",
        anyOf: [permissions.statsReadAll],
      },
    ],
  },
  {
    label: "Statistics",
    icon: "chart",
    pages: [
      {
        to: "/admin/statistics",
        label: "Statistics",
        anyOf: [permissions.statsReadAll],
      },
      {
        to: "/statistics",
        label: "My statistics",
        anyOf: [permissions.statsReadOwn],
      },
    ],
  },
  {
    label: "Libraries",
    icon: "library",
    pages: [
      {
        to: "/admin/libraries",
        label: "Libraries",
        anyOf: [permissions.statsReadAll],
      },
    ],
  },
  {
    label: "Users",
    icon: "users",
    pages: [
      {
        to: "/admin/people",
        label: "People",
        anyOf: [permissions.usersManage],
      },
      {
        to: "/admin/accounts",
        label: "Accounts",
        anyOf: [permissions.usersManage],
      },
      {
        to: "/admin/invites",
        label: "Invites",
        anyOf: [permissions.usersInvite],
      },
      { to: "/admin/roles", label: "Roles", anyOf: [permissions.adminRoles] },
    ],
  },
  {
    label: "Settings",
    icon: "sliders",
    pages: [
      {
        to: "/admin/media-servers",
        label: "Media servers",
        anyOf: [permissions.adminSettings],
      },
      {
        to: "/admin/download-managers",
        label: "Download managers",
        anyOf: [permissions.adminSettings],
      },
      {
        to: "/admin/request-profiles",
        label: "Request settings",
        anyOf: [permissions.adminSettings],
      },
      {
        to: "/admin/notifications",
        label: "Notifications",
        anyOf: [permissions.adminSettings],
      },
      {
        to: "/admin/alerts",
        label: "Alerts",
        anyOf: [permissions.adminSettings],
      },
      {
        to: "/admin/imports",
        label: "Imports",
        anyOf: [permissions.adminSettings],
      },
      {
        to: "/admin/indexers",
        label: "Indexers",
        anyOf: [permissions.adminSettings],
        module: "indexers",
      },
      {
        to: "/admin/download-clients",
        label: "Download clients",
        anyOf: [permissions.adminSettings],
        module: "downloaders",
      },
      {
        to: "/admin/modules",
        label: "Modules",
        anyOf: [permissions.adminSettings],
      },
      {
        to: "/admin/backup",
        label: "Backup",
        anyOf: [permissions.adminBackup],
      },
    ],
  },
];

// Home holds discovery, so its link stays current on the pages discovery
// leads to: search results, a row's full list, and the page of a title, a
// person, or a collection.
const HOME_AREA_PREFIXES = [
  "/browse/",
  "/requests/",
  "/people/",
  "/collections/",
] as const;

export function isHomeArea(pathname: string): boolean {
  const path = normalizePath(pathname);
  return (
    path === "/" ||
    path === "/search" ||
    HOME_AREA_PREFIXES.some((prefix) => path.startsWith(prefix))
  );
}

// The pages of a group the person may open, in order. Pages of a module are among
// them only while it is on.
export function visiblePages(
  group: NavGroup,
  granted: readonly Permission[],
  modulesOn: readonly string[] = [],
): readonly NavPage[] {
  return group.pages.filter(
    (page) =>
      hasAnyPermission(granted, page.anyOf) &&
      (page.module === undefined || modulesOn.includes(page.module)),
  );
}

// The router matches paths without regard to case or a trailing slash, so
// the navigation compares them the same way.
export function normalizePath(pathname: string): string {
  const lower = pathname.toLowerCase();
  const trimmed = lower.replace(/\/+$/, "");
  return trimmed === "" ? "/" : trimmed;
}

// True when the path is the page or one of the pages beneath it, such as a
// watch under Playback.
export function isWithin(pathname: string, page: NavPage): boolean {
  const path = normalizePath(pathname);
  return path === page.to || path.startsWith(`${page.to}/`);
}

// The page of the group the path belongs to, or undefined. The longest
// match wins, so /admin/statistics never claims /statistics or the reverse.
export function pageFor(
  group: NavGroup,
  pathname: string,
): NavPage | undefined {
  let found: NavPage | undefined;
  for (const page of group.pages) {
    if (isWithin(pathname, page) && page.to.length > (found?.to.length ?? 0)) {
      found = page;
    }
  }
  return found;
}

// The group the path belongs to, or undefined outside every group.
export function groupFor(pathname: string): NavGroup | undefined {
  return NAV_GROUPS.find((group) => pageFor(group, pathname) !== undefined);
}

// Where /admin leads: the first administration page the person may open,
// in sidebar order, or undefined when there is none.
export function firstAdminPage(
  granted: readonly Permission[],
): NavPage | undefined {
  for (const group of NAV_GROUPS) {
    const page = visiblePages(group, granted).find((candidate) =>
      candidate.to.startsWith("/admin/"),
    );
    if (page !== undefined) {
      return page;
    }
  }
  return undefined;
}
