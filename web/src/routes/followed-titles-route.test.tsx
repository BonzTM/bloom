import { beforeEach, describe, expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  followTitle,
  QUOTA_MOVIE_ID,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const MEMBER = [
  "requests.create",
  "requests.read.own",
  "notifications.manage.own",
] as const;

function card(name: string) {
  const found = screen.getByRole("heading", { name }).closest("li");
  if (found === null) {
    throw new Error(`no card for ${name}`);
  }
  return within(found);
}

beforeEach(() => {
  setMockPermissions([...MEMBER]);
  signInMockSession();
});

describe("AC-9 followed titles", () => {
  it("lists a movie and a series with one number, and removes only the movie", async () => {
    const user = userEvent.setup();
    followTitle("949", "movie");
    followTitle("949", "series");
    renderApp("/followed-titles");
    await user.click(
      await screen.findByRole("button", {
        name: "Stop following Heat (1995)",
      }),
    );
    const result = await screen.findByText("You no longer follow Heat (1995).");
    expect(result).toHaveRole("status");
    expect(result).toHaveFocus();
    await waitFor(() => {
      expect(
        screen.queryByRole("heading", { name: "Heat (1995)" }),
      ).not.toBeInTheDocument();
    });
    expect(card("Heatwave (2004)").getByText("Series")).toBeVisible();
  });

  it("shows the state of each title and offers to ask only for what is missing", async () => {
    followTitle(QUOTA_MOVIE_ID, "movie");
    followTitle("27205", "movie");
    renderApp("/followed-titles");
    await screen.findByRole("heading", { name: "Fight Club (1999)" });
    expect(
      card("Fight Club (1999)").getByText("Not available yet"),
    ).toBeVisible();
    expect(
      card("Fight Club (1999)").getByRole("link", {
        name: "Request Fight Club (1999)",
      }),
    ).toHaveAttribute("href", `/requests/movies/${QUOTA_MOVIE_ID}`);
    expect(card("Inception (2010)").getByText("Available")).toBeVisible();
    expect(
      card("Inception (2010)").queryByRole("link", { name: /^Request/ }),
    ).not.toBeInTheDocument();
  });

  it("offers no request without requests.create", async () => {
    setMockPermissions(["requests.read.own", "notifications.manage.own"]);
    followTitle("949", "movie");
    renderApp("/followed-titles");
    await screen.findByRole("heading", { name: "Heat (1995)" });
    const entry = card("Heat (1995)");
    expect(
      entry.getByRole("button", { name: "Stop following Heat (1995)" }),
    ).toBeVisible();
    expect(entry.queryByRole("link")).not.toBeInTheDocument();
  });

  it.each([
    ["Only the movie Heat", "Heat (1995)", "Heatwave (2004)"],
    ["Only the series Heatwave", "Heatwave (2004)", "Heat (1995)"],
  ])(
    "asks which title an old entry means: %s",
    async (choice, kept, dropped) => {
      const user = userEvent.setup();
      followTitle("949", null);
      renderApp("/followed-titles");
      expect(
        await screen.findByRole("heading", {
          name: "Which title do you mean?",
        }),
      ).toBeVisible();
      await user.click(screen.getByRole("button", { name: choice }));
      expect(
        await screen.findByRole("button", { name: `Stop following ${kept}` }),
      ).toBeVisible();
      expect(
        screen.queryByRole("heading", { name: dropped }),
      ).not.toBeInTheDocument();
      expect(screen.getByText(`You follow ${kept}.`)).toHaveFocus();
    },
  );

  it("keeps both titles of an old entry, or neither", async () => {
    const user = userEvent.setup();
    followTitle("949", null);
    renderApp("/followed-titles");
    await user.click(await screen.findByRole("button", { name: /^Both/ }));
    for (const name of ["Heat (1995)", "Heatwave (2004)"]) {
      await user.click(
        await screen.findByRole("button", { name: `Stop following ${name}` }),
      );
    }
    expect(
      await screen.findByText(/You do not follow any title/),
    ).toBeVisible();
  });
});

it("removes an old entry as a whole", async () => {
  const user = userEvent.setup();
  followTitle("949", null);
  renderApp("/followed-titles");
  await user.click(
    await screen.findByRole("button", { name: /^Stop following/ }),
  );
  expect(await screen.findByText(/You do not follow any title/)).toBeVisible();
});

it("keeps the state and the actions of an entry without a name", async () => {
  followTitle("123456", "series");
  renderApp("/followed-titles");
  await screen.findByRole("heading", { name: "Series 123456" });
  const entry = card("Series 123456");
  expect(entry.getByText("The name could not be loaded.")).toBeVisible();
  expect(entry.getByText("Not available yet")).toBeVisible();
  expect(
    entry.getByRole("button", { name: "Stop following Series 123456" }),
  ).toBeVisible();
});

it("says that it stops both when only one title of an old entry has a name", async () => {
  const user = userEvent.setup();
  followTitle(QUOTA_MOVIE_ID, null);
  renderApp("/followed-titles");
  await screen.findByRole("heading", { name: "Which title do you mean?" });
  expect(screen.getByText("Fight Club (1999)")).toBeVisible();
  expect(screen.getByText(`Series ${QUOTA_MOVIE_ID}`)).toBeVisible();
  await user.click(
    screen.getByRole("button", {
      name: `Stop following both the movie and the series with number ${QUOTA_MOVIE_ID}`,
    }),
  );
  expect(
    await screen.findByText(
      `You no longer follow the movie and the series with number ${QUOTA_MOVIE_ID}.`,
    ),
  ).toBeVisible();
});

it("offers no choice while neither title of an old entry has a name", async () => {
  followTitle("654321", null);
  renderApp("/followed-titles");
  expect(
    await screen.findByText(/The names could not be loaded/),
  ).toBeVisible();
  expect(
    screen.queryByRole("button", { name: /^(Only|Both)/ }),
  ).not.toBeInTheDocument();
});

it("does not bring a removed title back when more are loaded", async () => {
  const user = userEvent.setup();
  const entry = (id: string) => ({
    provider: "tmdb",
    provider_id: id,
    kind: "movie",
    followed_at: "2026-12-31T12:00:00Z",
    titles: [
      {
        kind: "movie",
        provider: "tmdb",
        provider_id: id,
        title: `Film ${id}`,
        year: 1999,
        poster_path: "",
        request_state: "none",
        availability: "none",
      },
    ],
  });
  let removed = false;
  let refreshes = 0;
  let finishRefresh: (() => void) | undefined;
  const refreshed = new Promise<void>((resolve) => {
    finishRefresh = resolve;
  });
  server.use(
    http.get("*/api/v1/me/followed-titles", async ({ request }) => {
      if (new URL(request.url).searchParams.has("cursor")) {
        return HttpResponse.json({ items: [entry("3")], next_cursor: "" });
      }
      if (removed) {
        refreshes += 1;
        await refreshed;
      }
      return HttpResponse.json({
        items: removed ? [entry("2")] : [entry("1"), entry("2")],
        next_cursor: "next",
      });
    }),
    http.delete("*/api/v1/titles/tmdb/:id/subscription", () => {
      removed = true;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderApp("/followed-titles");
  await user.click(
    await screen.findByRole("button", { name: "Stop following Film 1 (1999)" }),
  );
  await waitFor(() => {
    expect(refreshes).toBe(1);
  });
  await user.click(
    screen.getByRole("button", { name: "Load more followed titles" }),
  );
  finishRefresh?.();
  await waitFor(() => {
    expect(
      screen.queryByRole("heading", { name: "Film 1 (1999)" }),
    ).not.toBeInTheDocument();
  });
  await user.click(
    screen.getByRole("button", { name: "Load more followed titles" }),
  );
  await screen.findByRole("heading", { name: "Film 3 (1999)" });
  expect(
    screen.queryByRole("heading", { name: "Film 1 (1999)" }),
  ).not.toBeInTheDocument();
});

it("says when a change could not be saved and keeps the list", async () => {
  const user = userEvent.setup();
  followTitle("949", "movie");
  server.use(
    http.delete("*/api/v1/titles/tmdb/:id/subscription", () =>
      HttpResponse.json(
        { code: "internal_error", message: "internal error" },
        { status: 500 },
      ),
    ),
  );
  renderApp("/followed-titles");
  await user.click(
    await screen.findByRole("button", { name: "Stop following Heat (1995)" }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "That could not be saved. Please try again.",
  );
  expect(screen.getByRole("heading", { name: "Heat (1995)" })).toBeVisible();
});

it("says when the list could not be loaded", async () => {
  server.use(
    http.get("*/api/v1/me/followed-titles", () =>
      HttpResponse.json(
        { code: "internal_error", message: "internal error" },
        { status: 500 },
      ),
    ),
  );
  renderApp("/followed-titles");
  expect(
    await screen.findByText(
      "The followed titles could not be loaded.",
      {},
      {
        timeout: 5000,
      },
    ),
  ).toHaveRole("alert");
});

it("AC-13 hides the page without notifications.manage.own", async () => {
  setMockPermissions(["requests.create"]);
  renderApp("/followed-titles");
  expect(
    await screen.findByRole("heading", { name: "Access denied", level: 1 }),
  ).toBeVisible();
});

it("follows only the kind of the title page", async () => {
  const user = userEvent.setup();
  renderApp("/requests/movies/949");
  await user.click(
    await screen.findByRole("button", {
      name: "Notify me when available about Heat (1995)",
    }),
  );
  await screen.findByText("You will be told when it is available.");
  await user.click(screen.getByRole("link", { name: "Requests" }));
  await user.click(
    await screen.findByRole("link", { name: "Followed titles" }),
  );
  expect(
    await screen.findByRole("heading", { name: "Heat (1995)" }),
  ).toBeVisible();
  expect(
    screen.queryByRole("heading", { name: "Heatwave (2004)" }),
  ).not.toBeInTheDocument();
});

it("shows the new state after asking for a title and coming back", async () => {
  const user = userEvent.setup();
  followTitle("438631", "movie");
  renderApp("/followed-titles");
  await user.click(
    await screen.findByRole("link", { name: "Request Dune (2021)" }),
  );
  await user.click(await screen.findByRole("button", { name: "Request Dune" }));
  const dialog = await screen.findByRole("dialog");
  const form = await within(dialog).findByRole("form", {
    name: "Request Dune",
  });
  await user.click(within(form).getByRole("button", { name: "Request" }));
  await within(dialog).findByRole("heading", { name: "Requested Dune (2021)" });
  await user.click(within(dialog).getByRole("button", { name: "Done" }));
  await user.click(screen.getByRole("link", { name: "Requests" }));
  await user.click(
    await screen.findByRole("link", { name: "Followed titles" }),
  );
  await screen.findByRole("heading", { name: "Dune (2021)" });
  expect(await card("Dune (2021)").findByText("Requested")).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Request Dune (2021)" }),
  ).not.toBeInTheDocument();
});
