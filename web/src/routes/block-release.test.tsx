import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import type { Download } from "../features/downloads/api/download-schemas.js";
import {
  mockBlocked,
  mockDownload,
  mockDownloadsActed,
  mockTarget,
  setMockBlocked,
  setMockDownloads,
  setMockTargets,
} from "../mocks/download-handlers.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import {
  indexerRefusal,
  setMockDownloaders,
} from "../mocks/indexer-handlers.js";
import {
  MOCK_SEARCH_ID,
  mockRelease,
  mockSearchedSite,
  setMockSearch,
} from "../mocks/release-handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const BLOCKED = "*/api/v1/downloaders/blocked";

function signIn(): void {
  signInMockSession();
  setMockPermissions(["downloads.manage", "releases.search"]);
  setMockDownloaders();
}

const rowOf = async (name: RegExp): Promise<HTMLElement> => {
  const found = (await screen.findByRole("rowheader", { name })).closest("tr");
  if (found === null) {
    throw new Error("no row");
  }
  return found;
};

const following = (number: number, more: Partial<Download>): Download =>
  mockDownload(number, {
    phase: "following",
    job: { state: "downloading", left: 1, seen_at: "2027-01-02T12:00:00Z" },
    ...more,
  });

const ended = (state: "failed" | "finished") => ({
  job: { state, left: 0, seen_at: "2027-01-02T12:00:00Z" },
});

it("blocks a failed download after a question, which handles it", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    following(1, {
      ...ended("failed"),
      retry: "possible",
      title: { name: "Zoë" },
    }),
  ]);
  renderApp("/downloads?view=attention");
  const button = await screen.findByRole("button", { name: "Block… Zoë" });
  await user.click(button);
  const question = screen.getByRole("dialog", { name: "Block this release?" });
  expect(question).toHaveTextContent("Release.1");
  expect(question).toHaveTextContent(
    "Bloom never sends this release again, until somebody unblocks it. Nothing changes at Alpha. This download then counts as handled",
  );
  await user.click(within(question).getByRole("button", { name: "Cancel" }));
  expect(button).toHaveFocus();
  expect(mockDownloadsActed()).toEqual([]);

  await user.click(button);
  await user.click(
    within(screen.getByRole("dialog")).getByRole("button", { name: "Block" }),
  );
  expect(
    await screen.findByText(
      "Release.1 is blocked. Bloom does not send it again.",
    ),
  ).toHaveAttribute("role", "status");
  expect(screen.getByRole("heading", { name: "Needs you" })).toHaveFocus();
  expect(mockDownloadsActed()).toEqual(["block Release.1"]);
  await user.click(screen.getByRole("link", { name: "Ended" }));
  const row = await rowOf(/^Zoë/u);
  expect(row).toHaveTextContent("Blocked just now");
  expect(row).toHaveTextContent("The release is blocked.");
  expect(
    within(row)
      .getAllByRole("button")
      .map((one) => one.textContent),
  ).toEqual(["Remove… Zoë"]); // Nothing else is left to do for the release.
});

it("handles a removed download with the block, also one that had finished", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    following(1, {
      ...ended("finished"),
      removed_at: "2027-01-02T12:00:00Z",
    }),
  ]);
  renderApp("/downloads?view=attention");
  await user.click(
    await screen.findByRole("button", { name: "Block… Release.1" }),
  );
  const question = screen.getByRole("dialog");
  expect(question).toHaveTextContent(
    "Nothing changes at Alpha. This download then counts as handled, and you find it under Ended.",
  );
  await user.click(within(question).getByRole("button", { name: "Block" }));
  await user.click(screen.getByRole("link", { name: "Ended" }));
  const row = await rowOf(/^Release\.1/u);
  expect(row).toHaveTextContent("Removed");
  expect(row).toHaveTextContent("Blocked just now");
});

it("puts the actions of a failed job in one order, the last one removes it", async () => {
  signIn();
  setMockDownloads([
    following(1, {
      ...ended("failed"),
      retry: "possible",
      client: { ...mockDownload(1).client, kind: "nzbget" },
    }),
  ]);
  renderApp("/downloads?view=attention");
  expect(
    within(await rowOf(/^Release\.1/u))
      .getAllByRole("button")
      .map(({ textContent }) => textContent),
  ).toEqual([
    "Retry Release.1",
    "Handled Release.1",
    "Block… Release.1",
    "Remove… Release.1",
  ]);
});

