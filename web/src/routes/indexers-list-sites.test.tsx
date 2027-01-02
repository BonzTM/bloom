import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import type { IndexerSite } from "../features/indexers/api/indexer-schemas.js";
import { jsonApi, signInMockSession } from "../mocks/handlers.js";
import {
  indexerRefusal,
  mockDefinitions,
  mockIndexerSite,
  mockTrackerForm,
  mockTrackerKey,
  setMockDefinitions,
  setMockIndexerSites,
} from "../mocks/indexer-handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const PATH = "*/api/v1/indexers/sites";

const tracker: IndexerSite = {
  ...mockIndexerSite,
  protocol: "torznab",
  name: "My tracker",
  address: "https://tracker.example.com/",
  allowed_hosts: [],
  definition: {
    id: "tracker",
    settings: { sort: "big" },
    stored_settings: ["apikey"],
  },
};

async function openList(user: ReturnType<typeof userEvent.setup>) {
  setMockIndexerSites([]);
  signInMockSession();
  const app = renderApp("/admin/indexers");
  await user.click(await screen.findByRole("button", { name: "Add site" }));
  await user.click(
    screen.getByRole("button", { name: "Choose from the list" }),
  );
  const search = await screen.findByRole("searchbox", { name: "Name" });
  return { ...app, search };
}

const choices = () => screen.queryAllByRole("button", { name: /^Choose / });

it("finds one of many sites, and adds it after a wrong key", async () => {
  const user = userEvent.setup();
  const { queryClient, search } = await openList(user);
  expect(search).toHaveFocus();
  expect(choices()).toHaveLength(25);
  await user.click(screen.getByRole("button", { name: "Show more sites" }));
  expect(choices()).toHaveLength(50);
  // The first new one, which is the 26th.
  const rows = within(screen.getByRole("list", { name: "Sites" })).getAllByRole(
    "listitem",
  );
  expect(rows[25]).toHaveFocus();
  expect(rows[25]).toHaveAccessibleName("Site 24");
  await user.type(search, "TRÄCK");
  expect(choices()).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "Choose Tracker" }));

  const form = within(await screen.findByRole("form", { name: "Add Tracker" }));
  expect(screen.getByRole("heading", { name: "Tracker" })).toBeVisible();
  expect(form.getByLabelText("Name")).toHaveValue("Tracker");
  expect(form.getByLabelText("Address")).toHaveValue(
    "https://tracker.example.com/",
  );
  const link = form.getByRole("link", { name: "the help" });
  expect(link).toHaveAttribute("rel", "noopener noreferrer");
  expect(link.parentElement).toHaveTextContent("the help (help.example.org)");
  const key = form.getByLabelText("API key");
  expect(key).toHaveAttribute("type", "password");
  await user.type(key, "wrong");
  await user.selectOptions(form.getByLabelText("Sort"), "Largest");
  await user.click(form.getByLabelText("Only free"));
  await user.click(form.getByRole("button", { name: "Check and save" }));
  expect(await form.findByRole("alert")).toHaveTextContent(
    "refuses this API key",
  );
  expect(form.getByRole("alert")).toHaveFocus();

  // The message belongs to the key before.
  await user.clear(key);
  expect(form.queryByRole("alert")).toBeNull();
  await user.type(key, mockTrackerKey);
  await user.click(form.getByRole("button", { name: "Check and save" }));
  expect(await screen.findByText("Saved Tracker.")).toHaveFocus();
  const row = await screen.findByRole("row", { name: /^Tracker/ });
  expect(row).toHaveTextContent("from the list");
  expect(queryClient.getMutationCache().getAll()).toHaveLength(0);
  expect(
    JSON.stringify(
      queryClient
        .getQueryCache()
        .getAll()
        .map(({ state }) => state.data),
    ),
  ).not.toContain(mockTrackerKey);
});

it("tells the number of matches when the typing stops, and not for each key", async () => {
  const user = userEvent.setup();
  const { search } = await openList(user);
  const spoken: (string | null)[] = [];
  const status = await screen.findByText("601 sites match.", {
    selector: "[role=status]",
  });
  const observer = new MutationObserver(() => {
    spoken.push(status.textContent);
  });
  observer.observe(status, {
    childList: true,
    characterData: true,
    subtree: true,
  });
  await user.type(search, "site 59");
  await waitFor(() => {
    expect(status).toHaveTextContent("16 sites match.");
  });
  expect(spoken).toEqual(["16 sites match."]);
});

