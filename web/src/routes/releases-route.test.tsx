import { afterEach, expect, it, jest } from "@jest/globals";
import {
  focusManager,
  onlineManager,
  type QueryClient,
} from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { createQueryClient } from "../app/query-client.js";
import {
  mockCredentials,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { indexerRefusal, setMockModule } from "../mocks/indexer-handlers.js";
import {
  MOCK_MAGNET,
  MOCK_SEARCH_ID,
  mockRelease,
  mockSearchedSite as site,
  mockSearchesStarted,
  setMockSearch,
  setMockSearchEnd,
} from "../mocks/release-handlers.js";
import { openAccountMenu } from "../test/account-menu.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

afterEach(() => {
  jest.restoreAllMocks();
});

const SEARCH = "*/api/v1/indexers/searches/:id";

// Somebody who may search, and request titles, but not change settings.
function signInSearcher(
  ...more: Parameters<typeof setMockPermissions>[0]
): void {
  signInMockSession();
  setMockPermissions([
    "releases.search",
    "requests.create",
    "requests.read.own",
    ...more,
  ]);
  setMockModule("on");
}

async function openSearch(client?: QueryClient): Promise<HTMLElement> {
  renderApp(`/releases/${MOCK_SEARCH_ID}`, client);
  return screen.findByRole("region", { name: /^Results/u });
}

it("is in the menu only with the permission and while the module is on", async () => {
  signInSearcher();
  const first = renderApp("/");
  expect(
    await screen.findByRole("link", { name: "Find releases" }),
  ).toHaveAttribute("href", "/releases");
  first.unmount();

  setMockModule("off");
  const second = renderApp("/");
  await screen.findByRole("link", { name: "Movies" });
  expect(screen.queryByRole("link", { name: "Find releases" })).toBeNull();
  second.unmount();

  setMockModule("on");
  setMockPermissions(["requests.create", "admin.settings"]);
  renderApp("/");
  await screen.findByRole("link", { name: "Settings" });
  expect(screen.queryByRole("link", { name: "Find releases" })).toBeNull();
});

it("searches for a text, and goes to the address of the search", async () => {
  const user = userEvent.setup();
  signInSearcher();
  setMockSearch(
    [site("Alpha", { found: 2 })],
    [mockRelease(1), mockRelease(2)],
  );
  const { router } = renderApp("/releases");
  await user.type(await screen.findByLabelText("Search for"), "  big buck ");
  expect(mockSearchesStarted()).toEqual([]);
  await user.click(screen.getByRole("button", { name: "Search" }));
  const heading = await screen.findByRole("heading", {
    name: "Results for big buck",
  });
  await waitFor(() => {
    expect(heading).toHaveFocus();
  });
  expect(router.state.location.pathname).toBe(`/releases/${MOCK_SEARCH_ID}`);
  expect(mockSearchesStarted()).toEqual([{ kind: "text", text: "big buck" }]);
  const table = await screen.findByRole("table", { name: /^Releases/u });
  expect(within(table).getAllByRole("row")).toHaveLength(3);
  expect(within(table).getAllByText("1.5 GB")).toHaveLength(2);
});

it("shows a search again after a reload, and starts none", async () => {
  signInSearcher();
  setMockSearch([site("Alpha", { found: 1 })], [mockRelease(1)], {
    kind: "text",
    text: "big buck",
  });
  await openSearch();
  expect(
    await screen.findByRole("rowheader", { name: "Release 1" }),
  ).toBeVisible();
  expect(screen.getByLabelText("Search for")).toHaveValue("big buck");
  expect(mockSearchesStarted()).toEqual([]);
});

it("fills up while sites still search, and says the end once", async () => {
  signInSearcher();
  setMockSearch([
    site("Alpha", { state: "searching" }),
    site("Beta", { state: "failed", reason: "unavailable" }),
  ]);
  const results = await openSearch();
  expect(
    await within(results).findByText(
      "Searching. No result so far. 1 of 2 sites have ended. Without an answer: Beta.",
    ),
  ).toBeVisible();
  expect(results).not.toHaveTextContent("Nothing found");
  expect(results).not.toHaveTextContent("The search has ended.");

  setMockSearch([
    site("Alpha"),
    site("Beta", { state: "failed", reason: "unavailable" }),
  ]);
  expect(
    await within(results).findByText(
      "The search has ended. Nothing found at the sites that answered. Without an answer: Beta.",
      {},
      { timeout: 3_000 },
    ),
  ).toHaveAttribute("role", "status");
});

it("says that no site answered, and not that nothing was found", async () => {
  signInSearcher();
  setMockSearch([
    site("Alpha", { state: "failed", reason: "timeout" }),
    site("Beta", {
      state: "daily_limit",
      until: new Date(Date.now() + 3_600_000).toISOString(),
    }),
  ]);
  const results = await openSearch();
  expect(await within(results).findByText("No site answered.")).toBeVisible();
  expect(results).toHaveTextContent("It took too long to answer.");
  expect(results).toHaveTextContent(
    "The daily limit of searches is reached. The next search can start",
  );
  expect(results).not.toHaveTextContent("Nothing found");
});

it("tells each state of a site apart", async () => {
  signInSearcher();
  setMockSearch([
    site("Alpha", { found: 0, skipped: { no_link: 1, invalid_size: 2 } }),
    site("Beta", { state: "no_search" }),
    site("Gamma", { state: "busy" }),
    site("Delta", { state: "stopped" }),
    site("Echo", { state: "waits", reason: "limited" }),
    site("Foxtrot", { state: "of_a_newer_server" }),
    site("Golf", { state: "busy", reason: "bot_check_running" }),
    site("Hotel", { state: "failed", reason: "helper_unreachable" }),
  ]);
  await openSearch();
  const line = async (name: string) =>
    (await screen.findByText(name)).closest("li");
  expect(await line("Alpha")).toHaveTextContent(
    "Nothing found3 skipped: 1 without a link, 2 with a size that is no number.",
  );
  expect(await line("Beta")).toHaveTextContent("The site offers no search");
  expect(await line("Gamma")).toHaveTextContent("took the whole time");
  expect(await line("Delta")).toHaveTextContent("turned off or changed");
  expect(await line("Echo")).toHaveTextContent(
    "Bloom waits after a failure. It says that there were too many calls.",
  );
  expect(await line("Foxtrot")).toHaveTextContent("could not ask the site");
  expect(await line("Golf")).toHaveTextContent(
    "The helper is still at the bot check of the site. Search once more.",
  );
  expect(await line("Hotel")).toHaveTextContent(
    "the helper for it does not answer",
  );
});

it.each([
  [[], false],
  [["admin.settings"], true],
] as const)(
  "says who can repair a site, to somebody with %j",
  async (more, mayRepair) => {
    signInSearcher(...more);
    setMockSearch([
      site("Alpha", { state: "failed", reason: "unauthorized" }),
      site("Beta", {
        state: "failed",
        reason: "host_not_allowed",
        host: "files.example.com",
      }),
      site("Gamma", { state: "failed", reason: "unavailable" }),
    ]);
    const results = await openSearch();
    expect(
      await within(results).findByText("It refuses the API key of Bloom."),
    ).toBeVisible();
    expect(results).toHaveTextContent(
      "It sends Bloom to files.example.com, which is not allowed.",
    );
    expect(
      within(results).queryAllByRole("link", { name: "Change the site" }),
    ).toHaveLength(mayRepair ? 2 : 0);
    expect(within(results).queryAllByText(/can repair this/u)).toHaveLength(
      mayRepair ? 0 : 2,
    );
  },
);

it("says that no site is on", async () => {
  signInSearcher("admin.settings");
  setMockSearch([]);
  const results = await openSearch();
  expect(await within(results).findByText(/^No site is on/u)).toBeVisible();
  expect(
    within(results).getByRole("link", { name: "Open Indexers" }),
  ).toHaveAttribute("href", "/admin/indexers");
});

it("keeps what is there while Bloom does not answer, and goes on", async () => {
  signInSearcher();
  setMockSearch(
    [site("Alpha", { found: 1 }), site("Beta", { state: "searching" })],
    [mockRelease(1)],
  );
  const results = await openSearch();
  expect(
    await within(results).findByRole("rowheader", { name: "Release 1" }),
  ).toBeVisible();
  server.use(http.get(SEARCH, () => HttpResponse.error(), { once: true }));
  expect(
    await within(results).findByText(
      /^Bloom does not answer at the moment/u,
      {},
      { timeout: 3_000 },
    ),
  ).toBeVisible();
  expect(
    within(results).getByRole("rowheader", { name: "Release 1" }),
  ).toBeVisible();
  setMockSearch([site("Alpha", { found: 1 }), site("Beta")], [mockRelease(1)]);
  await waitFor(
    () => {
      expect(within(results).queryByRole("alert")).toBeNull();
    },
    { timeout: 5_000 },
  );
  expect(results).toHaveTextContent("The search has ended. 1 result.");
}, 15_000);

it("says that the results of yesterday are gone", async () => {
  signInSearcher();
  server.use(http.get(SEARCH, () => indexerRefusal(410, "search_expired")));
  const results = await openSearch();
  expect(await within(results).findByText(/are gone/u)).toBeVisible();
  expect(screen.getByLabelText("Search for")).toHaveValue("");
});

it("does not show the search of somebody else", async () => {
  signInSearcher();
  server.use(http.get(SEARCH, () => indexerRefusal(404, "not_found")));
  const results = await openSearch();
  expect(
    await within(results).findByText("There is no such search of yours."),
  ).toBeVisible();
});

it("says that the module went off during a search", async () => {
  signInSearcher();
  setMockSearch([site("Alpha", { state: "searching" })]);
  await openSearch();
  setMockModule("off");
  expect(
    await screen.findByText(
      "Indexers is off, so Bloom asks no site.",
      {},
      { timeout: 3_000 },
    ),
  ).toBeVisible();
  expect(screen.queryByRole("link", { name: "Open Modules" })).toBeNull();
});

it("says why a fourth search does not start", async () => {
  const user = userEvent.setup();
  signInSearcher();
  server.use(
    http.post("*/api/v1/indexers/searches", () =>
      indexerRefusal(429, "too_many_searches"),
    ),
  );
  renderApp("/releases");
  await user.type(await screen.findByLabelText("Search for"), "x{Enter}");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Three of your searches still run.",
  );
  expect(screen.getByLabelText("Search for")).toHaveValue("x");
});

