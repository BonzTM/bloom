import { expect, it } from "@jest/globals";
import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import type { MetadataSeries } from "../features/requests/api/metadata-schemas.js";
import {
  envelope,
  jsonApi,
  HELD_MOVIE_ID,
  MISSING_TITLE_ID,
  mockRequestProfiles,
  mockSession,
  QUOTA_MOVIE_ID,
  setMockOmdbKeyConfigured,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

async function openRequestModal(
  user: ReturnType<typeof userEvent.setup>,
  title: string,
): Promise<HTMLElement> {
  const trigger = await screen.findByRole("button", {
    name: `Request ${title}`,
  });
  await user.click(trigger);
  return screen.findByRole("dialog");
}

it("shows a movie with its poster and overview, and opens the request form in a modal", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/requests/movies/438631");
  expect(
    await screen.findByRole("heading", { name: "Dune (2021)", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Dune | Bloom");
  expect(screen.getByText(/Paul Atreides/)).toBeVisible();
  // No inline request form sits under the metadata block.
  expect(
    screen.queryByRole("form", { name: "Request Dune" }),
  ).not.toBeInTheDocument();

  const dialog = await openRequestModal(user, "Dune");
  const form = await within(dialog).findByRole("form", {
    name: "Request Dune",
  });
  expect(within(form).getByLabelText("Profile")).toHaveValue(
    "9c1d2e3f-0000-4000-8000-000000000001",
  );
  expect(within(form).queryByRole("group")).not.toBeInTheDocument();
});

it("requests a movie from the modal and reports the outcome", async () => {
  const user = userEvent.setup();
  setMockPermissions(["requests.create", "requests.read.own"]);
  signInMockSession();
  renderApp("/requests/movies/438631");
  const dialog = await openRequestModal(user, "Dune");
  const form = await within(dialog).findByRole("form", {
    name: "Request Dune",
  });

  await user.click(within(form).getByRole("button", { name: "Request" }));

  const heading = await within(dialog).findByRole("heading", {
    name: "Requested Dune (2021)",
    level: 3,
  });
  expect(heading).toHaveFocus();
  expect(within(dialog).getByText(/Status: Pending\./)).toBeVisible();
  await user.click(
    within(dialog).getByRole("link", { name: "See your requests." }),
  );
  const list = await screen.findByRole("list", {
    name: "Your requests, newest first",
  });
  expect(within(list).getAllByRole("listitem")[0]).toHaveTextContent("Dune");
});

it("approves its own request when the account may approve", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/requests/movies/438631");
  const dialog = await openRequestModal(user, "Dune");
  const form = await within(dialog).findByRole("form", {
    name: "Request Dune",
  });
  await user.click(within(form).getByRole("button", { name: "Request" }));
  expect(await within(dialog).findByText(/Status: Approved\./)).toBeVisible();
});

it("lets a series request pick seasons and refuses none", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/requests/series/1396");
  expect(await screen.findByText("Season 2 partially available")).toBeVisible();
  expect(screen.queryByText("Season 1 partially available")).toBeNull();
  const dialog = await openRequestModal(user, "The Arrival");
  const form = await within(dialog).findByRole("form", {
    name: "Request The Arrival",
  });
  const seasons = within(form).getByRole("group", { name: "Seasons" });
  expect(within(seasons).queryByLabelText(/Specials/)).not.toBeInTheDocument();
  expect(within(seasons).getByLabelText(/Season 3/)).toBeVisible();

  await user.click(within(form).getByRole("button", { name: "Request" }));

  expect(seasons).toHaveAccessibleDescription("Choose at least one season.");
  // Season 1 is complete and season 2 is on its way, so neither is offered.
  const complete = within(seasons).getByLabelText(/Season 1/);
  expect(complete).toBeDisabled();
  expect(complete).toHaveAccessibleName(/8 of 8 episodes Available/);
  expect(
    within(seasons).getByRole("checkbox", {
      name: /Season 2.*3 of 8 episodes.*Partial.*Requested/,
    }),
  ).toBeDisabled();
  expect(within(seasons).getByLabelText(/Season 3/)).toHaveFocus();

  await user.click(within(seasons).getByLabelText(/Season 3/));
  await user.click(within(form).getByRole("button", { name: "Request" }));
  expect(
    await within(dialog).findByRole("heading", {
      name: "Requested The Arrival (2021)",
    }),
  ).toBeVisible();
});

it("explains a season someone requested in the meantime", async () => {
  const user = userEvent.setup();
  server.use(
    http.post(
      "*/api/v1/requests",
      jsonApi(() => envelope(409, "already_exists", "already requested")),
    ),
  );
  signInMockSession();
  renderApp("/requests/series/1396");
  const dialog = await openRequestModal(user, "The Arrival");
  const form = await within(dialog).findByRole("form", {
    name: "Request The Arrival",
  });
  await user.click(within(form).getByLabelText(/Season 3/));
  await user.click(within(form).getByRole("button", { name: "Request" }));
  const alert = await within(form).findByRole("alert");
  expect(alert).toHaveTextContent("This title is already requested.");
  expect(alert).toHaveFocus();
  expect(within(form).getByLabelText(/Season 3/)).toBeChecked();
});

it("explains a reached quota with a link to the requests", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(`/requests/movies/${QUOTA_MOVIE_ID}`);
  const dialog = await openRequestModal(user, "Fight Club");
  const form = await within(dialog).findByRole("form", {
    name: "Request Fight Club",
  });
  await user.click(within(form).getByRole("button", { name: "Request" }));
  const alert = await within(form).findByRole("alert");
  expect(alert).toHaveTextContent("You have reached your request limit");
  expect(
    within(alert).getByRole("link", { name: "See your requests." }),
  ).toHaveAttribute("href", "/my-requests");
});

