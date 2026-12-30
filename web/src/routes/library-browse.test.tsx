import { expect, it } from "@jest/globals";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  mockCatalogItems,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { server } from "../test/server.js";
import { renderApp } from "../test/render-app.js";

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";
const SHOWS = `/admin/libraries/${CABIN}/lib-shows`;
const MOVIES = `/admin/libraries/${CABIN}/lib-movies`;

async function names(figure: string): Promise<(string | null)[]> {
  const found = await screen.findByRole("figure", { name: figure });
  return within(found)
    .queryAllByRole("link")
    .map((link) => link.querySelector(".tile-name")?.textContent ?? null);
}

it("shows only series by default, and episodes or every item on request", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(SHOWS);
  expect(await names("Items by name")).toEqual([
    "Old Harbor (2014)",
    "The Arrival (2021)",
  ]);
  await screen.findByRole("option", { name: "Episodes" });
  await user.selectOptions(screen.getByLabelText("Item type"), "Episodes");
  await waitFor(async () => {
    expect(await names("Items by name")).toHaveLength(3);
  });
  await user.selectOptions(screen.getByLabelText("Item type"), "Every item");
  await waitFor(async () => {
    expect(await names("Items by name")).toHaveLength(7);
  });
});

it("searches by name, says when nothing matches, and clears", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(MOVIES);
  await user.type(await screen.findByLabelText("Name"), "HEA{Enter}");
  await waitFor(async () => {
    expect(await names("Items by name")).toEqual(["Heat (1995)"]);
  });
  await user.clear(screen.getByLabelText("Name"));
  await user.type(screen.getByLabelText("Name"), "zzz{Enter}");
  expect(
    await screen.findByText("Nothing here has “zzz” in its name."),
  ).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Clear" }));
  await waitFor(async () => {
    expect(await names("Items by name")).toHaveLength(3);
  });
});

it("reads the whole view from the address", async () => {
  signInMockSession();
  renderApp(`${MOVIES}?removed=1&sort=plays&stale=365`);
  expect(await names("Items by plays")).toEqual(["Night Train (1959)"]);
  expect(screen.getByLabelText("Availability")).toHaveValue("removed");
  expect(screen.getByLabelText("Order")).toHaveValue("desc");
  expect(
    screen.getByRole("heading", { name: "Not played in 365 days" }),
  ).toBeVisible();
});

it("changes the stale window and says how a series counts", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(SHOWS);
  expect(await names("Never or long unplayed")).toEqual(["Old Harbor (2014)"]);
  expect(
    screen.getByText("A series counts as played when any of its episodes was."),
  ).toBeVisible();
  await user.selectOptions(screen.getByLabelText("No play for"), "180 days");
  expect(
    await screen.findByText(
      "Every title here was played in the last 180 days.",
    ),
  ).toBeVisible();
});

it("lists a series' seasons and a season's episodes with their plays", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(`/admin/libraries/${CABIN}/items/s-1`);
  const seasons = await screen.findByRole("list", { name: "Seasons" });
  const [first, second] = within(seasons).getAllByRole("listitem");
  expect(first).toHaveTextContent("Season 114 playsLast played Sep 23, 2026");
  expect(second).toHaveTextContent("Season 20 playsNever played");
  await user.click(within(seasons).getByRole("link", { name: /Season 1/ }));
  expect(
    await screen.findByRole("heading", { name: "The Arrival · Season 1" }),
  ).toBeVisible();
  const episodes = await screen.findByRole("list", { name: "Episodes" });
  expect(within(episodes).getAllByRole("listitem")).toHaveLength(2);
  expect(
    within(episodes).getByRole("link", { name: /^1\. Pilot/ }),
  ).toHaveAttribute("href", `/admin/libraries/${CABIN}/items/e-1`);
});

it("shows no children for a movie, and links an episode to its season", async () => {
  signInMockSession();
  const { unmount } = renderApp(`/admin/libraries/${CABIN}/items/i-9`);
  await screen.findByRole("heading", { name: "Heat (1995)" });
  expect(screen.queryByRole("heading", { name: "Episodes" })).toBeNull();
  expect(screen.queryByRole("heading", { name: "Seasons" })).toBeNull();
  unmount();
  renderApp(`/admin/libraries/${CABIN}/items/e-1`);
  expect(await screen.findByRole("link", { name: "Season 1" })).toHaveAttribute(
    "href",
    `/admin/libraries/${CABIN}/items/se-1`,
  );
});

it("explains a failed list of seasons and recovers on retry", async () => {
  const user = userEvent.setup();
  signInMockSession();
  let failing = true;
  server.use(
    http.get("*/api/v1/media-servers/:id/items/:itemId/children", () =>
      failing
        ? HttpResponse.json(
            { error: "internal", message: "failed", request_id: "r" },
            { status: 500 },
          )
        : HttpResponse.json({
            items: mockCatalogItems.filter((item) => item.item_id === "se-1"),
            limit: 50,
            next_cursor: "",
          }),
    ),
  );
  renderApp(`/admin/libraries/${CABIN}/items/s-1`);
  expect(
    await screen.findByText("The seasons could not be loaded."),
  ).toBeVisible();
  failing = false;
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByRole("list", { name: "Seasons" })).toBeVisible();
});

it("shows viewers, the last play, and an icon when a library has no artwork", async () => {
  signInMockSession();
  renderApp("/admin/libraries");
  const cabin = await screen.findByRole("list", { name: "Libraries on Cabin" });
  const movies = within(cabin)
    .getByRole("link", { name: "Movies" })
    .closest("li");
  expect(movies).toHaveTextContent("Viewers2");
  expect(movies).toHaveTextContent("Last playedSep 22, 2026");
  const art = movies?.querySelector("img");
  expect(art?.getAttribute("src")).toContain("/items/lib-movies/image");
  if (art) {
    fireEvent.error(art);
  }
  expect(movies?.querySelector("svg.library-icon")).not.toBeNull();
});

it("links statistics titles to their item page", async () => {
  signInMockSession();
  renderApp("/admin/statistics");
  const series = await screen.findByRole("figure", {
    name: "Most watched series",
  });
  const link = within(series).getByRole("link", { name: /The Arrival/ });
  expect(link).toHaveAttribute("href", `/admin/libraries/${CABIN}/items/s-1`);
  expect(link.querySelector("img")?.getAttribute("src")).toContain(
    "/items/s-1/image",
  );
});

it("does not link titles for an account that cannot open the library", async () => {
  setMockPermissions(["stats.read.own"]);
  signInMockSession();
  renderApp("/statistics");
  const movies = await screen.findByRole("figure", {
    name: "Most watched movies",
  });
  expect(within(movies).getAllByRole("listitem").length).toBeGreaterThan(0);
  expect(within(movies).queryByRole("link")).toBeNull();
});
