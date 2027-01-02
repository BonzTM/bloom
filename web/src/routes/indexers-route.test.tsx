import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { formatExact } from "../lib/when.js";
import {
  jsonApi,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import {
  indexerRefusal,
  mockIndexerKey,
  mockIndexerSite,
  setMockIndexerSites,
  setMockModule,
} from "../mocks/indexer-handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp, type AppRender } from "../test/render-app.js";
import { server } from "../test/server.js";

type User = ReturnType<typeof userEvent.setup>;

const PATH = "*/api/v1/indexers/sites";

async function openSites(): Promise<AppRender & { table: HTMLElement }> {
  signInMockSession();
  const rendered = renderApp("/admin/indexers");
  const table = await screen.findByRole("table", { name: /^Indexers/ });
  return { ...rendered, table };
}

async function addSite(user: User, key: string): Promise<void> {
  await user.click(await screen.findByRole("button", { name: "Add site" }));
  await user.click(screen.getByRole("button", { name: "A site with an API" }));
  await user.selectOptions(screen.getByLabelText("Kind"), "Usenet (Newznab)");
  await user.type(screen.getByLabelText("Name"), "Beta");
  await user.type(
    screen.getByLabelText("Address"),
    "https://beta.example.com/api",
  );
  await user.type(screen.getByLabelText("API key"), key);
  await user.click(screen.getByRole("button", { name: "Check and save" }));
}

async function change(user: User, label: string, value: string) {
  const field = screen.getByLabelText(label);
  await user.clear(field);
  await user.type(field, value);
}

it("says that the module is off, and where to turn it on", async () => {
  signInMockSession();
  renderApp("/admin/indexers");
  expect(await screen.findByText(/Indexers is off/)).toBeVisible();
  expect(screen.getByRole("link", { name: "Open Modules" })).toHaveAttribute(
    "href",
    "/admin/modules",
  );
});

it("refuses the page without admin.settings", async () => {
  setMockPermissions(["requests.approve"]);
  signInMockSession();
  renderApp("/admin/indexers");
  expect(
    await screen.findByRole("heading", { name: "Access denied" }),
  ).toBeVisible();
});

it("adds the first site, and keeps what was typed after a wrong key", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  signInMockSession();
  const { queryClient } = renderApp("/admin/indexers");
  expect(await screen.findByText(/No site yet/)).toBeVisible();

  await addSite(user, "wrong-key");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "refuses this API key",
  );
  expect(screen.getByLabelText("Name")).toHaveValue("Beta");
  await change(user, "API key", mockIndexerKey);
  await change(user, "Searches in 24 hours", "50");
  await user.click(screen.getByRole("button", { name: "Check and save" }));

  expect(await screen.findByText("Saved Beta.")).toHaveFocus();
  const row = await screen.findByRole("row", { name: /^Beta/ });
  expect(row).toHaveTextContent("Movies");
  expect(row).toHaveTextContent("50 searches");
  expect(row).toHaveTextContent("No limit for files");
  // A function or a callback could hold the key without showing it, so nothing of the
  // save stays at all.
  expect(queryClient.getMutationCache().getAll()).toHaveLength(0);
  const cached = JSON.stringify([
    queryClient.getMutationCache().getAll(),
    queryClient
      .getQueryCache()
      .getAll()
      .map((query) => query.state),
  ]);
  expect(cached).toContain("Beta");
  expect(cached).not.toContain(mockIndexerKey);
});

it("shows one way to add the first site at a time", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  signInMockSession();
  renderApp("/admin/indexers");
  await user.click(await screen.findByRole("button", { name: "Add site" }));
  expect(screen.queryByText(/No site yet/)).not.toBeVisible();
  await user.click(screen.getByRole("button", { name: "A site with an API" }));
  expect(screen.getByRole("form", { name: "Add a site" })).toBeVisible();
  expect(screen.queryByText(/No site yet/)).not.toBeVisible();
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.getByRole("button", { name: "Add site" })).toHaveFocus();
});