it("says when request profiles cannot be loaded inside the modal", async () => {
  const user = userEvent.setup();
  server.use(
    http.get(
      "*/api/v1/request-profiles",
      jsonApi(() => envelope(500, "internal", "boom")),
    ),
  );
  signInMockSession();
  renderApp("/requests/movies/438631");
  const dialog = await openRequestModal(user, "Dune");
  expect(await within(dialog).findByRole("alert")).toHaveTextContent(
    "The request profiles could not be loaded",
  );
});

it("shows a not-found title as unavailable", async () => {
  signInMockSession();
  renderApp(`/requests/movies/${MISSING_TITLE_ID}`);
  expect(
    await screen.findByRole("heading", { name: "Title unavailable" }),
  ).toBeVisible();
  expect(screen.getByRole("alert")).toHaveTextContent(
    "That title was not found.",
  );
});

it("rejects an address that is not a title", async () => {
  signInMockSession();
  renderApp("/requests/books/12");
  expect(
    await screen.findByRole("heading", { name: /not found/i }),
  ).toBeVisible();
});

it("shows a movie's rich detail", async () => {
  signInMockSession();
  renderApp("/requests/movies/438631");
  await screen.findByRole("heading", { name: "Dune (2021)", level: 1 });
  expect(screen.getByText("Rated")).toBeInTheDocument();
  expect(screen.getByText("155 minutes")).toBeVisible();
  expect(screen.getByRole("link", { name: "Science Fiction" })).toBeVisible();
  expect(screen.getByText("Beyond fear, destiny awaits.")).toBeVisible();
  expect(
    screen.getByRole("link", { name: "Watch trailer on YouTube" }),
  ).toHaveAttribute("href", "https://www.youtube.com/watch?v=n9xhJrPXop4");
  expect(screen.getByText("Director").nextElementSibling).toHaveTextContent(
    "Denis Villeneuve",
  );
  expect(
    screen.getByRole("link", { name: "View full crew on TMDB" }),
  ).toHaveAttribute("href", "https://www.themoviedb.org/movie/438631/cast");
  const keywords = screen.getByRole("list", { name: "Keywords" });
  expect(within(keywords).getAllByRole("listitem")).toHaveLength(2);
});

