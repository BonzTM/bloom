import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { signInMockSession } from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";
const MOVIES = `/admin/libraries/${CABIN}/lib-movies`;
const GROWTH = "*/api/v1/media-servers/:id/libraries/:libraryId/growth";

function serveGrowth(
  recordedFrom: string | null,
  items: readonly unknown[],
  bucket: "day" | "week" = "day",
): URL[] {
  const asked: URL[] = [];
  server.use(
    http.get(GROWTH, ({ request }) => {
      asked.push(new URL(request.url));
      return HttpResponse.json({
        window: {
          days: 4,
          bucket,
          start: "2026-03-02T00:00:00Z",
          end: "2026-03-06T00:00:00Z",
          media_server_id: CABIN,
          time_zone: "UTC",
        },
        recorded_from: recordedFrom,
        items,
      });
    }),
  );
  return asked;
}

async function rows(figure: string): Promise<string[]> {
  const found = await screen.findByRole("figure", { name: figure });
  return within(found)
    .queryAllByRole("row", { hidden: true })
    .slice(1)
    .map((row) => row.textContent);
}

it("AC-11 shows totals per day, and additions only before the record", async () => {
  signInMockSession();
  serveGrowth("2026-03-03T09:00:00Z", [
    { date: "2026-03-02", total: null, added: 4, removed: null },
    { date: "2026-03-03", total: 12, added: 2, removed: 0 },
    { date: "2026-03-04", total: 11, added: 0, removed: 1 },
    { date: "2026-03-05", total: 12, added: 1, removed: 0 },
  ]);
  renderApp(MOVIES);
  expect(await rows("Titles at the end of each day")).toEqual([
    "Mar 3, 202612",
    "Mar 4, 202611",
    "Mar 5, 202612",
  ]);
  expect(await rows("Titles added per day")).toEqual([
    "Mar 2, 20264",
    "Mar 3, 20262",
    "Mar 4, 20260",
    "Mar 5, 20261",
  ]);
  expect(await rows("Titles removed per day")).toHaveLength(3);
  expect(
    screen.getByText(
      "Bloom has recorded this library since Mar 3, 2026. Earlier days show additions only.",
    ),
  ).toBeVisible();
});

it("names the upgrade when its own week already has a total", async () => {
  signInMockSession();
  serveGrowth(
    "2026-03-05T09:00:00Z",
    [{ date: "2026-03-02", total: 12, added: 2, removed: 0 }],
    "week",
  );
  renderApp(MOVIES);
  expect(await rows("Titles at the end of each week")).toHaveLength(1);
  expect(
    screen.getByText(/since Mar 5, 2026\. Earlier days show additions only\./),
  ).toBeVisible();
});

it("says that totals wait for the first sync, and shows additions", async () => {
  signInMockSession();
  serveGrowth(null, [
    { date: "2026-03-02", total: null, added: 3, removed: null },
  ]);
  renderApp(MOVIES);
  expect(
    await screen.findByText(
      "Totals start when the next catalog sync of this library completes. Until then, this shows additions only.",
    ),
  ).toBeVisible();
  expect(await rows("Titles added per day")).toEqual(["Mar 2, 20263"]);
});

it("says nothing about earlier days when every day is recorded", async () => {
  signInMockSession();
  serveGrowth("2026-03-01T09:00:00Z", [
    { date: "2026-03-02", total: 12, added: 0, removed: 0 },
  ]);
  renderApp(MOVIES);
  await rows("Titles at the end of each day");
  expect(screen.queryByText(/additions only/)).toBeNull();
});

it("asks again for the chosen window", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const asked = serveGrowth(null, []);
  renderApp(MOVIES);
  const growth = await screen.findByRole("region", { name: "Growth" });
  expect(await within(growth).findAllByRole("figure")).toHaveLength(3);
  await user.selectOptions(within(growth).getByLabelText("Window"), "90");
  await within(growth).findAllByRole("figure");
  expect(asked.map((url) => url.searchParams.get("days"))).toEqual([
    "30",
    "90",
  ]);
  expect(asked[0]?.searchParams.get("tz")).not.toBeNull();
});

it("offers a retry when growth cannot be loaded", async () => {
  signInMockSession();
  server.use(http.get(GROWTH, () => HttpResponse.json({}, { status: 500 })));
  renderApp(MOVIES);
  expect(await screen.findByText("Growth could not be loaded.")).toBeVisible();
});
