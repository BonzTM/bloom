import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type {
  DefinitionUpdate,
  IndexerSite,
} from "../features/indexers/api/indexer-schemas.js";
import { signInMockSession } from "../mocks/handlers.js";
import {
  mockIndexerSite,
  mockTrackerKey,
  setMockIndexerSites,
} from "../mocks/indexer-handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

async function openSite(
  update: Partial<DefinitionUpdate>,
): Promise<HTMLElement> {
  const site: IndexerSite = {
    ...mockIndexerSite,
    protocol: "torznab",
    name: "My tracker",
    address: "https://tracker.example.com/",
    allowed_hosts: [],
    definition: {
      id: "tracker",
      settings: { sort: "big" },
      stored_settings: ["apikey"],
      update: {
        state: "broken",
        version: "ed76c8a",
        source: "https://sets.example.com/set.zip",
        ...update,
      },
    },
  };
  setMockIndexerSites([site]);
  signInMockSession();
  renderApp("/admin/indexers");
  return await screen.findByRole("row", { name: /^My tracker/ });
}

it.each([
  [{ reason: "unauthorized" }, "the site refuses the stored login with it"],
  [
    { reason: "host_not_allowed", host: "new.example.com" },
    "it leads to new.example.com, which you have not allowed",
  ],
  [{ reason: "needs_cookie" }, "does not know the stored cookie with it"],
  [{ reason: "empty" }, "it finds nothing at the site"],
  [{ reason: "a_later_one" }, "the try failed"],
  [{ state: "waiting" }, "Bloom tries a newer definition soon"],
  [
    { state: "waiting", reason: "timeout", next_at: "2027-01-01T12:00:00Z" },
    "the site took too long to answer. Next try:",
  ],
  [{ state: "gone" }, "do not have this site any more"],
  [{ state: "unusable" }, "This version of Bloom cannot use"],
  [{ state: "a_later_one" }, "not in use yet"],
])(
  "says why a site is not on the newest definition: %j",
  async (update, text) => {
    const row = await openSite(update);
    expect(row).toHaveTextContent(text);
    expect(row).toHaveTextContent(
      "version ed76c8a from https://sets.example.com/set.zip",
    );
    // The site itself works, and its key is right.
    expect(row).toHaveTextContent("Works");
    expect(row).not.toHaveTextContent(/Copy it again|Does not work/);
    expect(within(row).queryByRole("button", { name: /^Review/ })).toBeNull();
  },
);

it.each([
  [
    { state: "waiting", reason: "signed_out" },
    "Bloom signs in with it once",
    false,
  ],
  [
    { state: "broken", reason: "login_not_found" },
    "does not find the login that the copy finds",
    true,
  ],
])(
  "offers a review when only that can sign in: %j",
  async (update, text, triesAgain) => {
    const row = await openSite(update);
    expect(row).toHaveTextContent(text);
    expect(within(row).getByRole("button", { name: /^Review/ })).toBeVisible();
    expect(
      within(row).queryAllByRole("button", { name: /^Try again/ }),
    ).toHaveLength(triesAgain ? 1 : 0);
  },
);

it("tries a newer definition again", async () => {
  const row = await openSite({ reason: "malformed" });
  await userEvent.click(
    within(row).getByRole("button", {
      name: "Try again the newer definition of My tracker",
    }),
  );
  await waitFor(() => {
    expect(row).toHaveTextContent("Bloom tries a newer definition soon");
  });
  expect(within(row).queryByRole("button", { name: /^Try again/ })).toBeNull();
});

it("approves a new address with the login of the operator", async () => {
  const user = userEvent.setup();
  const sent: unknown[] = [];
  server.events.on("request:start", ({ request }) => {
    if (request.method === "PUT") {
      void request
        .clone()
        .json()
        .then((body: unknown) => sent.push(body));
    }
  });
  const row = await openSite({
    state: "moved",
    address: "https://moved.example.com/",
  });
  // Both addresses, and the new one is no link.
  expect(row).toHaveTextContent("https://tracker.example.com/");
  expect(row).toHaveTextContent(
    "a newer definition: https://moved.example.com/. Bloom sends",
  );
  expect(within(row).queryByRole("link")).toBeNull();
  expect(row).toHaveTextContent("Bloom sends nothing there before you");
  await user.click(
    within(row).getByRole("button", {
      name: "Review the newer definition of My tracker",
    }),
  );
  expect(
    screen.getByRole("heading", {
      name: "Review the newer definition of My tracker",
    }),
  ).toBeVisible();
  const form = within(
    await screen.findByRole("form", { name: "Change My tracker" }),
  );
  expect(
    form.getByText(/was at https:\/\/tracker\.example\.com\/ and is now at/),
  ).toHaveTextContent("https://moved.example.com/");
  expect(form.getByLabelText("Address")).toHaveValue(
    "https://moved.example.com/",
  );
  expect(form.queryByText(/One is stored/)).toBeNull();
  await user.click(form.getByRole("button", { name: "Check and save" }));
  expect(form.getByLabelText("API key")).toHaveFocus();
  expect(sent).toHaveLength(0);
  await user.type(form.getByLabelText("API key"), mockTrackerKey);
  await user.click(form.getByRole("button", { name: "Check and save" }));
  expect(await screen.findByText("Saved My tracker.")).toBeVisible();
  expect(sent).toEqual([
    expect.objectContaining({
      address: "https://moved.example.com/",
      definition_checksum: "checksum-2",
      settings: { apikey: mockTrackerKey },
    }),
  ]);
});

it("keeps the address of a site whose newer definition asks for more", async () => {
  const user = userEvent.setup();
  const row = await openSite({ state: "settings" });
  await user.click(
    within(row).getByRole("button", {
      name: "Review the newer definition of My tracker",
    }),
  );
  const form = within(
    await screen.findByRole("form", { name: "Change My tracker" }),
  );
  expect(form.getByLabelText("Address")).toHaveValue(
    "https://tracker.example.com/",
  );
  expect(form.queryByText(/is now at/)).toBeNull();
  expect(form.getByText(/One is stored/)).toBeVisible();
});