it("lists a movie's facts in the side card", async () => {
  signInMockSession();
  renderApp("/requests/movies/438631");
  const facts = await screen.findByRole("complementary", { name: "Facts" });
  expect(within(facts).getByText("78%")).toBeVisible();
  const fact = (label: string) =>
    within(facts).getByText(label).nextElementSibling;
  expect(fact("Status")).toHaveTextContent("Released");
  expect(fact("Release dates")).toHaveTextContent(
    "Oct 22, 2021 (Theatrical)Dec 3, 2021 (Digital)",
  );
  expect(fact("Revenue")).toHaveTextContent("$402,027,830");
  expect(fact("Budget")).toHaveTextContent("$165,000,000");
  expect(fact("Original language")).toHaveTextContent("English");
  expect(fact("Production country")).toHaveTextContent(
    "United States of America",
  );
  expect(fact("Studios")).toHaveTextContent("Legendary Pictures");
  expect(within(facts).getByRole("img", { name: "Max" })).toHaveAttribute(
    "src",
    "https://image.tmdb.org/t/p/w92/max.jpg",
  );
  expect(within(facts).getByRole("link", { name: "IMDb" })).toHaveAttribute(
    "href",
    "https://www.imdb.com/title/tt1160419/",
  );
  expect(within(facts).queryByText("Networks")).not.toBeInTheDocument();
});

it("shows IMDb, Rotten Tomatoes, and Metacritic scores with source icons beside TMDB's", async () => {
  setMockOmdbKeyConfigured(true);
  signInMockSession();
  renderApp("/requests/movies/438631");
  const scores = await screen.findByRole("list", { name: "Scores" });
  await within(scores).findByText("IMDb");
  const listItems = within(scores).getAllByRole("listitem");
  expect(listItems.map((item) => item.textContent)).toEqual([
    "78% TMDB user score",
    "8.0 IMDb 912.3K votes",
    "83% Rotten Tomatoes critics",
    "74 Metacritic",
  ]);
  for (const item of listItems) {
    expect(item.querySelector(".title-score-icon svg")).not.toBeNull();
  }
  expect(scores.querySelector(".icon-tmdb")).not.toBeNull();
  expect(scores.querySelector(".icon-imdb")).not.toBeNull();
  expect(scores.querySelector(".icon-rt-fresh")).not.toBeNull();
  expect(scores.querySelector(".icon-metacritic-high")).not.toBeNull();
});

it("uses the rotten icon below 60% and the mid/low Metacritic marks for lower scores", async () => {
  setMockOmdbKeyConfigured(true);
  server.use(
    http.get(
      "*/api/v1/metadata/movies/:id/ratings",
      jsonApi(() =>
        HttpResponse.json({
          imdb: { score: 5.1, votes: 1200, source: "omdb" },
          rotten_tomatoes: { score: 42, votes: 0, source: "omdb" },
          metacritic: { score: 35, votes: 0, source: "omdb" },
        }),
      ),
    ),
  );
  signInMockSession();
  renderApp("/requests/movies/438631");
  const scores = await screen.findByRole("list", { name: "Scores" });
  await within(scores).findByText("IMDb");
  expect(scores.querySelector(".icon-rt-rotten")).not.toBeNull();
  expect(scores.querySelector(".icon-metacritic-low")).not.toBeNull();
});

it("shows only TMDB's score when no ratings key is stored", async () => {
  signInMockSession();
  renderApp("/requests/movies/438631");
  const scores = await screen.findByRole("list", { name: "Scores" });
  expect(within(scores).getAllByRole("listitem")).toHaveLength(1);
  expect(within(scores).queryByText("IMDb")).not.toBeInTheDocument();
});

