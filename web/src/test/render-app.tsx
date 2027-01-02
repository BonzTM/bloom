import { QueryClient } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { RenderResult } from "@testing-library/react";
import { StrictMode } from "react";
import type { InitialEntry } from "react-router-dom";
import { AppProviders } from "../app/providers.js";
import { createTestRouter } from "../app/router.js";
import { AuthApi } from "../features/auth/api/auth-api.js";
import { DownloadClientsApi } from "../features/download-clients/api/download-clients-api.js";
import { DownloadsApi } from "../features/downloads/api/downloads-api.js";
import { IndexersApi } from "../features/indexers/api/indexers-api.js";
import { ModulesApi } from "../features/modules/api/modules-api.js";
import { InvitesApi } from "../features/invites/api/invites-api.js";
import { MediaServersApi } from "../features/media-servers/api/media-servers-api.js";
import { ReportsApi } from "../features/reports/api/reports-api.js";
import { NotificationsApi } from "../features/notifications/api/notifications-api.js";
import { ImportsApi } from "../features/imports/api/imports-api.js";
import { AccountsApi } from "../features/accounts/api/accounts-api.js";
import { PeopleApi } from "../features/people/api/people-api.js";
import { CatalogApi } from "../features/catalog/api/catalog-api.js";
import { PlaybackApi } from "../features/playback/api/playback-api.js";
import { RequestsApi } from "../features/requests/api/requests-api.js";
import { RolesApi } from "../features/roles/api/roles-api.js";
import { SystemApi } from "../features/system/api/system-api.js";
import { ApiClient } from "../lib/api/http-client.js";

export type AppRender = RenderResult &
  Readonly<{
    queryClient: QueryClient;
    router: ReturnType<typeof createTestRouter>;
  }>;

// Renders the whole application under Strict Mode, as production does, so
// double-invoked effects and renders are exercised by every route test. The
// query client is returned so a test can drive cache events directly.
// How often something is read again depends on the settings of the real client, so a test
// about that passes one.
export function renderApp(
  initialEntry: InitialEntry = "/",
  queryClient: QueryClient = testQueryClient(),
): AppRender {
  const client = new ApiClient(new URL("http://localhost/"));
  const systemApi = new SystemApi(client);
  const authApi = new AuthApi(client);
  const rolesApi = new RolesApi(client);
  const mediaServersApi = new MediaServersApi(client);
  const invitesApi = new InvitesApi(client);
  const playbackApi = new PlaybackApi(client);
  const requestsApi = new RequestsApi(client);
  const notificationsApi = new NotificationsApi(client);
  const reportsApi = new ReportsApi(client);
  const importsApi = new ImportsApi(client);
  const catalogApi = new CatalogApi(client);
  const accountsApi = new AccountsApi(client);
  const peopleApi = new PeopleApi(client);
  const modulesApi = new ModulesApi(client);
  const indexersApi = new IndexersApi(client);
  const downloadClientsApi = new DownloadClientsApi(client);
  const downloadsApi = new DownloadsApi(client);
  const router = createTestRouter([initialEntry]);
  const result = render(
    <StrictMode>
      <AppProviders
        systemApi={systemApi}
        authApi={authApi}
        rolesApi={rolesApi}
        mediaServersApi={mediaServersApi}
        invitesApi={invitesApi}
        playbackApi={playbackApi}
        requestsApi={requestsApi}
        notificationsApi={notificationsApi}
        reportsApi={reportsApi}
        importsApi={importsApi}
        catalogApi={catalogApi}
        accountsApi={accountsApi}
        peopleApi={peopleApi}
        modulesApi={modulesApi}
        indexersApi={indexersApi}
        downloadClientsApi={downloadClientsApi}
        downloadsApi={downloadsApi}
        queryClient={queryClient}
        router={router}
      />
    </StrictMode>,
  );
  return { ...result, queryClient, router };
}

function testQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: Number.POSITIVE_INFINITY },
      mutations: { retry: false },
    },
  });
}
