import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { ApiClient } from "./lib/api/http-client.js";
import { readPublicConfig } from "./lib/config.js";
import { AuthApi } from "./features/auth/api/auth-api.js";
import { DownloadClientsApi } from "./features/download-clients/api/download-clients-api.js";
import { DownloadsApi } from "./features/downloads/api/downloads-api.js";
import { IndexersApi } from "./features/indexers/api/indexers-api.js";
import { ModulesApi } from "./features/modules/api/modules-api.js";
import { InvitesApi } from "./features/invites/api/invites-api.js";
import { MediaServersApi } from "./features/media-servers/api/media-servers-api.js";
import { ReportsApi } from "./features/reports/api/reports-api.js";
import { NotificationsApi } from "./features/notifications/api/notifications-api.js";
import { ImportsApi } from "./features/imports/api/imports-api.js";
import { AccountsApi } from "./features/accounts/api/accounts-api.js";
import { PeopleApi } from "./features/people/api/people-api.js";
import { CatalogApi } from "./features/catalog/api/catalog-api.js";
import { PlaybackApi } from "./features/playback/api/playback-api.js";
import { RequestsApi } from "./features/requests/api/requests-api.js";
import { RolesApi } from "./features/roles/api/roles-api.js";
import { SystemApi } from "./features/system/api/system-api.js";
import { AppProviders } from "./app/providers.js";
import { createQueryClient } from "./app/query-client.js";
import { createAppRouter } from "./app/router.js";
// Inter ships with the app (font-src is self only): no third-party request.
import "@fontsource-variable/inter";
import "./styles.css";
import "./pelagic.css";

async function start(): Promise<void> {
  const config = readPublicConfig(import.meta.env, window.location.origin);
  if (import.meta.env.DEV && config.enableMsw) {
    const { worker } = await import("./mocks/browser.js");
    await worker.start({ onUnhandledFrame: "bypass" });
  }
  const rootElement = document.querySelector<HTMLElement>("#root");
  if (rootElement === null) {
    throw new Error("Application root element is missing");
  }
  const client = new ApiClient(new URL(config.apiBaseUrl));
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
  createRoot(rootElement).render(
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
        queryClient={createQueryClient()}
        router={createAppRouter()}
      />
    </StrictMode>,
  );
}

void start().catch((error: unknown) => {
  console.error("Application startup failed", error);
});