it("keeps the title page when the scores fail", async () => {
  setMockOmdbKeyConfigured(true);
  server.use(
    http.get(
      "*/api/v1/metadata/movies/:id/ratings",
      jsonApi(() => envelope(503, "metadata_provider_failure", "down")),
    ),
  );
  signInMockSession();
  renderApp("/requests/movies/438631");
  const facts = await screen.findByRole("complementary", { name: "Facts" });
  expect(within(facts).getByText("78%")).toBeVisible();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("shows the cast and related titles with their state", async () => {
  signInMockSession();
  renderApp("/requests/movies/438631");
  const cast = await screen.findByRole("list", { name: "Cast" });
  const members = within(cast).getAllByRole("link");
  expect(members[0]).toHaveTextContent("Timothée Chalamet Paul");
  expect(members[1]?.querySelector(".cast-photo-placeholder")).not.toBeNull();
  const recommended = screen.getByRole("list", { name: "Recommendations" });
  // Related titles use the home page's poster card and its state marks.
  const heat = within(recommended).getByRole("link", {
    name: "Heat (1995) Movie, Available",
  });
  expect(heat).toHaveAttribute("href", "/requests/movies/949");
  const similar = screen.getByRole("list", { name: "Similar titles" });
  const arrival = within(similar).getByRole("link", {
    name: "The Arrival (2021) Series, Requested",
  });
  expect(arrival).toHaveAttribute("href", "/requests/series/1396");
  expect(
    screen.getByRole("button", { name: "Scroll Similar titles forward" }),
  ).toBeInTheDocument();
});

it("opens the request overlay from the header and restores focus when closed", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/requests/movies/438631");
  const request = await screen.findByRole("button", { name: "Request Dune" });
  await user.click(request);
  const dialog = await screen.findByRole("dialog");
  expect(
    within(dialog).getByRole("form", { name: "Request Dune" }),
  ).toBeVisible();
  await user.click(
    within(dialog).getByRole("button", { name: "Close request dialog" }),
  );
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(request).toHaveFocus();

  // Clicking the dialog backdrop dismisses the overlay too.
  await user.click(request);
  const reopened = await screen.findByRole("dialog");
  await user.click(reopened);
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(request).toHaveFocus();
});

it("shows a series' creators, networks, and air dates", async () => {
  signInMockSession();
  renderApp("/requests/series/1396");
  await screen.findByRole("heading", { name: "The Arrival (2021)", level: 1 });
  expect(screen.getByText("Creator").nextElementSibling).toHaveTextContent(
    "Ada Creator",
  );
  const facts = screen.getByRole("complementary", { name: "Facts" });
  const fact = (label: string) =>
    within(facts).getByText(label).nextElementSibling;
  expect(fact("Seasons")).toHaveTextContent("3");
  expect(fact("Episodes")).toHaveTextContent("26");
  expect(fact("First aired")).toHaveTextContent("Mar 1, 2021");
  expect(fact("Next episode")).toHaveTextContent("S4 E1 “Return”, Jan 2, 2027");
  expect(fact("Networks")).toHaveTextContent("HBO");
  expect(within(facts).queryByText("Budget")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("link", { name: /Watch trailer/ }),
  ).not.toBeInTheDocument();
});

it("leads from a movie's facts to the browse page", async () => {
  signInMockSession();
  renderApp("/requests/movies/438631");
  await screen.findByRole("heading", { name: "Dune (2021)", level: 1 });
  const targets: readonly (readonly [string, string])[] = [
    ["Science Fiction", "/movies?genres=878"],
    ["based on novel or book", "/movies?keyword=818"],
    ["English", "/movies?language=en"],
    ["Legendary Pictures", "/movies?studio=923"],
    ["Max", "/movies?providers=1899&region=US"],
  ];
  for (const [name, href] of targets) {
    expect(screen.getByRole("link", { name })).toHaveAttribute("href", href);
  }
});

it("says where a title streams and credits the source", async () => {
  signInMockSession();
  renderApp("/requests/series/1396");
  expect(
    await screen.findByRole("heading", { name: "Streaming in United States" }),
  ).toBeVisible();
  expect(screen.getByRole("link", { name: "JustWatch" })).toHaveAttribute(
    "href",
    "https://www.justwatch.com",
  );
  expect(
    screen.getByRole("link", { name: "All watch options" }),
  ).toHaveAttribute(
    "href",
    "https://www.themoviedb.org/tv/1396/watch?locale=US",
  );
  expect(screen.getByRole("link", { name: "HBO" })).toHaveAttribute(
    "href",
    "/series?network=49",
  );
  // Series cannot be narrowed to a studio, so theirs is plain text.
  expect(
    screen.queryByRole("link", { name: "Legendary Pictures" }),
  ).not.toBeInTheDocument();
});

it("offers watching instead of requesting a movie the library holds", async () => {
  signInMockSession();
  renderApp(`/requests/movies/${HELD_MOVIE_ID}`);
  const watch = await screen.findByRole("link", {
    name: "Watch on Living room",
  });
  expect(watch).toHaveAttribute(
    "href",
    "https://watch.example/web/#/details?id=11111111111141118111111111111111",
  );
  expect(screen.queryByRole("form")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: /^(Request|Notify me)/ }),
  ).not.toBeInTheDocument();
});