it.each([
  ["malformed", "web page"],
  ["wrong_protocol", "the other kind"],
  ["needs_cookie", "enter the new cookie"],
  ["login_refused", "refuses this name or this password"],
  ["no_login_form", "does not have the login form"],
  ["login_elsewhere", "only to the address of the site"],
  ["needs_code", "enter the code of this moment"],
  ["login_unclear", "does not show whether it took them"],
  ["needs_helper", "Your login is not the cause"],
  ["helper_unreachable", "helper for it does not answer"],
  ["helper_failed", "could not pass the bot check"],
  ["bot_check_stays", "from the same public address"],
  ["bot_check_elsewhere", "Another host that the site uses"],
  ["unavailable", "does not answer"],
  ["a_reason_of_a_newer_server", "check of the site failed"],
])("explains the reason %s", async (reason, sentence) => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  server.use(
    http.post(
      PATH,
      jsonApi(() => indexerRefusal(422, "indexer_check_failed", { reason })),
    ),
  );
  signInMockSession();
  renderApp("/admin/indexers");
  await addSite(user, mockIndexerKey);
  expect(await screen.findByRole("alert")).toHaveTextContent(sentence);
});

it("offers to allow the other host of a site", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  server.use(
    http.post(
      PATH,
      jsonApi(() =>
        indexerRefusal(422, "indexer_check_failed", {
          reason: "host_not_allowed",
          host: "files.example.org",
        }),
      ),
      { once: true },
    ),
  );
  signInMockSession();
  renderApp("/admin/indexers");
  await addSite(user, mockIndexerKey);
  await user.click(
    await screen.findByRole("button", { name: "Allow files.example.org" }),
  );
  const hosts = screen.getByLabelText("Other allowed hosts");
  expect(hosts).toHaveValue("files.example.org");
  expect(hosts).toHaveFocus();
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  expect(
    await screen.findByText("Also allowed: files.example.org"),
  ).toBeVisible();
});

it("offers no host of an address that was changed since", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  server.use(
    http.post(
      PATH,
      jsonApi(() =>
        indexerRefusal(422, "indexer_check_failed", {
          reason: "host_not_allowed",
          host: "files.example.org",
        }),
      ),
    ),
  );
  signInMockSession();
  renderApp("/admin/indexers");
  await addSite(user, mockIndexerKey);
  const allow = { name: "Allow files.example.org" };
  expect(await screen.findByRole("button", allow)).toBeVisible();
  await change(user, "Name", "Gamma");
  expect(screen.getByRole("button", allow)).toBeVisible();
  await change(user, "Address", "https://gamma.example.net/api");
  expect(screen.queryByRole("button", allow)).not.toBeInTheDocument();
  // The next answer is about the new address.
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  expect(await screen.findByRole("button", allow)).toBeVisible();
});

it("changes a site without its key, but asks for the key at another address", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([mockIndexerSite]);
  await openSites();
  await user.click(screen.getByRole("button", { name: "Edit Alpha" }));
  await change(user, "Address", "https://other.example.com/api");
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  expect(screen.getByLabelText("API key")).toHaveFocus();
  expect(
    screen.getByText(/Enter the API key again\. The stored one/),
  ).toBeVisible();

  await change(user, "Address", "https://alpha.example.com/other");
  await change(user, "Name", "Alpha 2");
  await change(user, "Searches in 24 hours", "0");
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  expect(screen.getByLabelText("Searches in 24 hours")).toHaveFocus();
  await user.clear(screen.getByLabelText("Searches in 24 hours"));
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  const row = await screen.findByRole("row", { name: /^Alpha 2/ });
  expect(row).toHaveTextContent("No limit for searches");
  expect(row).not.toHaveTextContent("Without an API key");

  await user.click(screen.getByRole("button", { name: "Edit Alpha 2" }));
  await user.click(screen.getByLabelText("Remove the stored key"));
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  expect(await screen.findByText("Without an API key")).toBeVisible();
});

it("does not overwrite what somebody else changed", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([mockIndexerSite]);
  await openSites();
  await user.click(screen.getByRole("button", { name: "Edit Alpha" }));
  setMockIndexerSites([{ ...mockIndexerSite, name: "Theirs", revision: 2 }]);
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Somebody else changed this site",
  );
  expect(await screen.findByRole("row", { name: /^Theirs/ })).toBeVisible();
});

