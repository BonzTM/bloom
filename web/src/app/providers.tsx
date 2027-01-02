import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { RouterProvider, type RouterProviderProps } from "react-router-dom";
import type { PeopleApi } from "../features/people/api/people-api.js";
import { PeopleApiContext } from "../features/people/people-context.js";
import type { AccountsApi } from "../features/accounts/api/accounts-api.js";
import { AccountsApiContext } from "../features/accounts/accounts-context.js";
import type { AuthApi } from "../features/auth/api/auth-api.js";
import { AuthApiContext } from "../features/auth/auth-context.js";
import type { CatalogApi } from "../features/catalog/api/catalog-api.js";
import { CatalogApiContext } from "../features/catalog/catalog-context.js";
import type { ImportsApi } from "../features/imports/api/imports-api.js";
import { ImportsApiContext } from "../features/imports/imports-context.js";
import type { DownloadClientsApi } from "../features/download-clients/api/download-clients-api.js";
import { DownloadClientsApiContext } from "../features/download-clients/download-clients-context.js";
import type { DownloadsApi } from "../features/downloads/api/downloads-api.js";
import { DownloadsApiContext } from "../features/downloads/downloads-context.js";
import type { IndexersApi } from "../features/indexers/api/indexers-api.js";
import { IndexersApiContext } from "../features/indexers/indexers-context.js";
import type { ModulesApi } from "../features/modules/api/modules-api.js";
import { ModulesApiContext } from "../features/modules/modules-context.js";
import type { InvitesApi } from "../features/invites/api/invites-api.js";
import { InvitesApiContext } from "../features/invites/invites-context.js";
import type { MediaServersApi } from "../features/media-servers/api/media-servers-api.js";
import { MediaServersApiContext } from "../features/media-servers/media-servers-context.js";
import type { NotificationsApi } from "../features/notifications/api/notifications-api.js";
import { NotificationsApiContext } from "../features/notifications/notifications-context.js";
import type { PlaybackApi } from "../features/playback/api/playback-api.js";
import { PlaybackApiContext } from "../features/playback/playback-context.js";
import type { ReportsApi } from "../features/reports/api/reports-api.js";
import { ReportsApiContext } from "../features/reports/reports-context.js";
import type { RequestsApi } from "../features/requests/api/requests-api.js";
import { RequestsApiContext } from "../features/requests/requests-context.js";
import type { RolesApi } from "../features/roles/api/roles-api.js";
import { RolesApiContext } from "../features/roles/roles-context.js";
import type { SystemApi } from "../features/system/api/system-api.js";
import { SystemApiContext } from "../features/system/system-context.js";

type AppProvidersProps = Readonly<{
  systemApi: SystemApi;
  authApi: AuthApi;
  rolesApi: RolesApi;
  mediaServersApi: MediaServersApi;
  invitesApi: InvitesApi;
  playbackApi: PlaybackApi;
  requestsApi: RequestsApi;
  notificationsApi: NotificationsApi;
  importsApi: ImportsApi;
  catalogApi: CatalogApi;
  accountsApi: AccountsApi;
  peopleApi: PeopleApi;
  reportsApi: ReportsApi;
  modulesApi: ModulesApi;
  indexersApi: IndexersApi;
  downloadClientsApi: DownloadClientsApi;
  downloadsApi: DownloadsApi;
  queryClient: QueryClient;
  router: RouterProviderProps["router"];
}>;

export function AppProviders({
  systemApi,
  authApi,
  rolesApi,
  mediaServersApi,
  invitesApi,
  playbackApi,
  requestsApi,
  notificationsApi,
  importsApi,
  catalogApi,
  accountsApi,
  peopleApi,
  reportsApi,
  modulesApi,
  indexersApi,
  downloadClientsApi,
  downloadsApi,
  queryClient,
  router,
}: AppProvidersProps): ReactNode {
  return (
    <QueryClientProvider client={queryClient}>
      <SystemApiContext value={systemApi}>
        <AuthApiContext value={authApi}>
          <RolesApiContext value={rolesApi}>
            <MediaServersApiContext value={mediaServersApi}>
              <InvitesApiContext value={invitesApi}>
                <PlaybackApiContext value={playbackApi}>
                  <RequestsApiContext value={requestsApi}>
                    <NotificationsApiContext value={notificationsApi}>
                      <ImportsApiContext value={importsApi}>
                        <CatalogApiContext value={catalogApi}>
                          <AccountsApiContext value={accountsApi}>
                            <PeopleApiContext value={peopleApi}>
                              <ReportsApiContext value={reportsApi}>
                                <ModulesApiContext value={modulesApi}>
                                  <IndexersApiContext value={indexersApi}>
                                    <DownloadClientsApiContext
                                      value={downloadClientsApi}
                                    >
                                      <DownloadsApiContext value={downloadsApi}>
                                        <RouterProvider router={router} />
                                      </DownloadsApiContext>
                                    </DownloadClientsApiContext>
                                  </IndexersApiContext>
                                </ModulesApiContext>
                              </ReportsApiContext>
                            </PeopleApiContext>
                          </AccountsApiContext>
                        </CatalogApiContext>
                      </ImportsApiContext>
                    </NotificationsApiContext>
                  </RequestsApiContext>
                </PlaybackApiContext>
              </InvitesApiContext>
            </MediaServersApiContext>
          </RolesApiContext>
        </AuthApiContext>
      </SystemApiContext>
    </QueryClientProvider>
  );
}
