import { expect, it } from "@jest/globals";
import { act, screen, waitFor, within } from "@testing-library/react";
import { http } from "msw";
import { setMockConnectionState } from "../../../mocks/connections-handlers.js";
import {
  envelope,
  jsonApi,
  MANAGER_RADARR_ID,
  MANAGER_SONARR_ID,
  mockMediaServers,
  setMockPermissions,
  signInMockSession,
} from "../../../mocks/handlers.js";
import { mockHelper } from "../../../mocks/indexer-handlers.js";
import { formatExact } from "../../../lib/when.js";
import { renderApp, type AppRender } from "../../../test/render-app.js";
import { server } from "../../../test/server.js";
import { systemKeys } from "../hooks/system-queries.js";

function secondsAgo(seconds: number): string {
  return new Date(Date.now() - seconds * 1000).toISOString();
}

// The next automatic refresh, without the wait for it. The tests in
// connection-refresh.test.tsx wait for a real one.
async function refresh({ queryClient }: AppRender): Promise<void> {
  await act(() => queryClient.refetchQueries({ queryKey: systemKeys.all }));
}

const failedState = {
  status: "failed",
  checked_at: secondsAgo(10),
  failed_since: secondsAgo(5 * 60 + 5),
  failure: "unreachable",
} as const;

async function row(name: RegExp): Promise<HTMLElement> {
  return screen.findByRole("row", { name });
}

it("shows only the download manager that fails, with its time", async () => {
  setMockConnectionState(MANAGER_RADARR_ID, failedState);
  signInMockSession();
  renderApp("/admin/download-managers");
  const radarr = await row(/^radarr-main /);
  await waitFor(() => {
    expect(radarr).toHaveTextContent("Does not work");
  });
  expect(radarr).toHaveTextContent(
    `Since ${formatExact(failedState.failed_since)}`,
  );
  expect(radarr).toHaveTextContent("It does not answer.");
  const sonarr = await row(/^sonarr-main /);
  expect(within(sonarr).getByText("Works")).toBeVisible();
  expect(sonarr).not.toHaveTextContent("failed");
});

it("shows a change while the page stays open", async () => {
  signInMockSession();
  const rendered = renderApp("/admin/download-managers");
  const radarr = await row(/^radarr-main /);
  expect(await within(radarr).findByText("Works")).toBeVisible();
  setMockConnectionState(MANAGER_RADARR_ID, failedState);
  await refresh(rendered);
  expect(await within(radarr).findByText("Does not work")).toBeVisible();
});

it("says that a connection is not checked", async () => {
  setMockConnectionState(MANAGER_SONARR_ID, { status: "unchecked" });
  signInMockSession();
  renderApp("/admin/download-managers");
  const sonarr = await row(/^sonarr-main /);
  expect(await within(sonarr).findByText("Not checked")).toBeVisible();
});

it("has a sentence for a code that it does not know", async () => {
  setMockConnectionState(MANAGER_RADARR_ID, {
    ...failedState,
    failure: "of_a_later_version",
  });
  signInMockSession();
  renderApp("/admin/download-managers");
  const radarr = await row(/^radarr-main /);
  expect(
    await within(radarr).findByText("Its last checks failed."),
  ).toBeVisible();
  expect(radarr).not.toHaveTextContent("of_a_later_version");
});

it("keeps the list when the state cannot be loaded", async () => {
  server.use(
    http.get(
      "*/api/v1/connections",
      jsonApi(() => envelope(500, "internal", "broken")),
    ),
  );
  signInMockSession();
  renderApp("/admin/download-managers");
  const radarr = await row(/^radarr-main /);
  expect(
    await within(radarr).findByText("State could not be loaded"),
  ).toBeVisible();
  expect(radarr).toHaveTextContent("https://radarr.example");
});

it("shows the state of a media server", async () => {
  const [first] = mockMediaServers;
  if (first === undefined) {
    throw new Error("the mock has no media server");
  }
  setMockConnectionState(first.id, { ...failedState, failure: "unauthorized" });
  signInMockSession();
  renderApp("/admin/media-servers");
  expect(
    await screen.findByText("It rejects the stored API key."),
  ).toBeVisible();
  expect(screen.getAllByText("Does not work")).toHaveLength(1);
});

it("lists on the home page what fails, and nothing else", async () => {
  setMockConnectionState(MANAGER_RADARR_ID, failedState);
  signInMockSession();
  const rendered = renderApp();
  const panel = await screen.findByRole("region", {
    name: "Connections that do not work",
  });
  expect(within(panel).getAllByRole("listitem")).toHaveLength(1);
  expect(
    within(panel).getByRole("link", { name: "radarr-main" }),
  ).toHaveAttribute("href", "/admin/download-managers");
  expect(panel).toHaveTextContent(formatExact(failedState.failed_since));
  setMockConnectionState(MANAGER_RADARR_ID, {
    status: "ok",
    checked_at: "2026-09-23T12:10:00Z",
  });
  await refresh(rendered);
  await waitFor(() => {
    expect(panel).not.toBeInTheDocument();
  });
});

it("shows a failed download client, and every other state with it", async () => {
  const [media] = mockMediaServers;
  if (media === undefined) {
    throw new Error("the mock has no media server");
  }
  const at = "2026-09-23T12:10:00Z";
  const client = (id: string, kind: string, name: string) => ({
    kind,
    id,
    name,
    status: "failed",
    checked_at: at,
    failed_since: at,
    failure: "misconfigured",
  });
  server.use(
    http.get(
      "*/api/v1/connections",
      jsonApi(() =>
        Response.json({
          items: [
            { ...client(media.id, "media_server", media.name), status: "ok" },
            client(MANAGER_RADARR_ID, "download_client", "My client"),
            client(mockHelper.id, "indexer_helper", "Bot-check helper"),
            client(MANAGER_SONARR_ID, "of_a_later_version", "Something new"),
          ],
        }),
      ),
    ),
  );
  signInMockSession();
  renderApp();
  const panel = await screen.findByRole("region", {
    name: "Connections that do not work",
  });
  expect(within(panel).getAllByRole("listitem")).toHaveLength(3);
  expect(panel).toHaveTextContent("My client");
  expect(panel).toHaveTextContent("a setting does not fit");
  expect(panel).toHaveTextContent("Something new");
  expect(within(panel).getAllByRole("link")).toHaveLength(2);
  expect(
    within(panel).getByRole("link", { name: "Bot-check helper" }),
  ).toHaveAttribute("href", "/admin/indexers");
  expect(
    within(panel).getByRole("link", { name: "My client" }),
  ).toHaveAttribute("href", "/admin/download-clients");
});

it("asks for no state without the permission for settings", async () => {
  let asked = 0;
  server.use(
    http.get(
      "*/api/v1/connections",
      jsonApi(() => {
        asked += 1;
        return envelope(403, "forbidden", "no");
      }),
    ),
  );
  setMockPermissions(["stats.read.all"]);
  signInMockSession();
  renderApp();
  await screen.findByRole("list", { name: "Playing now" });
  expect(asked).toBe(0);
});