it("offers Block for what ended or does not run well, and says what stays", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    mockDownload(1),
    following(2, {}),
    following(3, { stalled: true, idle_seconds: 3_600 }),
    following(4, ended("finished")),
  ]);
  renderApp("/downloads");
  for (const number of [1, 2]) {
    const row = await rowOf(new RegExp(`^Release\\.${String(number)}`, "u"));
    expect(within(row).queryByRole("button", { name: /^Block/u })).toBeNull();
  }
  await user.click(screen.getByRole("link", { name: /^Needs you/u }));
  await screen.findByRole("button", { name: "Block… Release.3" });
  await user.click(screen.getByRole("link", { name: "Ended" }));
  await user.click(
    await screen.findByRole("button", { name: "Block… Release.4" }),
  );
  const question = screen.getByRole("dialog");
  expect(question).toHaveTextContent("Nothing changes at Alpha.");
  expect(question).not.toHaveTextContent("counts as handled");
});

it("says at once that a blocked download is not sent, and offers no sending", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    mockDownload(1, {
      reason: "unreachable",
      next_try_at: "2027-01-02T13:00:00Z",
    }),
    mockDownload(2, { phase: "uncertain", reason: "timeout" }),
    mockDownload(3, {
      phase: "failed",
      reason: "release_blocked",
      retry: "possible",
    }),
  ]);
  setMockBlocked([1, 2, 3].map((number) => mockBlocked(number)));
  renderApp("/downloads");
  const waiting = await rowOf(/^Release\.1/u);
  expect(waiting).toHaveTextContent(
    "Somebody blocked this release, so Bloom does not send it.",
  );
  expect(waiting).not.toHaveTextContent("Waiting");
  expect(waiting).not.toHaveTextContent("Next try");
  await user.click(screen.getByRole("link", { name: /^Needs you/u }));
  for (const number of [2, 3]) {
    const row = await rowOf(new RegExp(`^Release\\.${String(number)}`, "u"));
    expect(row).toHaveTextContent("The release is blocked. See Blocked.");
    expect(
      within(row).queryByRole("button", { name: /^(Send|Retry|Block)/u }),
    ).toBeNull();
    expect(
      within(row).getByRole("button", { name: /^Give up/u }),
    ).toBeVisible();
  }
  const failed = await rowOf(/^Release\.3/u);
  expect(failed).toHaveTextContent(
    "This release, or the same torrent from another site, was blocked.",
  );
  await user.click(within(failed).getByRole("link", { name: "Blocked" }));
  expect(await screen.findByRole("heading", { name: "Blocked" })).toBeVisible();
});

it("says that somebody blocked the release before the click", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([mockDownload(1, { phase: "failed", retry: "possible" })]);
  renderApp("/downloads?view=attention");
  const retry = await screen.findByRole("button", { name: "Retry Release.1" });
  setMockBlocked([mockBlocked(1)]);
  server.use(
    http.post("*/api/v1/downloaders/downloads/:id/retry", () =>
      indexerRefusal(409, "release_blocked"),
    ),
  );
  await user.click(retry);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Somebody blocked this release, so nothing was sent.",
  );
  await waitFor(() => {
    expect(screen.queryByRole("button", { name: /^Retry/u })).toBeNull();
  });
});