it("starts from a movie with its IDs", async () => {
  const user = userEvent.setup();
  signInSearcher();
  setMockSearch([site("Alpha")]);
  renderApp("/requests/movies/438631");
  await user.click(
    await screen.findByRole("link", { name: "Find releases of Dune" }),
  );
  expect(await screen.findByText("Dune (2021)")).toBeVisible();
  expect(mockSearchesStarted()).toEqual([]);
  await user.click(screen.getByRole("button", { name: "Search" }));
  await screen.findByRole("heading", { name: "Results for Dune (2021)" });
  expect(mockSearchesStarted()).toEqual([
    {
      kind: "movie",
      text: "Dune",
      year: 2021,
      imdb_id: "tt1160419",
      tmdb_id: "438631",
    },
  ]);
});

it("starts from an episode, and asks for its season", async () => {
  const user = userEvent.setup();
  signInSearcher();
  setMockSearch([site("Alpha")]);
  renderApp("/releases?series=1396");
  const episode = await screen.findByLabelText("Episode");
  await user.type(episode, "2");
  await user.click(screen.getByRole("button", { name: "Search" }));
  const season = screen.getByLabelText("Season");
  expect(season).toHaveFocus();
  expect(season).toHaveAccessibleDescription(
    "Enter the season of this episode.",
  );
  await user.type(season, "1");
  await user.click(screen.getByRole("button", { name: "Search" }));
  await screen.findByRole("heading", { name: /season 1 episode 2$/u });
  expect(mockSearchesStarted()).toEqual([
    expect.objectContaining({
      kind: "series",
      tmdb_id: "1396",
      tvdb_id: "81189",
      season: 1,
      episode: 2,
    }),
  ]);
});

