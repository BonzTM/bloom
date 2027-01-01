import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  jest,
} from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import type {
  Calendar,
  CalendarEntry,
} from "../features/requests/api/calendar-schemas.js";
import { describeRelease } from "../features/requests/components/calendar-days.js";
import {
  mockCalendar,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const NOW = new Date(2027, 2, 10, 22, 30).getTime();

function movie(
  day: string,
  release_type: CalendarEntry["release_type"] = "digital",
  provider_id = "949",
  title = "Heat",
): CalendarEntry {
  return {
    day,
    release_type,
    kind: "movie",
    provider_id,
    title,
    poster_path: "",
    episode: null,
  };
}

function episode(
  day: string,
  season: number,
  number: number,
  name = "",
): CalendarEntry {
  return {
    day,
    release_type: "episode",
    kind: "series",
    provider_id: "1399",
    title: "Show",
    poster_path: "",
    episode: { season_number: season, episode_number: number, name },
  };
}

// Serves these dates and returns the ranges that the page asked for.
function serve(change: Partial<Calendar>): string[] {
  const ranges: string[] = [];
  server.use(
    http.get("*/api/v1/calendar", ({ request }) => {
      const query = new URL(request.url).searchParams;
      const from = query.get("from") ?? "";
      const to = query.get("to") ?? "";
      ranges.push(`${from} ${to}`);
      const all = { ...mockCalendar(), ...change };
      return HttpResponse.json({
        ...all,
        items: all.items.filter((item) => item.day >= from && item.day <= to),
      });
    }),
  );
  return ranges;
}

function day(name: string) {
  const found = screen.getByRole("heading", { level: 3, name }).closest("li");
  if (found === null) {
    throw new Error(`no day ${name}`);
  }
  return within(found);
}

beforeEach(() => {
  jest.useFakeTimers({
    now: NOW,
    doNotFake: [
      "setTimeout",
      "setInterval",
      "clearTimeout",
      "clearInterval",
      "queueMicrotask",
      "nextTick",
      "setImmediate",
      "performance",
    ],
  });
  setMockPermissions(["requests.create", "requests.read.own"]);
  signInMockSession();
});

afterEach(() => {
  jest.useRealTimers();
});

describe("OP-3 calendar", () => {
  it("shows each date on its day, with its kind and a link to the title", async () => {
    const ranges = serve({
      items: [
        movie("2027-03-01", "theatrical"),
        episode("2027-03-10", 2, 3, "The Return"),
        episode("2027-03-10", 0, 1, "Reunion"),
        movie("2027-03-31", "physical"),
      ],
    });
    renderApp("/calendar");
    expect(
      await screen.findByRole("heading", { name: "Mar 2027" }),
    ).toBeVisible();
    const first = await screen.findByRole("heading", {
      level: 3,
      name: "Monday, March 1",
    });
    expect(first).toBeVisible();
    expect(
      day("Monday, March 1").getByRole("link", { name: "Heat Theatrical" }),
    ).toHaveAttribute("href", "/requests/movies/949");
    const today = day("Wednesday, March 10, today");
    expect(
      today.getByRole("link", { name: "Show S2 E3 · The Return" }),
    ).toHaveAttribute("href", "/requests/series/1399");
    expect(
      today.getByRole("link", { name: "Show Special 1 · Reunion" }),
    ).toBeVisible();
    expect(
      day("Wednesday, March 31").getByRole("link", { name: "Heat Physical" }),
    ).toBeVisible();
    expect(ranges.at(0)).toBe("2027-03-01 2027-03-31");
  });

  it("goes from month to month with the keyboard", async () => {
    const user = userEvent.setup();
    const ranges = serve({ items: [movie("2027-03-20"), movie("2027-04-02")] });
    const { router } = renderApp("/calendar");
    await screen.findByRole("heading", {
      level: 3,
      name: "Saturday, March 20",
    });
    const next = screen.getByRole("link", { name: /^Next.*Apr 2027$/ });
    next.focus();
    await user.keyboard("{Enter}");
    expect(
      await screen.findByRole("heading", { level: 3, name: "Friday, April 2" }),
    ).toBeVisible();
    expect(screen.getByRole("heading", { name: "Apr 2027" })).toBeVisible();
    expect(router.state.location.search).toBe("?month=2027-04");
    expect(next).toHaveFocus();
    await user.keyboard("{Shift>}{Tab}{Tab}{/Shift}{Enter}");
    expect(
      await screen.findByRole("heading", {
        level: 3,
        name: "Saturday, March 20",
      }),
    ).toBeVisible();
    expect(ranges).toEqual(
      expect.arrayContaining([
        "2027-03-01 2027-03-31",
        "2027-04-01 2027-04-30",
      ]),
    );
  });

  it("says that a month is empty", async () => {
    serve({});
    renderApp("/calendar?month=2027-06");
    expect(
      await screen.findByText(
        "Nothing that you can see comes out in Jun 2027 so far.",
      ),
    ).toBeVisible();
    expect(screen.queryByRole("list", { name: "" })?.className ?? "").not.toBe(
      "calendar-days",
    );
  });

  it("says that old months are gone", async () => {
    serve({});
    renderApp("/calendar?month=2026-06");
    expect(
      await screen.findByText(/It keeps past dates for about two months/),
    ).toBeVisible();
  });

  it("says how old the dates are, and how many titles are left out or skipped", async () => {
    serve({ items: [movie("2027-03-20")], left_out: 1, skipped: 2 });
    renderApp("/calendar");
    expect(await screen.findByText(/^Dates from TMDB, read/)).toHaveTextContent(
      "1 min ago",
    );
    expect(screen.getByText(/^1 title is left out/)).toBeVisible();
    expect(screen.getByText(/^2 titles are skipped/)).toBeVisible();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("warns about dates that are older than a day", async () => {
    serve({
      items: [movie("2027-03-20")],
      read_at: new Date(NOW - 50 * 3_600_000).toISOString(),
    });
    renderApp("/calendar");
    expect(
      await screen.findByText(/These dates are older than a day/),
    ).toHaveRole("alert");
    expect(screen.getByText(/^Dates from TMDB, read/)).toHaveTextContent(
      "2 days ago",
    );
    expect(screen.getByRole("link", { name: "Heat Digital" })).toBeVisible();
  });

  it("keeps the dates while TMDB is away", async () => {
    serve({ items: [movie("2027-03-20")], failure: "unavailable" });
    renderApp("/calendar");
    expect(await screen.findByText(/TMDB does not answer/)).toHaveRole("alert");
    expect(screen.getByRole("link", { name: "Heat Digital" })).toBeVisible();
    expect(
      screen.queryByRole("link", { name: "Check the TMDB token" }),
    ).not.toBeInTheDocument();
  });

  it.each([
    ["not_configured", /Bloom has no TMDB token/],
    ["unauthorized", /TMDB refuses the token/],
  ] as const)(
    "names the reason %s, and only an administrator can repair it",
    async (failure, reason) => {
      serve({ read_at: null, failure });
      const member = renderApp("/calendar");
      expect(await screen.findByText(reason)).toHaveRole("alert");
      expect(
        screen.getByText("Bloom has not read any release dates yet."),
      ).toBeVisible();
      expect(
        screen.queryByRole("link", { name: "Check the TMDB token" }),
      ).not.toBeInTheDocument();
      member.unmount();
      setMockPermissions(["requests.create", "admin.settings"]);
      renderApp("/calendar");
      expect(
        await screen.findByRole("link", { name: "Check the TMDB token" }),
      ).toHaveAttribute("href", "/admin/request-profiles");
    },
  );

  it("shows four releases of a full day, and the rest on demand", async () => {
    const user = userEvent.setup();
    serve({
      items: Array.from({ length: 6 }, (_, index) =>
        movie(
          "2027-03-12",
          "digital",
          String(index + 1),
          `Film ${String(index + 1)}`,
        ),
      ),
    });
    renderApp("/calendar");
    const more = await screen.findByRole("button", {
      name: "Show 2 more on Friday, March 12",
    });
    expect(day("Friday, March 12").getAllByRole("link")).toHaveLength(4);
    await user.click(more);
    expect(day("Friday, March 12").getAllByRole("link")).toHaveLength(6);
    expect(more).toHaveAttribute("aria-expanded", "true");
  });

  it("offers a retry when the calendar cannot be loaded", async () => {
    const user = userEvent.setup();
    server.use(
      http.get(
        "*/api/v1/calendar",
        () =>
          HttpResponse.json(
            { code: "internal", message: "x", request_id: "r" },
            { status: 500 },
          ),
        { once: true },
      ),
    );
    renderApp("/calendar");
    expect(
      await screen.findByText("The calendar could not be loaded."),
    ).toHaveRole("alert");
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText(/^Nothing that you can see/)).toBeVisible();
  });
});

describe("OP-4 calendar", () => {
  it("refuses a person who may not browse, and shows no menu entry", async () => {
    setMockPermissions(["stats.read.own"]);
    const ranges = serve({});
    renderApp("/calendar");
    expect(
      await screen.findByRole("heading", { name: "Access denied" }),
    ).toBeVisible();
    expect(
      screen.queryByRole("link", { name: "Calendar" }),
    ).not.toBeInTheDocument();
    expect(ranges).toEqual([]);
  });

  it("shows titles without links to a person who may not open them", async () => {
    setMockPermissions(["requests.read.own"]);
    serve({ items: [movie("2027-03-01")] });
    renderApp("/calendar");
    expect(await screen.findByText("Heat")).toBeVisible();
    expect(screen.queryByRole("link", { name: /Heat/ })).toBeNull();
  });

  it("has a menu entry for everybody else", async () => {
    setMockPermissions(["requests.read.own"]);
    renderApp("/calendar");
    await waitFor(() => {
      expect(screen.getByRole("link", { name: "Calendar" })).toHaveAttribute(
        "aria-current",
        "page",
      );
    });
  });
});

describe("describeRelease", () => {
  it.each([
    [episode("2027-03-01", 2, 3), "S2 E3"],
    [episode("2027-03-01", 0, 4), "Special 4"],
    [movie("2027-03-01", "theatrical_limited"), "Limited theatrical"],
  ])("describes %#", (entry, want) => {
    expect(describeRelease(entry)).toBe(want);
  });
});