it("filters by kind and language, and says why a site cannot be used yet", async () => {
  const user = userEvent.setup();
  await openList(user);
  await user.selectOptions(
    screen.getByLabelText("Language"),
    "German (Germany)",
  );
  expect(choices()).toHaveLength(0);
  expect(
    screen.getByText("No site matches.", { ignore: "[role=status]" }),
  ).toBeVisible();
  await user.click(
    screen.getByLabelText("Show sites that Bloom cannot use yet"),
  );
  expect(
    screen.getByText(
      "Bloom cannot show the picture yet that a person has to read.",
    ),
  ).toBeVisible();
  expect(choices()).toHaveLength(0);
  await user.selectOptions(screen.getByLabelText("Language"), "All");
  await user.selectOptions(screen.getByLabelText("Kind"), "Private");
  await user.type(screen.getByLabelText("Name"), "tracker");
  await user.click(screen.getByRole("button", { name: "Choose Tracker" }));
  // The list is as it was after a look at a site.
  await user.click(
    await screen.findByRole("button", { name: "Back to the list" }),
  );
  expect(await screen.findByLabelText("Name")).toHaveValue("tracker");
  expect(screen.getByLabelText("Kind")).toHaveDisplayValue("Private");
});

it("says that there is no list before the first definitions", async () => {
  const user = userEvent.setup();
  const { source } = mockDefinitions;
  setMockDefinitions({ source, loading: true });
  server.use(
    http.get(
      "*/api/v1/indexers/definitions/sites",
      jsonApi(() =>
        Response.json({
          items: [
            { id: "own", name: "Own", media_kinds: [], problem: "not yet" },
          ],
        }),
      ),
    ),
  );
  await openList(user);
  expect(screen.getByText(/Bloom has no definitions yet/)).toBeVisible();
});

it("changes only what was changed, and asks for the key at another host", async () => {
  const user = userEvent.setup();
  const sent: unknown[] = [];
  setMockIndexerSites([tracker]);
  signInMockSession();
  renderApp("/admin/indexers");
  server.events.on("request:start", ({ request }) => {
    if (request.method === "PUT") {
      void request
        .clone()
        .json()
        .then((body: unknown) => sent.push(body));
    }
  });
  await user.click(
    await screen.findByRole("button", { name: "Edit My tracker" }),
  );
  const form = within(
    await screen.findByRole("form", { name: "Change My tracker" }),
  );
  expect(form.getByLabelText("Sort")).toHaveDisplayValue("Largest");
  expect(form.getByLabelText("API key")).toHaveValue("");
  expect(form.getByText(/One is stored/)).toBeVisible();
  const address = form.getByLabelText("Address");
  await user.clear(address);
  await user.type(address, "https://moved.example.com/");
  await user.click(form.getByRole("button", { name: "Check and save" }));
  expect(form.getByLabelText("API key")).toHaveFocus();
  expect(form.getByText(/belongs to the address before/)).toBeVisible();
  expect(sent).toHaveLength(0);

  await user.clear(address);
  await user.type(address, tracker.address);
  await user.type(form.getByLabelText("User"), "me");
  await user.click(form.getByRole("button", { name: "Check and save" }));
  expect(await screen.findByText("Saved My tracker.")).toBeVisible();
  expect(sent).toEqual([
    expect.objectContaining({
      definition_id: "tracker",
      settings: { user: "me" },
      revision: tracker.revision,
    }),
  ]);

  await user.click(screen.getByRole("button", { name: "Edit My tracker" }));
  await user.click(
    await screen.findByLabelText("Remove the stored value of API key"),
  );
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  await waitFor(() => {
    expect(sent[1]).toMatchObject({ settings: { apikey: null } });
  });
});

it("locks the fields while it saves, and shows what the server says about one", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  server.use(
    http.post(
      PATH,
      jsonApi(async () => {
        await gate.wait;
        return indexerRefusal(422, "validation_failed", {
          fields: [
            {
              field: "settings.user",
              code: "repeats_key",
              message: "must not have the key in it",
            },
          ],
        });
      }),
    ),
  );
  const { search } = await openList(user);
  await user.type(search, "tracker");
  await user.click(screen.getByRole("button", { name: "Choose Tracker" }));
  await user.type(
    await screen.findByLabelText("API key"),
    `${mockTrackerKey}{enter}`,
  );
  expect(
    await screen.findByRole("button", { name: "Checking the site…" }),
  ).toHaveFocus();
  for (const label of ["Name", "API key", "Only free", "Sort", "User"]) {
    expect(screen.getByLabelText(label)).toBeDisabled();
  }
  gate.open();
  await waitFor(() => {
    expect(screen.getByLabelText("User")).toHaveAccessibleDescription(
      /This must not have the key in it\./,
    );
  });
  expect(screen.getByLabelText("User")).toBeInvalid();
});