it("tests a site, and removes it after a question", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([mockIndexerSite]);
  await openSites();
  await user.click(screen.getByRole("button", { name: "Test Alpha" }));
  expect(await screen.findByText("Alpha works.")).toBeVisible();

  server.use(
    http.post(
      `${PATH}/:id/test`,
      jsonApi(() =>
        indexerRefusal(422, "indexer_check_failed", { reason: "timeout" }),
      ),
    ),
  );
  await user.click(screen.getByRole("button", { name: "Test Alpha" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Alpha: The site took too long",
  );

  await user.click(screen.getByRole("button", { name: "Remove Alpha" }));
  await user.click(
    screen.getByRole("button", { name: "Confirm removing Alpha" }),
  );
  await waitFor(() => {
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });
  expect(
    within(screen.getByRole("region", { name: "Sites" })).getByText(
      /No site yet/,
    ),
  ).toBeVisible();
});

it("forgets a test when its site is changed or removed", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([
    mockIndexerSite,
    {
      ...mockIndexerSite,
      id: "7b6c1a52-93f0-4a6e-9d4c-3f2a7f1c0009",
      name: "Other",
    },
  ]);
  await openSites();
  const test = async (name: string) => {
    await user.click(
      await screen.findByRole("button", { name: `Test ${name}` }),
    );
    expect(await screen.findByText(`${name} works.`)).toBeVisible();
  };
  const remove = async (name: string) => {
    await user.click(screen.getByRole("button", { name: `Remove ${name}` }));
    await user.click(
      screen.getByRole("button", { name: `Confirm removing ${name}` }),
    );
  };
  await test("Alpha");
  await user.click(screen.getByRole("button", { name: "Edit Alpha" }));
  await change(user, "Name", "Alpha 2");
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  expect(
    await screen.findByRole("button", { name: "Test Alpha 2" }),
  ).toBeVisible();
  expect(screen.queryByText(/ works\.$/)).not.toBeInTheDocument();

  await test("Alpha 2");
  await remove("Other");
  await waitFor(() => {
    expect(screen.queryByRole("row", { name: /^Other/ })).toBeNull();
  });
  expect(screen.getByText("Alpha 2 works.")).toBeVisible();
  await remove("Alpha 2");
  await waitFor(() => {
    expect(screen.queryByText("Alpha 2 works.")).not.toBeInTheDocument();
  });
});

it("says that a site was not asked while other calls to it run", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([mockIndexerSite]);
  await openSites();
  server.use(
    http.post(
      `${PATH}/:id/test`,
      jsonApi(() => indexerRefusal(409, "indexer_site_busy")),
    ),
  );
  await user.click(screen.getByRole("button", { name: "Test Alpha" }));
  expect(
    await screen.findByText(/still busy with this site, so it was not asked/u),
  ).toBeVisible();
});

it("says from when a login can go out again", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([mockIndexerSite]);
  await openSites();
  server.use(
    http.post(
      `${PATH}/:id/test`,
      jsonApi(() =>
        indexerRefusal(422, "indexer_check_failed", {
          reason: "login_paused",
          until: "2027-01-03T12:00:00Z",
        }),
      ),
    ),
  );
  await user.click(screen.getByRole("button", { name: "Test Alpha" }));
  expect(await screen.findByText(/did not send them now/u)).toHaveTextContent(
    `It can again from ${formatExact("2027-01-03T12:00:00Z")}. Another name or password goes out at once.`,
  );
});

it("sends a refused login again only after a person says so", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([mockIndexerSite]);
  await openSites();
  const asked: string[] = [];
  server.use(
    http.post(
      `${PATH}/:id/test`,
      jsonApi(({ request }) => {
        const { search } = new URL(request.url);
        asked.push(search);
        return search === ""
          ? indexerRefusal(409, "login_was_refused")
          : indexerRefusal(422, "indexer_check_failed", {
              reason: "login_refused",
            });
      }),
    ),
  );
  await user.click(screen.getByRole("button", { name: "Test Alpha" }));
  await user.click(
    await screen.findByRole("button", { name: "Send this login again" }),
  );
  expect(
    await screen.findByText(/refuses this name or this password/u),
  ).toBeVisible();
  expect(asked).toEqual(["", "?confirm_login=true"]);
  expect(
    screen.queryByRole("button", { name: "Send this login again" }),
  ).not.toBeInTheDocument();
});