it("offers only a separate-copy profile for a movie the library holds", async () => {
  const user = userEvent.setup();
  const [movies] = mockRequestProfiles;
  server.use(
    http.get(
      "*/api/v1/request-profiles",
      jsonApi(() =>
        HttpResponse.json({
          items: [
            movies,
            {
              ...movies,
              id: "9c1d2e3f-0000-4000-8000-0000000000aa",
              name: "Movies 4K",
              separate_copy: true,
            },
          ],
          next_cursor: "",
        }),
      ),
    ),
  );
  signInMockSession();
  renderApp(`/requests/movies/${HELD_MOVIE_ID}`);
  const dialog = await openRequestModal(user, "Inception");
  const form = await within(dialog).findByRole("form", {
    name: "Request Inception",
  });
  const options = within(form).getAllByRole("option");
  expect(options.map((option) => option.textContent)).toEqual(["Movies 4K"]);
  // The movie was held before the page could tell: the server's word is final.
  server.use(
    http.post(
      "*/api/v1/requests",
      jsonApi(() => envelope(409, "title_already_available", "held")),
    ),
  );
  await user.click(within(form).getByRole("button", { name: "Request" }));
  expect(await within(form).findByRole("alert")).toHaveTextContent(
    "The library already has this.",
  );
});

it("offers to follow a movie someone else requested", async () => {
  const user = userEvent.setup();
  setMockPermissions(["requests.create", "notifications.manage.own"]);
  signInMockSession();
  renderApp("/requests/movies/949");
  await screen.findByRole("heading", { name: "Heat (1995)", level: 1 });
  // Nothing says who asked, and the header still shows it is already requested.
  expect(document.body).not.toHaveTextContent("alice");
  expect(screen.queryByRole("form")).not.toBeInTheDocument();
  expect(
    await screen.findByRole("button", { name: "Already requested" }),
  ).toBeDisabled();
  await user.click(
    await screen.findByRole("button", { name: /^Notify me when available/ }),
  );
  expect(
    await screen.findByRole("button", { name: /^Stop notifying me/ }),
  ).toBeVisible();
});

it("selects every missing season at once and leaves unaired ones alone", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp("/admin/requests");
  // Declining the open request makes season 2 missing again.
  await user.click(
    await screen.findByRole("button", {
      name: "Decline The Arrival (2021)",
    }),
  );
  await user.click(
    screen.getByRole("button", {
      name: "Confirm declining The Arrival (2021)",
    }),
  );
  await screen.findByRole("row", { name: /^Heat/ });
  await act(() => router.navigate("/requests/series/1396"));
  const dialog = await openRequestModal(user, "The Arrival");
  const seasons = await within(dialog).findByRole("group", { name: "Seasons" });
  const all = within(seasons).getByLabelText("All missing seasons");
  await user.click(all);
  expect(within(seasons).getByLabelText(/Season 2/)).toBeChecked();
  expect(within(seasons).getByLabelText(/Season 3/)).toBeChecked();
  expect(within(seasons).getByLabelText(/Season 4/)).not.toBeChecked();
  expect(all).toBeChecked();
  await user.click(within(seasons).getByLabelText(/Season 2/));
  expect(all).not.toBeChecked();
});

it("shows what is left of the request limit", async () => {
  const user = userEvent.setup();
  setMockPermissions(["requests.create"]);
  signInMockSession();
  renderApp("/requests/movies/438631");
  const dialog = await openRequestModal(user, "Dune");
  const form = await within(dialog).findByRole("form", {
    name: "Request Dune",
  });
  expect(
    await within(form).findByText("5 of 5 movie requests left in 7 days."),
  ).toBeVisible();
});

