import { expect, it } from "@jest/globals";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import {
  envelope,
  jsonApi,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { openArea } from "../test/navigation.js";
import { server } from "../test/server.js";

async function openStatistics(): Promise<void> {
  signInMockSession();
  renderApp("/admin/statistics");
  await screen.findByRole("heading", { name: "Statistics", level: 1 });
}

it("offers statistics from the sidebar", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp();
  await openArea(user, "Statistics");
  expect(
    await screen.findByRole("heading", { name: "Statistics", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Statistics | Bloom");
});

it("refuses the page without stats.read.all", async () => {
  setMockPermissions(["admin.roles"]);
  signInMockSession();
  renderApp("/admin/statistics");
  expect(
    await screen.findByRole("heading", { name: "Access denied" }),
  ).toBeVisible();
});

it("shows totals, rankings, breakdowns, and charts for the window", async () => {
  await openStatistics();
  const totals = await screen.findByRole("list", { name: "Totals" });
  expect(totals).toHaveTextContent("Plays23");
  expect(totals).toHaveTextContent("Watch time29h 2m");
  expect(totals).toHaveTextContent("People2");
  expect(
    tileFor(
      screen.getByRole("figure", { name: "Most watched movies" }),
      "Ronin",
    ),
  ).toHaveTextContent("6 plays");
  expect(
    tileFor(
      screen.getByRole("figure", { name: "Most watched series" }),
      "The Arrival",
    ),
  ).toHaveTextContent("14 plays");
  expect(
    tileFor(
      screen.getByRole("figure", { name: "Most active people" }),
      "alice",
    ),
  ).toHaveTextContent("18h 2m · 17 plays");
  expect(
    tileFor(
      await screen.findByRole("figure", { name: "Most popular movies" }),
      "Heat",
    ),
  ).toHaveTextContent("2 people");
  expect(
    within(
      screen.getByRole("figure", { name: "Most popular movies" }),
    ).getAllByRole("listitem")[0],
  ).toHaveTextContent("Heat");
  expect(
    within(screen.getByRole("figure", { name: "Play methods" })).getByRole(
      "row",
      { name: /^Direct play / },
    ),
  ).toHaveTextContent("20");
  expect(
    await screen.findByRole("figure", { name: "Plays per day" }),
  ).toBeVisible();
  expect(
    within(
      await screen.findByRole("figure", { name: "Plays by hour" }),
    ).getByRole("row", { name: /^21:00 / }),
  ).toHaveTextContent("12");
  expect(
    within(screen.getByRole("figure", { name: "Plays by weekday" })).getByRole(
      "row",
      { name: /^Sat / },
    ),
  ).toHaveTextContent("9");
});

it("links each active person to their own dashboard", async () => {
  await openStatistics();
  const people = await screen.findByRole("list", {
    name: "People with statistics",
  });
  expect(within(people).getByRole("link", { name: "alice" })).toHaveAttribute(
    "href",
    "/admin/statistics/users/3d7f1a2b-0000-4000-8000-000000000001/u-alice",
  );
});

it("recomputes for a different window and says which zone applies", async () => {
  const user = userEvent.setup();
  const requested: string[] = [];
  server.use(
    http.get(
      "*/api/v1/stats/daily",
      jsonApi(({ request }) => {
        requested.push(new URL(request.url).search);
        return undefined;
      }),
    ),
  );
  await openStatistics();
  await screen.findByRole("figure", { name: "Plays per day" });
  expect(screen.getByText(/Days and hours in /)).toBeVisible();

  await user.selectOptions(screen.getByLabelText("Window"), "Last 7 days");

  const daily = await screen.findByRole("figure", { name: "Plays per day" });
  expect(
    await within(daily).findAllByRole("row", { name: /^Sep \d+, 2026/ }),
  ).toHaveLength(7);
  expect(requested.some((q) => q.includes("days=7"))).toBe(true);
  expect(requested.every((q) => /tz=[^&]+/.test(q))).toBe(true);
});

it("switches the charts over time to watch time", async () => {
  const user = userEvent.setup();
  await openStatistics();
  await screen.findByRole("figure", { name: "Plays by weekday" });
  await user.click(screen.getByRole("radio", { name: "Watch time" }));
  expect(
    screen.getByRole("figure", { name: "Watch time per day" }),
  ).toBeVisible();
  expect(
    screen.getByRole("figure", { name: "Watch time by hour" }),
  ).toBeVisible();
  expect(
    within(
      screen.getByRole("figure", { name: "Watch time by weekday" }),
    ).getByRole("row", { name: /^Sat / }),
  ).toHaveTextContent("9h");
});

it("charts all time by week and admits what the peak cannot see", async () => {
  const user = userEvent.setup();
  await openStatistics();
  expect(
    await screen.findByRole("figure", { name: "Most streams at once per day" }),
  ).toBeVisible();
  expect(screen.queryByText(/missing from this chart/)).toBeNull();
  await user.selectOptions(screen.getByLabelText("Window"), "All time");
  expect(
    await screen.findByRole("figure", { name: "Plays per week" }),
  ).toBeVisible();
  expect(
    await screen.findByText(/^1,240 watches in this window, such as imported/),
  ).toBeVisible();
});

it("asks for a custom range once both days are usable", async () => {
  const requested: string[] = [];
  server.use(
    http.get(
      "*/api/v1/stats/daily",
      jsonApi(({ request }) => {
        requested.push(new URL(request.url).search);
        return undefined;
      }),
    ),
  );
  const user = userEvent.setup();
  await openStatistics();
  await user.selectOptions(screen.getByLabelText("Window"), "Custom range");
  fireEvent.change(screen.getByLabelText("First day"), {
    target: { value: "2026-01-05" },
  });
  const asked = requested.length;
  fireEvent.change(screen.getByLabelText("Last day"), {
    target: { value: "2026-01-01" },
  });
  expect(screen.getByRole("alert")).toHaveTextContent(
    "The last day must not be before the first day.",
  );
  fireEvent.change(screen.getByLabelText("Last day"), {
    target: { value: "2026-01-11" },
  });
  await waitFor(() => {
    expect(requested.slice(asked).at(-1)).toContain(
      "from=2026-01-05&to=2026-01-11",
    );
  });
  expect(requested.some((query) => query.includes("to=2026-01-01"))).toBe(
    false,
  );
  expect(requested.at(-1)).not.toContain("days=");
});

it("leads from a transcode reason to the watches behind it", async () => {
  await openStatistics();
  const reasons = await screen.findByRole("figure", {
    name: "Why streams are transcoded",
  });
  const link = within(reasons).getByRole("link", {
    name: "audio codec not supported",
  });
  expect(link).toHaveAttribute(
    "href",
    expect.stringMatching(
      /^\/admin\/activity\?reason=AudioCodecNotSupported&after=/,
    ),
  );
  expect(
    within(screen.getByRole("figure", { name: "Most played music" })).getByRole(
      "link",
      { name: "So What" },
    ),
  ).toBeVisible();
});

it("offers a retry when one report fails", async () => {
  const user = userEvent.setup();
  let failing = true;
  server.use(
    http.get(
      "*/api/v1/stats/patterns",
      jsonApi(() => (failing ? envelope(500, "internal", "boom") : undefined)),
    ),
  );
  await openStatistics();
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Patterns could not be loaded.",
  );
  expect(await screen.findByRole("list", { name: "Totals" })).toBeVisible();
  failing = false;
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(
    await screen.findByRole("figure", { name: "Plays by weekday" }),
  ).toBeVisible();
});

it("ranks libraries and groups watches without a known library", async () => {
  await openStatistics();
  const chart = await screen.findByRole("figure", {
    name: "Most watched libraries",
  });
  expect(tileFor(chart, "Movies")).toHaveTextContent("Plays12");
  expect(tileFor(chart, "Unknown library")).toHaveTextContent("Plays3");
});

it("filters every report by one library and clears it when the server changes", async () => {
  const user = userEvent.setup();
  const requested: string[] = [];
  server.use(
    http.get(
      "*/api/v1/stats/daily",
      jsonApi(({ request }) => {
        requested.push(new URL(request.url).search);
        return undefined;
      }),
    ),
  );
  await openStatistics();
  const library = await screen.findByLabelText("Library");
  expect(
    within(library).queryByRole("option", { name: "Unknown library" }),
  ).not.toBeInTheDocument();

  await user.selectOptions(library, "Shows");

  expect(await screen.findByLabelText("Server")).toHaveDisplayValue(
    "Living room",
  );
  await screen.findByRole("figure", { name: "Plays per day" });
  const filtered = requested.find((q) => q.includes("library_id=lib-shows"));
  expect(filtered).toContain(
    "media_server_id=3d7f1a2b-0000-4000-8000-000000000002",
  );

  await user.selectOptions(screen.getByLabelText("Server"), "All servers");

  expect(screen.getByLabelText("Library")).toHaveDisplayValue("All libraries");
  expect(screen.getByLabelText("Server")).toHaveDisplayValue("All servers");
});

// The tile or card that names a title, person, or library.
function tileFor(figure: HTMLElement, name: string): HTMLElement {
  const item = within(figure).getByText(name).closest("li");
  if (item === null) {
    throw new Error(`no tile named ${name}`);
  }
  return item;
}