it("has no button on a title page for somebody who may not search", async () => {
  signInMockSession();
  setMockPermissions(["requests.create", "requests.read.own"]);
  setMockModule("on");
  renderApp("/requests/movies/438631");
  await screen.findByRole("heading", { name: /^Dune/u, level: 1 });
  expect(screen.queryByRole("link", { name: /^Find releases/u })).toBeNull();
});

it("loads more than 50 results on demand", async () => {
  const user = userEvent.setup();
  signInSearcher();
  setMockSearch(
    [site("Alpha", { found: 60 })],
    Array.from({ length: 60 }, (_, index) => mockRelease(index)),
  );
  await openSearch();
  await screen.findByRole("rowheader", { name: "Release 49" });
  expect(screen.queryByRole("rowheader", { name: "Release 50" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "Load more releases" }));
  expect(
    await screen.findByRole("rowheader", { name: "Release 59" }),
  ).toBeVisible();
});

it("does not bring the search of one person back for the next one", async () => {
  const user = userEvent.setup();
  signInSearcher();
  setMockSearch([site("Alpha")]);
  const { router } = renderApp("/releases");
  await user.type(
    await screen.findByLabelText("Search for"),
    "a private thing{Enter}",
  );
  await screen.findByRole("heading", { name: "Results for a private thing" });
  const address = router.state.location.pathname;

  await router.navigate("/calendar");
  await screen.findByRole("heading", { name: "Calendar" });

  // Another account signs in at the same browser, and goes back.
  await openAccountMenu(user);
  await user.click(screen.getByRole("button", { name: "Sign out" }));
  await screen.findByRole("heading", { name: "Sign in", level: 1 });
  server.use(http.get(SEARCH, () => indexerRefusal(404, "not_found")));
  await user.type(screen.getByLabelText("Username"), mockCredentials.username);
  await user.type(screen.getByLabelText("Password"), mockCredentials.password);
  await user.click(screen.getByRole("button", { name: "Sign in" }));
  await screen.findByRole("link", { name: "Find releases" });
  let visits = 0;
  for (let step = 0; step < 5 && visits === 0; step++) {
    const { key } = router.state.location;
    await router.navigate(-1);
    await waitFor(() => {
      expect(router.state.location.key).not.toBe(key);
    });
    if (router.state.location.pathname === address) {
      visits++;
      expect(
        await screen.findByText("There is no such search of yours."),
      ).toBeVisible();
      expect(screen.getByLabelText("Search for")).toHaveValue("");
      expect(JSON.stringify(router.state.location)).not.toContain("private");
    }
  }
  expect(visits).toBeGreaterThan(0);
});