// Every profile the page offers, with and without a separate copy.
function offerSeparateCopy(kind: "movie" | "series"): string {
  const base = mockRequestProfiles.find((item) => item.kinds.includes(kind));
  const id = "9c1d2e3f-0000-4000-8000-0000000000aa";
  server.use(
    http.get(
      "*/api/v1/request-profiles",
      jsonApi(() =>
        HttpResponse.json({
          items: [base, { ...base, id, name: "4K", separate_copy: true }],
          next_cursor: "",
        }),
      ),
    ),
  );
  return id;
}

it("offers each profile what the server would accept from it", async () => {
  const user = userEvent.setup();
  const separate = offerSeparateCopy("series");
  // Season 3 is already asked for as a separate copy, and season 2 through
  // the ordinary profile.
  signInMockSession();
  const { queryClient } = renderApp("/requests/series/1396");
  const dialog = await openRequestModal(user, "The Arrival");
  const form = await within(dialog).findByRole("form", {
    name: "Request The Arrival",
  });
  const key = ["requests", "title", mockSession.account.id, "series", "1396"];
  act(() => {
    queryClient.setQueryData<MetadataSeries>(key, (series) =>
      series === undefined
        ? undefined
        : {
            ...series,
            seasons: series.seasons.map((season) =>
              season.number === 3
                ? {
                    ...season,
                    requested: "requested",
                    claimed_profile_ids: [separate],
                  }
                : season,
            ),
          },
    );
  });
  const season = (number: number) =>
    within(form).getByLabelText(new RegExp(`Season ${String(number)}`));
  await user.selectOptions(within(form).getByLabelText("Profile"), "Series");
  expect(season(1)).toBeDisabled();
  expect(season(2)).toBeDisabled();
  expect(season(3)).toBeEnabled();
  await user.selectOptions(within(form).getByLabelText("Profile"), "4K");
  expect(season(1)).toBeEnabled();
  expect(season(2)).toBeEnabled();
  expect(season(3)).toBeDisabled();
});

it("offers a requested movie only through a profile that has not asked", async () => {
  const user = userEvent.setup();
  offerSeparateCopy("movie");
  signInMockSession();
  renderApp("/requests/movies/949");
  const dialog = await openRequestModal(user, "Heat");
  const form = await within(dialog).findByRole("form", {
    name: "Request Heat",
  });
  expect(
    within(form)
      .getAllByRole("option")
      .map((option) => option.textContent),
  ).toEqual(["4K"]);
  expect(
    within(dialog).getByText(/You can still ask through another profile/),
  ).toBeVisible();
});

// The header's primary actions, by name.
async function primaryActions(path: string, heading: string) {
  signInMockSession();
  renderApp(path);
  await screen.findByRole("heading", { name: heading, level: 1 });
  // Wait for request profiles to resolve so Request availability is settled.
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  return [...document.querySelectorAll(".title-actions .btn-primary")].map(
    (action) => action.textContent,
  );
}

it.each([
  ["/requests/movies/27205", "Inception (2010)", ["Watch on Living room"]],
  ["/requests/series/1396", "The Arrival (2021)", ["Watch on Living room"]],
  ["/requests/movies/438631", "Dune (2021)", ["Request Dune"]],
  ["/requests/movies/949", "Heat (1995)", []],
])("gives %s one main action at most", async (path, heading, actions) => {
  expect(await primaryActions(path, heading)).toEqual(actions);
});

it("counts partial seasons and keeps processing visible beside the episode count", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { queryClient } = renderApp("/requests/series/1396");
  const dialog = await openRequestModal(user, "The Arrival");
  await within(dialog).findByRole("group", { name: "Seasons" });
  const key = ["requests", "title", mockSession.account.id, "series", "1396"];
  act(() => {
    queryClient.setQueryData<MetadataSeries>(key, (series) =>
      series === undefined
        ? undefined
        : {
            ...series,
            seasons: series.seasons.map((season) =>
              season.number === 3
                ? {
                    ...season,
                    availability: "partial",
                    episodes_available: 1,
                    requested: "processing",
                  }
                : season,
            ),
          },
    );
  });
  expect(
    await screen.findByText("2 seasons partially available"),
  ).toBeVisible();
  expect(
    within(dialog).getByRole("checkbox", {
      name: /Season 3.*1 of 10 episodes.*Partial.*Processing/,
    }),
  ).toBeVisible();
});

