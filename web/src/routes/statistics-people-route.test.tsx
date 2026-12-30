import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  envelope,
  jsonApi,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { PERSON_SAM } from "../mocks/people-handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const CAPTION = "Everyone with a watch in this window";

function names(table: HTMLElement): (string | null)[] {
  return within(table)
    .getAllByRole("rowheader")
    .map((cell) => cell.textContent);
}

it("lists everyone with their latest watch, reached from statistics", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/statistics");
  await user.click(await screen.findByRole("link", { name: "See everyone" }));
  const table = await screen.findByRole("table", { name: CAPTION });
  expect(names(table)).toEqual(["alice", "bob"]);
  const alice = within(table).getByRole("row", { name: /^alice/ });
  expect(alice).toHaveTextContent("18h 2m");
  expect(within(alice).getByRole("link", { name: "alice" })).toHaveAttribute(
    "href",
    "/admin/statistics/users/3d7f1a2b-0000-4000-8000-000000000001/u-alice",
  );
  expect(
    within(alice).getByRole("link", { name: "Fringe · The Arrival" }),
  ).toBeVisible();
});

it("sorts by a column and turns the order around on a second press", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/statistics/people");
  const table = await screen.findByRole("table", { name: CAPTION });
  await user.click(within(table).getByRole("button", { name: "Last client" }));
  expect(names(table)).toEqual(["bob", "alice"]);
  const header = within(table).getByRole("columnheader", {
    name: "Last client",
  });
  expect(header).toHaveAttribute("aria-sort", "ascending");
  await user.click(within(table).getByRole("button", { name: "Last client" }));
  expect(names(table)).toEqual(["alice", "bob"]);
  expect(header).toHaveAttribute("aria-sort", "descending");
});

it("explains a failed load and recovers", async () => {
  const user = userEvent.setup();
  signInMockSession();
  server.use(
    http.get(
      "*/api/v1/stats/users",
      jsonApi(() => envelope(500, "internal", "boom")),
    ),
  );
  renderApp("/admin/statistics/people");
  expect(
    await screen.findByText("The people could not be loaded."),
  ).toBeVisible();
  server.resetHandlers();
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByRole("table", { name: CAPTION })).toBeVisible();
});

it("refuses the page without stats.read.all", async () => {
  setMockPermissions(["stats.read.own"]);
  signInMockSession();
  renderApp("/admin/statistics/people");
  expect(
    await screen.findByRole("heading", { name: "Access denied", level: 1 }),
  ).toBeVisible();
});

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";

// The shared answer, with ids a media server really uses.
async function useRealIds(): Promise<void> {
  const shared = await fetch("http://localhost/api/v1/stats/users", {
    headers: { accept: "application/json" },
  });
  const body = (await shared.text()).replaceAll("u-alice", PERSON_SAM);
  server.use(
    http.get(
      "*/api/v1/stats/users",
      jsonApi(() =>
        HttpResponse.text(body, {
          headers: { "content-type": "application/json" },
        }),
      ),
    ),
  );
}

it("leads from statistics to a person's access and back", async () => {
  const user = userEvent.setup();
  signInMockSession();
  await useRealIds();
  renderApp("/admin/statistics/people");
  expect(
    await screen.findByRole("heading", {
      name: "Everyone's statistics",
      level: 1,
    }),
  ).toBeVisible();
  const table = await screen.findByRole("table", { name: CAPTION });
  expect(
    within(table).getByRole("link", { name: "Manage alice" }),
  ).toHaveAttribute("href", `/admin/people/${CABIN}/${PERSON_SAM}`);
  // An imported id that no media-server user has leads nowhere.
  expect(
    within(table).queryByRole("link", { name: "Manage bob" }),
  ).not.toBeInTheDocument();

  await user.click(screen.getByRole("link", { name: "Manage people" }));
  expect(
    await screen.findByRole("heading", { name: "People", level: 1 }),
  ).toBeVisible();
  await user.click(
    await screen.findByRole("link", { name: "Everyone's statistics" }),
  );
  expect(await screen.findByRole("table", { name: CAPTION })).toBeVisible();
});

it("offers no management without users.manage", async () => {
  setMockPermissions(["stats.read.all"]);
  signInMockSession();
  await useRealIds();
  renderApp("/admin/statistics/people");
  await screen.findByRole("table", { name: CAPTION });
  expect(
    screen.queryByRole("link", { name: /^Manage/ }),
  ).not.toBeInTheDocument();
});