it("does not keep a search for later while there is no network", async () => {
  const user = userEvent.setup();
  signInSearcher();
  server.use(
    http.post("*/api/v1/indexers/searches", () => HttpResponse.error(), {
      once: true,
    }),
  );
  renderApp("/releases");
  await user.type(await screen.findByLabelText("Search for"), "ubuntu");
  onlineManager.setOnline(false);
  try {
    await user.click(screen.getByRole("button", { name: "Search" }));
    expect(await screen.findByRole("alert")).toBeVisible();
  } finally {
    onlineManager.setOnline(true);
  }
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(mockSearchesStarted()).toEqual([]);
});

it.each([
  ["/calendar", "Calendar"],
  ["/releases?movie=438631", "Search for something else"],
])(
  "does not pull back who went to %s before the search started",
  async (elsewhere, there) => {
    const user = userEvent.setup();
    signInSearcher();
    setMockSearch([site("Alpha")]);
    const gate = createGate();
    server.use(
      http.post("*/api/v1/indexers/searches", async () => {
        await gate.wait;
        return undefined; // The next handler answers.
      }),
    );
    const { router } = renderApp("/releases");
    await user.type(
      await screen.findByLabelText("Search for"),
      "ubuntu{Enter}",
    );
    await screen.findByRole("button", { name: "Starting…" });
    await router.navigate(elsewhere);
    await within(await screen.findByRole("main")).findByText(there);
    gate.open();
    await waitFor(() => {
      expect(mockSearchesStarted()).toHaveLength(1);
    });
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(router.state.location.pathname + router.state.location.search).toBe(
      elsewhere,
    );
  },
);