// Spec 0003 AC-1: anime starts with the anime profile, and the person can
// change it.
it("starts a request for anime with the anime profile", async () => {
  const user = userEvent.setup();
  const series = mockRequestProfiles.find((p) => p.kinds.includes("series"));
  const animeId = "9c1d2e3f-0000-4000-8000-0000000000ab";
  server.use(
    http.get(
      "*/api/v1/request-profiles",
      jsonApi(() =>
        HttpResponse.json({
          items: [
            series,
            { ...series, id: animeId, name: "Anime", anime: true },
          ],
          next_cursor: "",
        }),
      ),
    ),
  );
  signInMockSession();
  const path = "/requests/series/1396";
  const name = "Request The Arrival";
  const { queryClient, unmount } = renderApp(path);
  const firstDialog = await openRequestModal(user, "The Arrival");
  const ordinary = await within(firstDialog).findByRole("form", { name });
  expect(within(ordinary).getByLabelText("Profile")).toHaveValue(series?.id);

  const key = ["requests", "title", mockSession.account.id, "series", "1396"];
  const found = queryClient.getQueryData<MetadataSeries>(key);
  unmount();
  server.use(
    http.get(
      "*/api/v1/metadata/series/1396",
      jsonApi(() =>
        HttpResponse.json({
          ...found,
          details: { ...found?.details, anime: true },
        }),
      ),
    ),
  );
  renderApp(path);
  const secondDialog = await openRequestModal(user, "The Arrival");
  const form = await within(secondDialog).findByRole("form", { name });
  const profile = within(form).getByLabelText("Profile");
  expect(profile).toHaveValue(animeId);
  await user.selectOptions(profile, "Series");
  expect(profile).toHaveValue(series?.id);
});

it("finds an anime profile past the first page of profiles", async () => {
  const user = userEvent.setup();
  const series = mockRequestProfiles.find((p) => p.kinds.includes("series"));
  const animeId = "9c1d2e3f-0000-4000-8000-0000000000ab";
  signInMockSession();
  const path = "/requests/series/1396";
  const { queryClient, unmount } = renderApp(path);
  await screen.findByRole("heading", { name: "The Arrival (2021)", level: 1 });
  const key = ["requests", "title", mockSession.account.id, "series", "1396"];
  const found = queryClient.getQueryData<MetadataSeries>(key);
  unmount();
  server.use(
    http.get(
      "*/api/v1/metadata/series/1396",
      jsonApi(() =>
        HttpResponse.json({
          ...found,
          details: { ...found?.details, anime: true },
        }),
      ),
    ),
    http.get("*/api/v1/request-profiles", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("cursor") === "Series"
          ? {
              items: [{ ...series, id: animeId, name: "Z Anime", anime: true }],
              next_cursor: "",
            }
          : { items: [series], next_cursor: "Series" },
      ),
    ),
  );
  renderApp(path);
  const dialog = await openRequestModal(user, "The Arrival");
  const form = await within(dialog).findByRole("form", {
    name: "Request The Arrival",
  });
  expect(within(form).getByLabelText("Profile")).toHaveValue(animeId);
});

it("asks to retry when a later page of profiles fails", async () => {
  const user = userEvent.setup();
  const series = mockRequestProfiles.find((p) => p.kinds.includes("series"));
  const second = { ...series, id: "9c1d2e3f-0000-4000-8000-0000000000ac" };
  let broken = true;
  server.use(
    http.get("*/api/v1/request-profiles", ({ request }) => {
      if (new URL(request.url).searchParams.get("cursor") !== "Series") {
        return HttpResponse.json({ items: [series], next_cursor: "Series" });
      }
      return broken
        ? envelope(500, "internal", "boom")
        : HttpResponse.json({
            items: [{ ...second, name: "Z Series" }],
            next_cursor: "",
          });
    }),
  );
  signInMockSession();
  renderApp("/requests/series/1396");
  const dialog = await openRequestModal(user, "The Arrival");
  const retry = await within(dialog).findByRole("button", { name: /retry/i });
  expect(
    within(dialog).queryByRole("form", { name: "Request The Arrival" }),
  ).not.toBeInTheDocument();
  broken = false;
  await user.click(retry);
  const form = await within(dialog).findByRole("form", {
    name: "Request The Arrival",
  });
  expect(
    within(form).getByRole("option", { name: "Z Series" }),
  ).toBeInTheDocument();
});

