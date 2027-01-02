import { lazy, Suspense, type ReactNode } from "react";
import {
  createBrowserRouter,
  createMemoryRouter,
  Outlet,
  type InitialEntry,
  type RouteObject,
} from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  ADMIN_PERMISSIONS,
  permissions,
} from "../features/auth/permissions.js";
import { HomeRoute } from "../routes/home-route.js";
import { NotFoundRoute } from "../routes/not-found-route.js";
import { RequestsRedirect } from "../routes/requests-redirect.js";
import { RequirePermission } from "../routes/require-permission.js";
import { AppLayout, RouterErrorPage } from "./app-layout.js";

const LazyAboutRoute = lazy(() => import("../routes/about-route.js"));
const LazyLoginRoute = lazy(() => import("../routes/login-route.js"));
const LazyAdminRoute = lazy(() => import("../routes/admin-route.js"));
const LazyRolesRoute = lazy(() => import("../routes/roles-route.js"));
const LazyMediaServersRoute = lazy(
  () => import("../routes/media-servers-route.js"),
);
const LazyInvitesRoute = lazy(() => import("../routes/invites-route.js"));
const LazyPlaybackRoute = lazy(() => import("../routes/playback-route.js"));
const LazyWatchRoute = lazy(() => import("../routes/watch-route.js"));
const LazyStatisticsPeopleRoute = lazy(
  () => import("../routes/statistics-people-route.js"),
);
const LazyStatisticsRoute = lazy(() => import("../routes/statistics-route.js"));
const LazyMyStatsRoute = lazy(() => import("../routes/my-stats-route.js"));
const LazyMyNotificationsRoute = lazy(
  () => import("../routes/my-notifications-route.js"),
);
const LazyConfirmEmailRoute = lazy(
  () => import("../routes/confirm-email-route.js"),
);
const LazyProblemReportsRoute = lazy(
  () => import("../routes/problem-reports-route.js"),
);
const LazyProblemReportRoute = lazy(
  () => import("../routes/problem-report-route.js"),
);
const LazyUserStatsRoute = lazy(() => import("../routes/user-stats-route.js"));
const LazyActivityRoute = lazy(() => import("../routes/activity-route.js"));
const LazyExclusionsRoute = lazy(() => import("../routes/exclusions-route.js"));
const LazyMyRequestsRoute = lazy(
  () => import("../routes/my-requests-route.js"),
);
const LazyDownloadsRoute = lazy(() => import("../routes/downloads-route.js"));
const LazyReleasesRoute = lazy(() => import("../routes/releases-route.js"));
const LazyFollowedTitlesRoute = lazy(
  () => import("../routes/followed-titles-route.js"),
);
const LazyCalendarRoute = lazy(() => import("../routes/calendar-route.js"));
const LazyRequestsAdminRoute = lazy(
  () => import("../routes/requests-admin-route.js"),
);
const LazySearchRoute = lazy(() => import("../routes/search-route.js"));
const LazyBrowseRoute = lazy(() => import("../routes/browse-route.js"));
const LazyBrowseTitlesRoute = lazy(
  () => import("../routes/browse-titles-route.js"),
);
const LazyPersonRoute = lazy(() => import("../routes/person-route.js"));
const LazyCollectionRoute = lazy(() => import("../routes/collection-route.js"));
const LazyTitleRoute = lazy(() => import("../routes/title-route.js"));
const LazyTitleStepsRoute = lazy(
  () => import("../routes/title-steps-route.js"),
);
const LazyDownloadManagersRoute = lazy(
  () => import("../routes/download-managers-route.js"),
);
const LazyRequestProfilesRoute = lazy(
  () => import("../routes/request-profiles-route.js"),
);
const LazyAlertsRoute = lazy(() => import("../routes/alerts-route.js"));
const LazyNotificationChannelsRoute = lazy(
  () => import("../routes/notification-channels-route.js"),
);
const LazyIndexersRoute = lazy(() => import("../routes/indexers-route.js"));
const LazyDownloadClientsRoute = lazy(
  () => import("../routes/download-clients-route.js"),
);
const LazyModulesRoute = lazy(() => import("../routes/modules-route.js"));
const LazyBackupRoute = lazy(() => import("../routes/backup-route.js"));
const LazyImportsRoute = lazy(() => import("../routes/imports-route.js"));
const LazyLibrariesRoute = lazy(() => import("../routes/libraries-route.js"));
const LazyPeopleRoute = lazy(() => import("../routes/people-route.js"));
const LazyMediaUserRoute = lazy(() => import("../routes/media-user-route.js"));
const LazyPasswordResetRoute = lazy(
  () => import("../routes/password-reset-route.js"),
);
const LazyOwnAccountRoute = lazy(
  () => import("../routes/own-account-route.js"),
);
const LazySignInHelpRoute = lazy(
  () => import("../routes/sign-in-help-route.js"),
);
const LazyAccountsRoute = lazy(() => import("../routes/accounts-route.js"));
const LazyAccountRoute = lazy(() => import("../routes/account-route.js"));
const LazyLibraryRoute = lazy(() => import("../routes/library-route.js"));
const LazyItemRoute = lazy(() => import("../routes/item-route.js"));
const LazyInviteAcceptRoute = lazy(
  () => import("../routes/invite-accept-route.js"),
);
const LazyInviteAcceptedRoute = lazy(
  () => import("../routes/invite-accepted-route.js"),
);