it("opens again when the module is back after a search that did not start", async () => {
  const user = userEvent.setup();
  signInSearcher();
  setMockSearch([site("Alpha")]);
  renderApp("/releases");
  await user.type(await screen.findByLabelText("Search for"), "ubuntu");
  setMockModule("off");
  await user.click(screen.getByRole("button", { name: "Search" }));
  expect(
    await screen.findByText("Indexers is off, so Bloom asks no site."),
  ).toBeVisible();
  setMockModule("on");
  comeBack();
  await user.type(await screen.findByLabelText("Search for"), "ubuntu{Enter}");
  expect(
    await screen.findByRole("heading", { name: "Results for ubuntu" }),
  ).toBeVisible();
});

it("goes on with a search when the module was off for a moment", async () => {
  signInSearcher();
  setMockSearch([site("Alpha", { state: "searching" })]);
  server.use(
    http.get(SEARCH, () => indexerRefusal(404, "module_disabled"), {
      once: true,
    }),
  );
  renderApp(`/releases/${MOCK_SEARCH_ID}`);
  expect(
    await screen.findByText(/^Searching\./u, {}, { timeout: 5_000 }),
  ).toBeVisible();
}, 10_000);

it("looks again when somebody comes back the next day", async () => {
  signInSearcher();
  setMockSearch([site("Alpha", { found: 1 })], [mockRelease(1)], {
    kind: "text",
    text: "ubuntu",
  });
  // With the settings of the real client, which reads nothing again by itself.
  const results = await openSearch(createQueryClient());
  await within(results).findByRole("rowheader", { name: "Release 1" });
  server.use(http.get(SEARCH, () => indexerRefusal(410, "search_expired")));
  comeBack();
  expect(await within(results).findByText(/are gone/u)).toBeVisible();
  expect(within(results).queryByRole("table")).toBeNull();
  // The same search can start again.
  expect(screen.getByLabelText("Search for")).toHaveValue("ubuntu");
});

it("looks again when the time of the results is over", async () => {
  signInSearcher();
  setMockSearch([site("Alpha", { found: 1 })], [mockRelease(1)]);
  setMockSearchEnd(new Date(Date.now() + 1_500).toISOString());
  const results = await openSearch();
  await within(results).findByRole("rowheader", { name: "Release 1" });
  server.use(http.get(SEARCH, () => indexerRefusal(410, "search_expired")));
  expect(
    await within(results).findByText(/are gone/u, {}, { timeout: 5_000 }),
  ).toBeVisible();
}, 10_000);

function comeBack(): void {
  focusManager.setFocused(false);
  focusManager.setFocused(true);
}

// jsdom cannot save a file, so the two ends of it are watched.
function watchDownloads(): { name: string; content: Blob | undefined }[] {
  const saved: { name: string; content: Blob | undefined }[] = [];
  let content: Blob | undefined;
  URL.createObjectURL = (blob) => {
    content = blob instanceof Blob ? blob : undefined;
    return "blob:http://localhost/1";
  };
  URL.revokeObjectURL = () => undefined;
  jest.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    saved.push({ name: this.download, content });
  });
  return saved;
}