it("lists what is blocked with who and when, and unblocks without a question", async () => {
  const user = userEvent.setup();
  signIn();
  setMockBlocked([
    mockBlocked(1),
    mockBlocked(2, { blocked_by: undefined, protocol: "newznab" }),
  ]);
  renderApp("/downloads?view=blocked");
  const first = await rowOf(/^Release\.1/u);
  expect(first).toHaveTextContent("Site");
  expect(first).toHaveTextContent("by bob");
  expect(await rowOf(/^Release\.2/u)).not.toHaveTextContent("by ");
  await user.click(screen.getByRole("button", { name: "Unblock Release.1" }));
  expect(
    await screen.findByText(
      "Release.1 is not blocked any more. It can be sent again.",
    ),
  ).toHaveAttribute("role", "status");
  expect(screen.getByRole("heading", { name: "Blocked" })).toHaveFocus();
  await waitFor(() => {
    expect(screen.queryByRole("rowheader", { name: "Release.1" })).toBeNull();
  });

  setMockBlocked([]); // Somebody else was faster.
  await user.click(screen.getByRole("button", { name: "Unblock Release.2" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Somebody unblocked this release before you.",
  );
  expect(await screen.findByText(/^Nothing is blocked\./u)).toBeVisible();
  expect(mockDownloadsActed()).toEqual(["unblock Release.1"]);
});

it("loads more blocked releases, and says when the list cannot be read", async () => {
  const user = userEvent.setup();
  signIn();
  setMockBlocked(Array.from({ length: 51 }, (_, index) => mockBlocked(index)));
  const first = renderApp("/downloads?view=blocked");
  await user.click(
    await screen.findByRole("button", { name: "Load more blocked releases" }),
  );
  expect(await rowOf(/^Release\.50/u)).toBeVisible();
  first.unmount();

  signIn();
  server.use(http.get(BLOCKED, () => indexerRefusal(500, "internal_error")));
  renderApp("/downloads?view=blocked");
  expect(
    await screen.findByText("The blocked releases could not be loaded."),
  ).toBeVisible();
});

function search(): void {
  signIn();
  setMockTargets([mockTarget("Torrents", "torznab")]);
  setMockSearch(
    [mockSearchedSite("Alpha", { found: 3 })],
    [mockRelease(1), mockRelease(2), mockRelease(3, { protocol: "newznab" })],
  );
}

it("blocks a result before anybody sends it, and marks it", async () => {
  const user = userEvent.setup();
  search();
  renderApp(`/releases/${MOCK_SEARCH_ID}`);
  await user.click(
    await screen.findByRole("button", { name: "Block… : Release 1" }),
  );
  const question = screen.getByRole("dialog", { name: "Block this release?" });
  expect(question).toHaveTextContent("You can still save its file.");
  await user.click(within(question).getByRole("button", { name: "Block" }));
  const row = await rowOf(/^Release 1/u);
  const mark = await within(row).findByRole("link", { name: "Blocked" });
  expect(mark).toHaveAttribute("href", "/downloads?view=blocked");
  expect(mark).toHaveFocus();
  expect(within(row).queryByRole("button", { name: /^Send/u })).toBeNull();
  expect(within(row).getByRole("button", { name: /^Save/u })).toBeVisible();
  // The others keep their buttons, also the one that no client takes.
  const other = within(await rowOf(/^Release 2/u));
  expect(
    other.getByRole("button", { name: /^Send to Torrents/u }),
  ).toBeVisible();
  const usenet = within(await rowOf(/^Release 3/u));
  expect(usenet.getByText("No client")).toBeVisible();
  expect(usenet.getByRole("button", { name: /^Block/u })).toBeVisible();
  expect(mockDownloadsActed()).toEqual(["block Release 1"]);
});

it("leaves the focus alone on a page that opens with a blocked result", async () => {
  search();
  setMockBlocked([mockBlocked(1, { name: "Release 1" })]);
  renderApp(`/releases/${MOCK_SEARCH_ID}`);
  const row = await rowOf(/^Release 1/u);
  expect(
    await within(row).findByRole("link", { name: "Blocked" }),
  ).not.toHaveFocus();
});

it("sends nothing that somebody blocked in the meantime, and marks it", async () => {
  const user = userEvent.setup();
  search();
  renderApp(`/releases/${MOCK_SEARCH_ID}`);
  const send = await screen.findByRole("button", {
    name: "Send to Torrents : Release 1",
  });
  setMockBlocked([mockBlocked(1, { name: "Release 1" })]);
  await user.click(send);
  const row = await rowOf(/^Release 1/u);
  expect(await within(row).findByRole("alert")).toHaveTextContent(
    "Nothing was sent. Somebody blocked this release.",
  );
  expect(
    await within(row).findByRole("link", { name: "Blocked" }),
  ).toBeVisible();
  expect(mockDownloadsActed()).toEqual([]);
});

it.each([
  [
    410,
    "search_expired",
    "This result is not there any more, so nothing was blocked. Search again.",
  ],
  [
    403,
    "forbidden",
    "You may not block releases any more. Nothing was blocked.",
  ],
])("says why a result was not blocked: %s", async (status, code, text) => {
  const user = userEvent.setup();
  search();
  server.use(http.post(BLOCKED, () => indexerRefusal(status, code)));
  renderApp(`/releases/${MOCK_SEARCH_ID}`);
  await user.click(
    await screen.findByRole("button", { name: "Block… : Release 1" }),
  );
  await user.click(
    within(screen.getByRole("dialog")).getByRole("button", { name: "Block" }),
  );
  expect(await screen.findByText(text)).toHaveAttribute("role", "alert");
  expect(screen.queryByRole("link", { name: "Blocked" })).toBeNull();
});
