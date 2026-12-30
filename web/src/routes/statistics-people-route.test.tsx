import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import {
  envelope,
  jsonApi,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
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
