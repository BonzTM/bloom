import { beforeEach, expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";

// An account that may read everyone's statistics but not the settings. The
// list of media servers and the names of their libraries belong to the settings.
beforeEach(() => {
  setMockPermissions(["stats.read.all"]);
  signInMockSession();
});

function serveNoWatchedLibrary(): void {
  server.use(
    http.get("*/api/v1/stats/libraries", () =>
      HttpResponse.json({
        window: {
          days: 1,
          bucket: "day",
          start: "2026-09-23T00:00:00Z",
          end: "2026-09-24T00:00:00Z",
          media_server_id: "",
          time_zone: "UTC",
        },
        items: [],
      }),
    ),
  );
}

it("opens a library without admin.settings", async () => {
  renderApp(`/admin/libraries/${CABIN}/lib-movies`);
  expect(
    await screen.findByRole("heading", { name: "Movies", level: 1 }),
  ).toBeVisible();
  const newest = await screen.findByRole("figure", { name: "Newest items" });
  expect(within(newest).getAllByRole("listitem")).not.toHaveLength(0);
});

it("shows the growth of a library without admin.settings", async () => {
  renderApp(`/admin/libraries/${CABIN}/lib-movies`);
  expect(await screen.findByRole("heading", { name: "Growth" })).toBeVisible();
});

it("opens a library that nobody has watched, whose name is unknown", async () => {
  serveNoWatchedLibrary();
  renderApp(`/admin/libraries/${CABIN}/lib-movies`);
  expect(
    await screen.findByRole("heading", { name: "Library lib-movi", level: 1 }),
  ).toBeVisible();
  expect(
    await screen.findByRole("figure", { name: "Newest items" }),
  ).toBeVisible();
});

it("lists the libraries without admin.settings, and offers no sync", async () => {
  renderApp("/admin/libraries");
  const cabin = await screen.findByRole("list", { name: "Libraries on Cabin" });
  const movies = within(cabin).getByRole("link", { name: "Movies" });
  expect(movies).toHaveAttribute(
    "href",
    `/admin/libraries/${CABIN}/lib-movies`,
  );
  expect(movies.closest("li")).toHaveTextContent("Movies3");
  expect(screen.queryByRole("button", { name: /Sync now/ })).toBeNull();
});

// The report of libraries holds the 50 most played ones, so a server can be
// missing there. The report of people still names it.
it("lists the libraries of a server whose libraries are not in the report", async () => {
  serveNoWatchedLibrary();
  renderApp("/admin/libraries");
  const cabin = await screen.findByRole("list", { name: "Libraries on Cabin" });
  expect(
    within(cabin).getByRole("link", { name: "Library lib-movi" }),
  ).toHaveAttribute("href", `/admin/libraries/${CABIN}/lib-movies`);
});

it("says why no library is listed when nobody has watched anything", async () => {
  serveNoWatchedLibrary();
  renderApp("/admin/libraries");
  expect(
    await screen.findByText(
      "The libraries of a media server are listed once somebody has watched something on it.",
    ),
  ).toBeVisible();
});

it("opens an item without admin.settings", async () => {
  renderApp(`/admin/libraries/${CABIN}/items/i-4`);
  expect(
    await screen.findByRole("heading", { name: "Ronin (1998)", level: 1 }),
  ).toBeVisible();
});