it("saves a file under its title, and a second one after it", async () => {
  const user = userEvent.setup();
  signInSearcher();
  const saved = watchDownloads();
  setMockSearch(
    [site("Alpha", { found: 2 })],
    [mockRelease(1, { title: "Zoë 1" }), mockRelease(2)],
  );
  const results = await openSearch();
  await user.click(await screen.findByRole("button", { name: "Save Zoë 1" }));
  expect(await within(results).findByText("Saved.")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Save Release 2" }));
  await waitFor(() => {
    expect(saved.map(({ name }) => name)).toEqual([
      "Zoë 1.torrent",
      "Release 2.torrent",
    ]);
  });
  expect(saved[0]?.content?.size).toBe("a file".length);
});

it("shows a magnet link to open or to copy", async () => {
  const user = userEvent.setup();
  signInSearcher();
  const saved = watchDownloads();
  setMockSearch(
    [site("Alpha", { found: 1 })],
    [mockRelease(1, { title: "Magnet 1" })],
  );
  const copied = jest.spyOn(navigator.clipboard, "writeText");
  await openSearch();
  await user.click(
    await screen.findByRole("button", { name: "Save Magnet 1" }),
  );
  const link = await screen.findByRole("group", { name: "Magnet link" });
  expect(
    within(link).getByRole("link", { name: "Open it for Magnet 1" }),
  ).toHaveAttribute("href", MOCK_MAGNET);
  await user.click(within(link).getByRole("button", { name: "Copy" }));
  expect(await within(link).findByText("Copied.")).toBeVisible();
  expect(copied).toHaveBeenCalledWith(MOCK_MAGNET);
  expect(saved).toEqual([]);
});

it("shows the magnet link to select when the page has no clipboard, as over plain HTTP", async () => {
  const user = userEvent.setup();
  signInSearcher();
  setMockSearch(
    [site("Alpha", { found: 1 })],
    [mockRelease(1, { title: "Magnet 1" })],
  );
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: undefined,
  });
  await openSearch();
  await user.click(
    await screen.findByRole("button", { name: "Save Magnet 1" }),
  );
  const link = within(
    await screen.findByRole("group", { name: "Magnet link" }),
  );
  await user.click(link.getByRole("button", { name: "Copy" }));
  expect(
    await link.findByText(
      "Copying failed. Select the link and copy it by hand.",
    ),
  ).toBeVisible();
  expect(link.getByText(MOCK_MAGNET)).toBeVisible();
});

it.each([
  [
    429,
    "indexer_site_waits",
    { reason: "daily_limit", until: inHours(3) },
    /^The daily limit of files of Alpha is reached\. The next file can be saved in 3 h/u,
  ],
  [
    429,
    "indexer_site_waits",
    { reason: "unavailable", until: inHours(1) },
    /^Bloom waits after a failure: Alpha does not answer\./u,
  ],
  [
    422,
    "indexer_check_failed",
    { reason: "gone" },
    "Alpha does not have this file any more.",
  ],
  [
    422,
    "indexer_check_failed",
    { reason: "too_large" },
    "Alpha sent a file that is too large. Bloom takes at most 32 MiB.",
  ],
  [
    422,
    "indexer_check_failed",
    { reason: "malformed" },
    "Alpha sent something else, such as a web page.",
  ],
  [
    422,
    "indexer_check_failed",
    { reason: "host_not_allowed", host: "files.example.com" },
    "Alpha sends Bloom to files.example.com, which is not allowed.",
  ],
  [
    422,
    "indexer_check_failed",
    { reason: "needs_helper" },
    "Alpha has a bot check, which Bloom cannot pass without a helper.",
  ],
  [
    422,
    "indexer_check_failed",
    { reason: "helper_unreachable" },
    "Alpha has a bot check, and the helper for it does not answer.",
  ],
  [
    409,
    "indexer_bot_check_running",
    {},
    "The helper is still at the bot check of Alpha. Try again in a minute.",
  ],
  [
    422,
    "indexer_check_failed",
    { reason: "bot_check_elsewhere", host: "files.example.com" },
    "Alpha keeps this file at a host with a bot check, which Bloom cannot pass.",
  ],
  [410, "search_expired", {}, "This result is from yesterday. Search again."],
  [
    409,
    "release_moved",
    {},
    "The settings of Alpha have changed since this search. Search again.",
  ],
  [503, "unavailable", {}, /Try again/u],
])(
  "says beside the result why there is no file: %i %s %j",
  async (status, code, more, text) => {
    const user = userEvent.setup();
    signInSearcher();
    setMockSearch([site("Alpha", { found: 1 })], [mockRelease(1)]);
    server.use(
      http.post("*/api/v1/indexers/releases/:id/file", () =>
        indexerRefusal(status, code, more),
      ),
    );
    await openSearch();
    await user.click(
      await screen.findByRole("button", { name: "Save Release 1" }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    expect(
      screen.getByRole("button", { name: "Save Release 1" }),
    ).toBeVisible();
  },
);

function inHours(hours: number): string {
  return new Date(Date.now() + hours * 3_600_000 + 30_000).toISOString();
}