it("says that Bloom cannot read the definition of a site any more", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([
    {
      ...tracker,
      failure: {
        reason: "unreadable_definition",
        since: "2027-01-01T12:00:00Z",
        wait_until: "2027-01-01T13:00:00Z",
      },
    },
  ]);
  server.use(
    http.get(
      `${PATH}/:id/form`,
      jsonApi(() =>
        Response.json({
          id: "tracker",
          name: "tracker",
          definition_checksum: "checksum-1",
          media_kinds: [],
          problem: "Bloom cannot read its definition: line 2",
          addresses: [],
          settings: [],
        }),
      ),
    ),
  );
  signInMockSession();
  renderApp("/admin/indexers");
  const row = await screen.findByRole("row", { name: /^My tracker/ });
  expect(row).toHaveTextContent("cannot read its copy of the definition");
  await user.click(screen.getByRole("button", { name: "Edit My tracker" }));
  expect(
    await screen.findByText("Bloom cannot read its definition: line 2."),
  ).toBeVisible();
  expect(screen.queryByRole("form")).toBeNull();
});

it("opens the form again when the definition has changed, without what was entered", async () => {
  const user = userEvent.setup();
  let form = { ...mockTrackerForm, definition_checksum: "checksum-0" };
  server.use(
    http.get(
      "*/api/v1/indexers/definitions/sites/:id",
      jsonApi(() => Response.json(form)),
    ),
  );
  const { search } = await openList(user);
  await user.type(search, "tracker");
  await user.click(screen.getByRole("button", { name: "Choose Tracker" }));
  await user.type(
    await screen.findByLabelText("API key"),
    `${mockTrackerKey}{enter}`,
  );
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("nothing was sent to the site or saved");

  form = {
    ...mockTrackerForm,
    settings: mockTrackerForm.settings.map((setting) =>
      setting.name === "apikey" ? { ...setting, secret: false } : setting,
    ),
  };
  const gate = createGate();
  server.use(
    http.get(
      "*/api/v1/indexers/definitions/sites/:id",
      jsonApi(async () => {
        await gate.wait;
        return Response.json(form);
      }),
    ),
  );
  await user.click(
    within(alert).getByRole("button", { name: "Open the form again" }),
  );
  // The fields are still the old ones.
  expect(screen.queryByText(/fields of the definition of now/)).toBeNull();
  gate.open();
  expect(
    await screen.findByText(/fields of the definition of now/),
  ).toHaveFocus();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByLabelText("API key")).toHaveValue("");
  await user.type(screen.getByLabelText("API key"), `${mockTrackerKey}{enter}`);
  expect(await screen.findByText("Saved Tracker.")).toBeVisible();
});

it("saves a refused login again only after a person says so", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([tracker]);
  signInMockSession();
  const sent: unknown[] = [];
  server.use(
    http.put(
      "*/api/v1/indexers/sites/:id",
      jsonApi(async ({ request }) => {
        const body = (await request.json()) as Record<string, unknown>;
        sent.push(body.confirm_login);
        return indexerRefusal(409, "login_was_refused");
      }),
    ),
  );
  renderApp("/admin/indexers");
  await user.click(
    await screen.findByRole("button", { name: "Edit My tracker" }),
  );
  const form = within(
    await screen.findByRole("form", { name: "Change My tracker" }),
  );
  await user.type(form.getByLabelText("API key"), "the same one");
  await user.click(form.getByRole("button", { name: "Check and save" }));
  await user.click(
    await form.findByRole("button", { name: "Send this login again" }),
  );
  await waitFor(() => {
    expect(sent).toEqual([undefined, true]);
  });
  // The next ordinary save asks again.
  await user.click(await form.findByRole("button", { name: "Check and save" }));
  await waitFor(() => {
    expect(sent).toEqual([undefined, true, undefined]);
  });
});

it("says that a site needs a newer version, and not that it is broken", async () => {
  setMockIndexerSites([
    {
      ...tracker,
      definition: {
        id: "tracker",
        settings: {},
        stored_settings: [],
        needs_newer_version: true,
      },
    },
  ]);
  signInMockSession();
  renderApp("/admin/indexers");
  const row = await screen.findByRole("row", { name: /^My tracker/ });
  expect(row).toHaveTextContent("Needs a newer version of Bloom");
  expect(row).not.toHaveTextContent(/Works|Does not work/);
  expect(within(row).queryByRole("button", { name: /^Test/ })).toBeNull();
});
