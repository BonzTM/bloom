import { expect, it } from "@jest/globals";
import { focusManager } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import type { IndexerSite } from "../features/indexers/api/indexer-schemas.js";
import { setMockConnectionState } from "../mocks/connections-handlers.js";
import { jsonApi, signInMockSession } from "../mocks/handlers.js";
import {
  indexerRefusal,
  mockHelper,
  mockIndexerSite,
  mockTrackerForm,
  mockTrackerKey,
  setMockHelper,
  setMockIndexerSites,
} from "../mocks/indexer-handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const BOX = "Use the helper for bot checks";

const tracker: IndexerSite = {
  ...mockIndexerSite,
  protocol: "torznab",
  name: "My tracker",
  address: "https://tracker.example.com/",
  allowed_hosts: [],
  definition: {
    id: "tracker",
    settings: {},
    stored_settings: ["apikey"],
    uses_helper: true,
  },
};

async function openHelper() {
  signInMockSession();
  renderApp("/admin/indexers");
  const section = await screen.findByRole("region", {
    name: "Bot-check helper",
  });
  return within(section);
}

// SD-9: a wrong address says what is wrong, and is not saved. The right one says its version.
it("sets up the helper after two wrong addresses, and removes it", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  const section = await openHelper();
  expect(await section.findByText("No helper is set up.")).toBeVisible();
  await user.click(section.getByRole("button", { name: "Set up a helper" }));
  const address = screen.getByLabelText("Address of the helper");
  const save = screen.getByRole("button", { name: "Check and save" });

  await user.type(address, "192.168.1.20:8191");
  await user.click(save);
  expect(address).toHaveFocus();
  expect(address).toHaveAccessibleDescription(/starts with http/u);

  await user.clear(address);
  await user.type(address, "http://localhost:8191");
  await user.click(save);
  await waitFor(() => {
    expect(address).toHaveAccessibleDescription(
      /leads to the machine of Bloom itself/u,
    );
  });

  await user.clear(address);
  await user.type(address, "http://page.example.com");
  await user.click(save);
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("Something else answers at this address");
  expect(alert).toHaveFocus();
  expect(section.getByText("No helper is set up.")).toBeVisible();

  await user.clear(address);
  await user.type(address, mockHelper.address);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  await user.click(save);
  expect(
    await screen.findByText(
      "Saved the helper. It works, and has version 3.5.2.",
    ),
  ).toHaveFocus();
  expect(await section.findByText(mockHelper.address)).toBeVisible();
  expect(await section.findByText("Works")).toBeVisible();

  await user.click(section.getByRole("button", { name: "Remove the helper" }));
  await user.click(screen.getByRole("button", { name: "Remove" }));
  expect(await screen.findByText("Removed the helper.")).toBeVisible();
  expect(await section.findByText("No helper is set up.")).toBeVisible();
});

it("says since when the helper does not work", async () => {
  setMockIndexerSites([]);
  setMockHelper(mockHelper);
  setMockConnectionState(mockHelper.id, {
    status: "failed",
    failed_since: "2027-01-01T12:10:00Z",
    failure: "unreachable",
  });
  const section = await openHelper();
  expect(await section.findByText("Does not work")).toBeVisible();
  expect(section.getByText(/It does not answer/u)).toBeVisible();
});

it("says it when the state of the helper cannot be refreshed", async () => {
  setMockIndexerSites([]);
  setMockHelper(mockHelper);
  const section = await openHelper();
  expect(await section.findByText("Works")).toBeVisible();
  expect(section.queryByRole("alert")).not.toBeInTheDocument();
  server.use(http.get("*/api/v1/connections", () => HttpResponse.error()));
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
  expect(await section.findByRole("alert")).toHaveTextContent(
    "The state of the connections could not be refreshed.",
  );
  // The old state stays, because it is the last one that is known.
  expect(section.getByText("Works")).toBeVisible();
  focusManager.setFocused(undefined);
});