it("keeps no key in the cache while a save runs or after it failed", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  setMockIndexerSites([]);
  server.use(
    http.post(
      PATH,
      jsonApi(async () => {
        await gate.wait;
        return indexerRefusal(422, "indexer_check_failed", {
          reason: "unauthorized",
        });
      }),
    ),
  );
  signInMockSession();
  const { queryClient } = renderApp("/admin/indexers");
  const kept = () =>
    queryClient
      .getMutationCache()
      .getAll()
      .map((mutation) => mutation.state.variables);
  await addSite(user, mockIndexerKey);
  expect(kept()).toEqual([undefined]);
  gate.open();
  expect(await screen.findByRole("alert")).toBeVisible();
  expect(kept()).toEqual([undefined]);
});

it("keeps the answer to a form that was closed out of the next one", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  setMockIndexerSites([mockIndexerSite]);
  server.use(
    http.post(
      PATH,
      jsonApi(async () => {
        await gate.wait;
        return indexerRefusal(422, "indexer_check_failed", {
          reason: "host_not_allowed",
          host: "files.example.org",
        });
      }),
    ),
  );
  const { queryClient } = await openSites();
  await addSite(user, mockIndexerKey);
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  await user.click(screen.getByRole("button", { name: "Edit Alpha" }));
  const form = within(screen.getByRole("form", { name: "Change Alpha" }));
  expect(form.getByRole("button", { name: "Check and save" })).toBeEnabled();
  gate.open();
  await waitFor(() => {
    expect(queryClient.isMutating()).toBe(0);
  });
  expect(form.queryByRole("alert")).not.toBeInTheDocument();
  expect(form.queryByText(/files\.example\.org/)).not.toBeInTheDocument();
});

it("lists a site whose form was closed before the server saved it", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  setMockIndexerSites([mockIndexerSite]);
  server.use(
    http.post(
      PATH,
      jsonApi(async () => {
        await gate.wait;
        return undefined; // and then the usual answer
      }),
    ),
  );
  await openSites();
  await addSite(user, mockIndexerKey);
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  gate.open();
  expect(await screen.findByRole("row", { name: /^Beta/ })).toBeVisible();
});

it("takes the page out of the menu when somebody else turned the module off", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([mockIndexerSite]);
  await openSites();
  const menu = within(
    screen.getByRole("navigation", { name: "Settings pages" }),
  );
  expect(menu.getByRole("link", { name: "Indexers" })).toBeVisible();
  setMockModule("off");
  await user.click(screen.getByRole("button", { name: "Test Alpha" }));
  expect(await screen.findByText(/Indexers is off/)).toBeVisible();
  await waitFor(() => {
    expect(
      menu.queryByRole("link", { name: "Indexers" }),
    ).not.toBeInTheDocument();
  });
});

it("shows why a site does not work, and since when, until a good test", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([
    {
      ...mockIndexerSite,
      failure: {
        reason: "unauthorized",
        since: "2026-12-31T08:00:00Z",
        wait_until: "2026-12-31T14:00:00Z",
      },
    },
  ]);
  const { table } = await openSites();
  const row = within(table).getByRole("row", { name: /^Alpha/ });
  expect(row).toHaveTextContent("Does not work");
  expect(row).toHaveTextContent("refuses this API key");
  expect(row).toHaveTextContent("Bloom tries again soon.");
  const times = [...row.querySelectorAll("time")].map((time) => time.dateTime);
  expect(times).toEqual(["2026-12-31T08:00:00Z"]);
  await user.click(screen.getByRole("button", { name: "Test Alpha" }));
  expect(await within(table).findByText("Works")).toBeVisible();
});

it("turns a site off and on", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([mockIndexerSite]);
  const { table } = await openSites();
  await user.click(screen.getByRole("button", { name: "Turn off Alpha" }));
  expect(await within(table).findByText("Off")).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Test Alpha" }),
  ).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Turn on Alpha" }));
  expect(await within(table).findByText("Works")).toBeVisible();
});