type LazyPageProps = Readonly<{ loading: string; children: ReactNode }>;

function LazyPage({ loading, children }: LazyPageProps): ReactNode {
  return (
    <Suspense fallback={<AsyncStatus>{loading}</AsyncStatus>}>
      {children}
    </Suspense>
  );
}

const routes: RouteObject[] = [
  {
    path: "/",
    element: <AppLayout />,
    errorElement: <RouterErrorPage />,
    children: [
      { index: true, element: <HomeRoute /> },
      {
        path: "about",
        element: (
          <LazyPage loading="Loading about page…">
            <LazyAboutRoute />
          </LazyPage>
        ),
      },
      {
        path: "login",
        element: (
          <LazyPage loading="Loading sign-in page…">
            <LazyLoginRoute />
          </LazyPage>
        ),
      },
      {
        path: "invite/accepted",
        element: (
          <LazyPage loading="Loading…">
            <LazyInviteAcceptedRoute />
          </LazyPage>
        ),
      },
      {
        path: "reset/:code",
        element: (
          <LazyPage loading="Checking your link…">
            <LazyPasswordResetRoute />
          </LazyPage>
        ),
      },
      {
        path: "invite/:code",
        element: (
          <LazyPage loading="Loading your invite…">
            <LazyInviteAcceptRoute />
          </LazyPage>
        ),
      },
      {
        path: "account",
        element: (
          <RequirePermission>
            <LazyPage loading="Loading your account…">
              <LazyOwnAccountRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "sign-in-help",
        element: (
          <RequirePermission>
            <LazyPage loading="Loading the help…">
              <LazySignInHelpRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "notifications",
        element: (
          <RequirePermission anyOf={[permissions.notificationsManageOwn]}>
            <LazyPage loading="Loading your notifications…">
              <LazyMyNotificationsRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "problem-reports",
        element: (
          <RequirePermission
            anyOf={[permissions.requestsCreate, permissions.reportsManage]}
          >
            <LazyPage loading="Loading the reports…">
              <LazyProblemReportsRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "problem-reports/:reportId",
        element: (
          <RequirePermission
            anyOf={[permissions.requestsCreate, permissions.reportsManage]}
          >
            <LazyPage loading="Loading the report…">
              <LazyProblemReportRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "confirm-email/:code",
        element: (
          <RequirePermission anyOf={[permissions.notificationsManageOwn]}>
            <LazyPage loading="Loading…">
              <LazyConfirmEmailRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "statistics",
        element: (
          <RequirePermission anyOf={[permissions.statsReadOwn]}>
            <LazyPage loading="Loading your statistics…">
              <LazyMyStatsRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "requests",
        element: <RequestsRedirect />,
      },
      {
        path: "my-requests",
        element: (
          <RequirePermission anyOf={[permissions.requestsReadOwn]}>
            <LazyPage loading="Loading your requests…">
              <LazyMyRequestsRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        // One route for both addresses, so a search that starts keeps the page.
        path: "releases/:id?",
        element: (
          <RequirePermission anyOf={[permissions.releasesSearch]}>
            <LazyPage loading="Loading the search…">
              <LazyReleasesRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "downloads",
        element: (
          <RequirePermission anyOf={[permissions.downloadsManage]}>
            <LazyPage loading="Loading the downloads…">
              <LazyDownloadsRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "followed-titles",
        element: (
          <RequirePermission anyOf={[permissions.notificationsManageOwn]}>
            <LazyPage loading="Loading followed titles…">
              <LazyFollowedTitlesRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "calendar",
        element: (
          <RequirePermission
            anyOf={[permissions.requestsCreate, permissions.requestsReadOwn]}
          >
            <LazyPage loading="Loading the calendar…">
              <LazyCalendarRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "search",
        element: (
          <RequirePermission anyOf={[permissions.requestsCreate]}>
            <LazyPage loading="Loading search…">
              <LazySearchRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "movies",
        element: (
          <RequirePermission anyOf={[permissions.requestsCreate]}>
            <LazyPage loading="Loading titles…">
              <LazyBrowseTitlesRoute kind="movie" />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "series",
        element: (
          <RequirePermission anyOf={[permissions.requestsCreate]}>
            <LazyPage loading="Loading titles…">
              <LazyBrowseTitlesRoute kind="series" />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "browse/*",
        element: (
          <RequirePermission anyOf={[permissions.requestsCreate]}>
            <LazyPage loading="Loading titles…">
              <LazyBrowseRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "people/:id",
        element: (
          <RequirePermission anyOf={[permissions.requestsCreate]}>
            <LazyPage loading="Loading the person…">
              <LazyPersonRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "collections/:id",
        element: (
          <RequirePermission anyOf={[permissions.requestsCreate]}>
            <LazyPage loading="Loading the collection…">
              <LazyCollectionRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "requests/:kind/:id",
        element: (
          <RequirePermission anyOf={[permissions.requestsCreate]}>
            <LazyPage loading="Loading the title…">
              <LazyTitleRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "requests/:kind/:id/steps",
        element: (
          <RequirePermission
            anyOf={[permissions.requestsReadOwn, permissions.requestsApprove]}
          >
            <LazyPage loading="Loading the steps…">
              <LazyTitleStepsRoute />
            </LazyPage>
          </RequirePermission>
        ),
      },
      {
        path: "admin",
        element: (
          <RequirePermission anyOf={ADMIN_PERMISSIONS}>
            <Outlet />
          </RequirePermission>
        ),
        children: [
          {
            index: true,
            element: (
              <LazyPage loading="Loading administration…">
                <LazyAdminRoute />
              </LazyPage>
            ),
          },
          {
            path: "people",
            element: (
              <RequirePermission anyOf={[permissions.usersManage]}>
                <LazyPage loading="Loading people…">
                  <LazyPeopleRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "people/:serverId/:personId",
            element: (
              <RequirePermission anyOf={[permissions.usersManage]}>
                <LazyPage loading="Loading person…">
                  <LazyMediaUserRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "accounts",
            element: (
              <RequirePermission anyOf={[permissions.usersManage]}>
                <LazyPage loading="Loading accounts…">
                  <LazyAccountsRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "accounts/:accountId",
            element: (
              <RequirePermission anyOf={[permissions.usersManage]}>
                <LazyPage loading="Loading account…">
                  <LazyAccountRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "roles",
            element: (
              <RequirePermission anyOf={[permissions.adminRoles]}>
                <LazyPage loading="Loading roles…">
                  <LazyRolesRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "media-servers",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading media servers…">
                  <LazyMediaServersRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "invites",
            element: (
              <RequirePermission anyOf={[permissions.usersInvite]}>
                <LazyPage loading="Loading invites…">
                  <LazyInvitesRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "playback",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading playback…">
                  <LazyPlaybackRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "playback/watches/:id",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading the watch…">
                  <LazyWatchRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "statistics",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading statistics…">
                  <LazyStatisticsRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "activity",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading activity…">
                  <LazyActivityRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "media-servers/:serverId/exclusions",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading exclusions…">
                  <LazyExclusionsRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "statistics/people",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading people…">
                  <LazyStatisticsPeopleRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "statistics/users/:serverId/:userId",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading statistics…">
                  <LazyUserStatsRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "requests",
            element: (
              <RequirePermission anyOf={[permissions.requestsApprove]}>
                <LazyPage loading="Loading requests…">
                  <LazyRequestsAdminRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "indexers",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading indexers…">
                  <LazyIndexersRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "download-clients",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading download clients…">
                  <LazyDownloadClientsRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "modules",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading modules…">
                  <LazyModulesRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "download-managers",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading download managers…">
                  <LazyDownloadManagersRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "request-profiles",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading request settings…">
                  <LazyRequestProfilesRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "alerts",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading alerts…">
                  <LazyAlertsRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "notifications",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading notifications…">
                  <LazyNotificationChannelsRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "libraries",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading libraries…">
                  <LazyLibrariesRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "libraries/:serverId/:libraryId",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading the library…">
                  <LazyLibraryRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "libraries/:serverId/items/:itemId",
            element: (
              <RequirePermission anyOf={[permissions.statsReadAll]}>
                <LazyPage loading="Loading the item…">
                  <LazyItemRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "backup",
            element: (
              <RequirePermission anyOf={[permissions.adminBackup]}>
                <LazyPage loading="Loading the backup…">
                  <LazyBackupRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "imports",
            element: (
              <RequirePermission anyOf={[permissions.adminSettings]}>
                <LazyPage loading="Loading imports…">
                  <LazyImportsRoute />
                </LazyPage>
              </RequirePermission>
            ),
          },
        ],
      },
      { path: "*", element: <NotFoundRoute /> },
    ],
  },
];

export function createAppRouter() {
  return createBrowserRouter(routes);
}

export function createTestRouter(initialEntries: readonly InitialEntry[]) {
  return createMemoryRouter(routes, { initialEntries: [...initialEntries] });
}
