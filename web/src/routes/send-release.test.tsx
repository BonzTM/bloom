import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  mockDownload,
  mockDownloadsActed,
  mockTarget,
  setMockDownloads,
  setMockTargets,
} from "../mocks/download-handlers.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import {
  indexerRefusal,
  resetMockIndexers,
  setMockDownloaders,
  setMockModule,
} from "../mocks/indexer-handlers.js";
import {
  MOCK_SEARCH_ID,
  mockRelease,
  mockSearchedSite as site,
  setMockSearch,
} from "../mocks/release-handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp, type AppRender } from "../test/render-app.js";
import { server } from "../test/server.js";

const SEND = "*/api/v1/downloaders/downloads";
const torrents = mockTarget("Torrents", "torznab");

// Release 1 and 2 are torrents, and release 3 is for Usenet.
function signIn(...more: Parameters<typeof setMockPermissions>[0]): void {
  signInMockSession();
  setMockPermissions(["releases.search", "downloads.manage", ...more]);
  setMockDownloaders();
  setMockTargets([torrents]);
  setMockSearch(
    [site("Alpha", { found: 3 })],
    [mockRelease(1), mockRelease(2), mockRelease(3, { protocol: "newznab" })],
  );
}

// Waits for each step, so that each one has its own time.
async function open(): Promise<AppRender> {
  const app = renderApp(`/releases/${MOCK_SEARCH_ID}`);
  await screen.findByRole("region", { name: /^Results/u });
  await screen.findByRole("rowheader", { name: "Release 1" });
  return app;
}

const sendButton = (number: number, to = "Torrents") =>
  screen.findByRole("button", {
    name: `Send to ${to} : Release ${String(number)}`,
  });

it("sends with one click to the one client that takes it, and names it", async () => {
  const user = userEvent.setup();
  signIn();
  await open();
  const first = await sendButton(1);
  await user.click(first);
  expect(await screen.findByText(/^On its way to Torrents\./u)).toBeVisible();
  expect(first).toHaveFocus();
  expect(
    screen.getByRole("link", { name: "See it under Downloads" }),
  ).toHaveAttribute("href", "/downloads?view=running");

  await user.click(await sendButton(2));
  await waitFor(() => {
    expect(screen.getAllByText(/^On its way to Torrents\./u)).toHaveLength(2);
  });
  expect(mockDownloadsActed()).toEqual([
    "send Release 1 to Torrents",
    "send Release 2 to Torrents",
  ]);
});

it("says that the release is there already", async () => {
  const user = userEvent.setup();
  signIn();
  await open();
  await user.click(await sendButton(1));
  await screen.findByText(/^On its way/u);
  await user.click(await sendButton(1));
  expect(
    await screen.findByText(/^Already added for Torrents: Waiting\./u),
  ).toBeVisible();
});

it("locks every button while it sends, and keeps the focus", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  let calls = 0;
  signIn();
  server.use(
    http.post(SEND, async () => {
      calls += 1;
      await gate.wait;
      return indexerRefusal(410, "search_expired");
    }),
  );
  await open();
  const button = await sendButton(1);
  await user.dblClick(button);
  expect(button).toHaveTextContent("Sending…");
  expect(button).toHaveFocus();
  await user.click(await sendButton(2));
  expect(calls).toBe(1);
  gate.open();
  const row = within(
    (await screen.findByRole("alert")).closest("tr") as HTMLElement,
  );
  expect(row.getByRole("rowheader")).toHaveTextContent("Release 1");
  expect(row.getByRole("alert")).toHaveTextContent(
    "Nothing was sent. This result is from yesterday. Search again.",
  );
});

it("asks which client when several take it, and remembers the last one", async () => {
  const user = userEvent.setup();
  signIn();
  setMockTargets([mockTarget("Attic", "torznab"), torrents]);
  await open();
  const first = await screen.findByRole("button", {
    name: "Send to… : Release 1",
  });
  await user.click(first);
  const dialog = screen.getByRole("dialog", { name: "Send to which client?" });
  expect(dialog).toHaveTextContent("Release 1");
  expect(within(dialog).getByRole("radio", { name: "Attic" })).toBeChecked();
  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  expect(first).toHaveFocus();
  expect(mockDownloadsActed()).toEqual([]);

  await user.click(first);
  await user.click(screen.getByRole("radio", { name: "Torrents" }));
  await user.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByText(/^On its way to Torrents\./u)).toBeVisible();
  expect(first).toHaveFocus();
  await user.click(
    screen.getByRole("button", { name: "Send to… : Release 2" }),
  );
  expect(screen.getByRole("radio", { name: "Torrents" })).toBeChecked();
});