it("keeps season status accessible from the header when no season can be requested", async () => {
  const user = userEvent.setup();
  const seriesProfile = mockRequestProfiles.find((p) =>
    p.kinds.includes("series"),
  );
  signInMockSession();
  const { queryClient } = renderApp("/requests/series/1396");
  await screen.findByRole("heading", { name: "The Arrival (2021)", level: 1 });
  const key = ["requests", "title", mockSession.account.id, "series", "1396"];
  act(() => {
    queryClient.setQueryData<MetadataSeries>(key, (series) =>
      series === undefined
        ? undefined
        : {
            ...series,
            availability: "partial",
            seasons: series.seasons.map((season) =>
              season.number >= 1
                ? {
                    ...season,
                    requested:
                      season.availability === "available"
                        ? "none"
                        : "processing",
                    claimed_profile_ids:
                      seriesProfile === undefined ? [] : [seriesProfile.id],
                  }
                : season,
            ),
          },
    );
  });

  const seasonsBtn = await screen.findByRole("button", {
    name: "Seasons of The Arrival",
  });
  expect(
    screen.queryByRole("button", { name: "Request The Arrival" }),
  ).not.toBeInTheDocument();
  await user.click(seasonsBtn);

  const dialog = await screen.findByRole("dialog", {
    name: "Seasons of The Arrival (2021)",
  });
  const list = within(dialog).getByRole("list", { name: "Seasons" });
  expect(within(list).getByText(/Season 1/)).toBeVisible();
  expect(within(list).getByText(/8 of 8 episodes/)).toBeVisible();
  expect(within(list).getByText(/Season 3/)).toBeVisible();
  expect(within(list).getAllByText("Processing").length).toBeGreaterThan(0);

  await user.click(
    within(dialog).getByRole("button", { name: "Close seasons dialog" }),
  );
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(seasonsBtn).toHaveFocus();
});

it("keeps profile retry reachable for a held movie when profiles fail to load", async () => {
  const user = userEvent.setup();
  const [movies] = mockRequestProfiles;
  let broken = true;
  server.use(
    http.get("*/api/v1/request-profiles", () =>
      broken
        ? envelope(500, "internal", "boom")
        : HttpResponse.json({
            items: [
              movies,
              {
                ...movies,
                id: "9c1d2e3f-0000-4000-8000-0000000000aa",
                name: "Movies 4K",
                separate_copy: true,
              },
            ],
            next_cursor: "",
          }),
    ),
  );
  signInMockSession();
  renderApp(`/requests/movies/${HELD_MOVIE_ID}`);

  const dialog = await openRequestModal(user, "Inception");
  const retry = await within(dialog).findByRole("button", { name: /retry/i });
  broken = false;
  await user.click(retry);
  const form = await within(dialog).findByRole("form", {
    name: "Request Inception",
  });
  expect(
    within(form).getByRole("option", { name: "Movies 4K" }),
  ).toBeInTheDocument();
});

it("explains in the modal when no profile accepts movies yet", async () => {
  const user = userEvent.setup();
  const seriesOnly = mockRequestProfiles.filter((p) =>
    p.kinds.includes("series"),
  );
  server.use(
    http.get(
      "*/api/v1/request-profiles",
      jsonApi(() => HttpResponse.json({ items: seriesOnly, next_cursor: "" })),
    ),
  );
  signInMockSession();
  renderApp("/requests/movies/438631");

  const dialog = await openRequestModal(user, "Dune");
  expect(await within(dialog).findByRole("status")).toHaveTextContent(
    "No request profile accepts movies yet",
  );
});