it.each([
  ["unreachable", "Nothing answers at this address"],
  ["timeout", "took too long"],
  ["certificate", "certificate at this address is not valid"],
  ["helper_failed", "answers with an error"],
  ["a_reason_of_a_newer_server", "check of the helper failed"],
])("explains why a helper is not saved: %s", async (reason, sentence) => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  server.use(
    http.put(
      "*/api/v1/indexers/helper",
      jsonApi(() =>
        indexerRefusal(422, "indexer_helper_check_failed", { reason }),
      ),
    ),
  );
  const section = await openHelper();
  await user.click(
    await section.findByRole("button", { name: "Set up a helper" }),
  );
  await user.type(
    screen.getByLabelText("Address of the helper"),
    mockHelper.address,
  );
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(sentence);
});

it("uses the helper for a new site only after somebody chose it", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  server.use(
    http.get(
      "*/api/v1/indexers/definitions/sites",
      jsonApi(() =>
        Response.json({
          items: [
            { ...mockTrackerForm, may_need_helper: true },
            { id: "b", name: "Beside", media_kinds: [] },
          ],
        }),
      ),
    ),
    http.get(
      "*/api/v1/indexers/definitions/sites/:id",
      jsonApi(() =>
        Response.json({ ...mockTrackerForm, may_need_helper: true }),
      ),
    ),
  );
  signInMockSession();
  renderApp("/admin/indexers");
  await user.click(await screen.findByRole("button", { name: "Add site" }));
  await user.click(
    screen.getByRole("button", { name: "Choose from the list" }),
  );
  expect(
    await screen.findByRole("listitem", { name: "Tracker" }),
  ).toHaveTextContent("Can need the bot-check helper.");
  expect(
    screen.getByRole("listitem", { name: "Beside" }),
  ).not.toHaveTextContent("helper");
  await user.click(screen.getByRole("button", { name: "Choose Tracker" }));
  const box = await screen.findByLabelText(BOX);
  expect(box).not.toBeChecked();
  expect(box).toHaveAccessibleDescription(
    /this site can have a bot check.*never a cookie/u,
  );
  await user.click(box);
  await user.type(screen.getByLabelText("API key"), mockTrackerKey);
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  await user.click(await screen.findByRole("button", { name: "Edit Tracker" }));
  expect(await screen.findByLabelText(BOX)).toBeChecked();
});

it("sends the choice of a stored site, also when it is taken back", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([tracker]);
  const sent: unknown[] = [];
  server.use(
    http.put(
      "*/api/v1/indexers/sites/:id",
      jsonApi(async ({ request }) => {
        sent.push(await request.json());
        return Response.json({ ...tracker, revision: 2 });
      }),
    ),
  );
  signInMockSession();
  renderApp("/admin/indexers");
  for (const choice of [true, false]) {
    await user.click(
      await screen.findByRole("button", { name: "Edit My tracker" }),
    );
    const box = await screen.findByLabelText(BOX);
    expect(box).toBeChecked();
    if (!choice) {
      await user.click(box);
    }
    await user.click(screen.getByRole("button", { name: "Check and save" }));
    await screen.findByText("Saved My tracker.");
  }
  expect(sent).toEqual([
    expect.objectContaining({ use_helper: true, settings: {} }),
    expect.objectContaining({ use_helper: false, settings: {} }),
  ]);
});

it("says that the helper is still at the site", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([tracker]);
  server.use(
    http.post(
      "*/api/v1/indexers/sites/:id/test",
      jsonApi(() => indexerRefusal(409, "indexer_bot_check_running")),
    ),
  );
  signInMockSession();
  renderApp("/admin/indexers");
  await user.click(
    await screen.findByRole("button", { name: "Test My tracker" }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "still at the bot check of this site",
  );
});

it("offers no helper for a site that Bloom reaches in its own way", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([tracker]);
  server.use(
    http.get(
      "*/api/v1/indexers/sites/:id/form",
      jsonApi(() => {
        const form = { ...mockTrackerForm };
        delete form.takes_helper;
        return Response.json(form);
      }),
    ),
  );
  signInMockSession();
  renderApp("/admin/indexers");
  await user.click(
    await screen.findByRole("button", { name: "Edit My tracker" }),
  );
  expect(await screen.findByLabelText("User")).toBeVisible();
  expect(screen.queryByLabelText(BOX)).not.toBeInTheDocument();
});