it("says once why some releases have no button, and who may add a client", async () => {
  signIn();
  const first = await open();
  expect(
    await screen.findByText(/^No download client takes NZB files\./u),
  ).toBeVisible();
  expect(screen.queryByRole("link", { name: "Add one" })).toBeNull();
  const row = screen
    .getByRole("rowheader", { name: "Release 3" })
    .closest("tr");
  expect(row).toHaveTextContent("No client");
  first.unmount();

  signIn("admin.settings");
  setMockTargets([]);
  await open();
  expect(
    await screen.findByText(
      /^No download client takes NZB files or torrents\./u,
    ),
  ).toBeVisible();
  expect(screen.getByRole("link", { name: "Add one" })).toHaveAttribute(
    "href",
    "/admin/download-clients",
  );
  expect(screen.queryByRole("columnheader", { name: "Send" })).toBeNull();
});

it("offers nothing to send without the permission or the module", async () => {
  signIn();
  setMockPermissions(["releases.search"]);
  const first = await open();
  await screen.findByRole("button", { name: "Save Release 1" });
  expect(screen.queryByRole("button", { name: /^Send/u })).toBeNull();
  expect(screen.queryByText(/^No download client/u)).toBeNull();
  first.unmount();

  signIn();
  resetMockIndexers();
  setMockModule("on"); // Indexers alone.
  await open();
  await screen.findByRole("button", { name: "Save Release 1" });
  expect(screen.queryByRole("button", { name: /^Send/u })).toBeNull();
});

it("says where to look when the release can be on its way, and keeps no old result", async () => {
  const user = userEvent.setup();
  signIn();
  await open();
  await user.click(await sendButton(1));
  await screen.findByText(/^On its way/u);
  for (const answer of [
    () => HttpResponse.error(),
    () => new HttpResponse("bad gateway", { status: 502 }),
  ]) {
    server.use(http.post(SEND, answer, { once: true }));
    await user.click(await sendButton(1));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      "No clear answer came, so it can be on its way. Look under Downloads before you send it again.",
    );
    expect(
      within(alert).getByRole("link", { name: "Downloads" }),
    ).toHaveAttribute("href", "/downloads");
    expect(screen.queryByText(/^On its way/u)).toBeNull();
  }
});

it("says that nothing was sent when Bloom refused", async () => {
  const user = userEvent.setup();
  signIn();
  await open();
  setMockTargets([]);
  await user.click(await sendButton(1));
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent(
    "Nothing was sent. This result or Torrents is not there any more. Search again.",
  );
  expect(within(alert).queryByRole("link")).toBeNull();
});

it("keeps the results and says why, when the permission to send is taken away", async () => {
  const user = userEvent.setup();
  signIn();
  await open();
  const button = await sendButton(1);
  setMockPermissions(["releases.search"]);
  await user.click(button);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "You may not send releases any more. Nothing was sent.",
  );
  await waitFor(() => {
    expect(screen.queryByRole("button", { name: /^Send/u })).toBeNull();
  });
  expect(screen.getByRole("alert")).toHaveFocus();
  expect(screen.getByRole("rowheader", { name: "Release 1" })).toBeVisible();
});

it("leads to the view in which the download is", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    mockDownload(1, {
      phase: "uncertain",
      release: { name: "Release 1", site_name: "Site", protocol: "torznab" },
      client: { ...mockDownload(1).client, id: torrents.id, name: "Torrents" },
    }),
  ]);
  await open();
  await user.click(await sendButton(1));
  await screen.findByText(/^Already added for Torrents: Uncertain\./u);
  expect(
    screen.getByRole("link", { name: "See it under Downloads" }),
  ).toHaveAttribute("href", "/downloads?view=attention");
});
