import { afterEach, beforeEach, describe, expect, it } from "@jest/globals";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import {
  envelope,
  jsonApi,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { findSidebar } from "../test/navigation.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

async function titles(name = "Movies"): Promise<HTMLElement[]> {
  return within(await screen.findByRole("list", { name })).getAllByRole(
    "listitem",
  );
}

it("opens from the sidebar and lists movies", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp();
  const sidebar = await findSidebar();
  await user.click(await sidebar.findByRole("link", { name: "Movies" }));
  expect(
    await screen.findByRole("heading", { name: "Movies", level: 1 }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe("/movies");
  expect(document.title).toBe("Movies | Bloom");
  expect(await titles()).toHaveLength(20);
  expect(sidebar.getByRole("link", { name: "Movies" })).toHaveAttribute(
    "aria-current",
    "page",
  );
});

it("loads more from the button without repeating a title", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/series");
  await titles("Series");
  const more = screen.getByRole("button", { name: "Load more" });
  await user.click(more);
  // The second page repeats the last title of the first.
  await waitFor(async () => {
    expect(await titles("Series")).toHaveLength(39);
  });
  expect(more).toHaveFocus();
  expect(screen.getByText("39 titles shown.")).toBeInTheDocument();
  await user.click(more);
  await waitFor(async () => {
    expect(await titles("Series")).toHaveLength(58);
  });
  expect(
    screen.queryByRole("button", { name: "Load more" }),
  ).not.toBeInTheDocument();
});

it("applies several filters at once and names each in a chip", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp("/movies?sort=rating&keyword=818");
  await titles();
  await user.click(screen.getByRole("button", { name: /^Filters/ }));
  const drawer = within(await screen.findByRole("dialog", { name: "Filters" }));
  await user.click(await drawer.findByRole("checkbox", { name: "Drama" }));
  await user.click(drawer.getByRole("checkbox", { name: "Action" }));
  const years = within(drawer.getByRole("group", { name: "Release year" }));
  await user.type(years.getByLabelText("From"), "1990");
  await user.selectOptions(drawer.getByLabelText("Original language"), "fr");
  await user.selectOptions(drawer.getByLabelText("Minimum rating"), "7");
  await user.selectOptions(drawer.getByLabelText("Studio"), "A24");
  await user.click(await drawer.findByRole("checkbox", { name: "Netflix" }));
  expect(drawer.getByRole("link", { name: "JustWatch" })).toBeVisible();
  await user.click(drawer.getByRole("button", { name: "Show results" }));

  expect(router.state.location.search).toBe(
    "?genres=18%2C28&year_from=1990&language=fr&rating=7&providers=8&region=US&studio=41077&keyword=818&sort=rating",
  );
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Filters (8)" })).toHaveFocus();
  const chips = within(screen.getByRole("list", { name: "Filters in use" }));
  for (const name of [
    "Drama",
    "Action",
    "From 1990",
    "French",
    "Rated 7+",
    "Netflix",
    "A24",
    "“based on novel or book”",
  ]) {
    expect(
      await chips.findByRole("button", { name: `Remove filter: ${name}` }),
    ).toBeVisible();
  }
});

it("removes one filter from its chip and all of them at once", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp(
    "/movies?genres=18,28&runtime_max=120&sort=title",
  );
  await user.click(
    await screen.findByRole("button", { name: "Remove filter: Drama" }),
  );
  expect(router.state.location.search).toBe(
    "?genres=28&runtime_max=120&sort=title",
  );
  await user.click(screen.getByRole("button", { name: "Clear all" }));
  expect(router.state.location.search).toBe("?sort=title");
  expect(
    screen.queryByRole("list", { name: "Filters in use" }),
  ).not.toBeInTheDocument();
});

it("sorts in place and keeps the focus on the control", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp("/movies");
  const sort = await screen.findByLabelText("Sort by");
  await user.selectOptions(sort, "Newest");
  expect(router.state.location.search).toBe("?sort=release_date");
  expect(sort).toHaveFocus();
});

it("offers the services of the chosen country", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/series?providers=337&region=US");
  await user.click(await screen.findByRole("button", { name: /^Filters/ }));
  const drawer = within(await screen.findByRole("dialog"));
  expect(
    await drawer.findByRole("checkbox", { name: "Disney Plus" }),
  ).toBeChecked();
  await waitFor(() => {
    expect(drawer.getByLabelText("Country")).toBeEnabled();
  });
  await user.selectOptions(drawer.getByLabelText("Country"), "Germany");
  await waitFor(() => {
    expect(
      drawer.queryByRole("checkbox", { name: "Disney Plus" }),
    ).not.toBeInTheDocument();
  });
  expect(
    await drawer.findByRole("checkbox", { name: "Netflix" }),
  ).not.toBeChecked();
});

it("names an impossible range and keeps the drawer open", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp("/movies");
  await user.click(await screen.findByRole("button", { name: "Filters" }));
  const drawer = within(await screen.findByRole("dialog"));
  const years = within(drawer.getByRole("group", { name: "Release year" }));
  await user.type(years.getByLabelText("From"), "2010");
  await user.type(years.getByLabelText("To"), "2000");
  await user.click(drawer.getByRole("button", { name: "Show results" }));
  expect(
    drawer.getByText("The first year must not be greater than the last."),
  ).toBeVisible();
  await user.clear(years.getByLabelText("To"));
  await user.type(years.getByLabelText("To"), "20000");
  await user.click(drawer.getByRole("button", { name: "Show results" }));
  expect(drawer.getByText("Enter a year from 1870 to 2100.")).toBeVisible();
  expect(router.state.location.search).toBe("");
});

it("closes the drawer without changing the filters", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp("/movies");
  const button = await screen.findByRole("button", { name: "Filters" });
  await user.click(button);
  await user.click(screen.getByRole("button", { name: "Close filters" }));
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(button).toHaveFocus();
  expect(router.state.location.search).toBe("");
});

it("says when nothing matches and clears the filters", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/movies?keyword=404");
  expect(
    await screen.findByText("No movies match these filters."),
  ).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Clear filters" }));
  expect(await titles()).toHaveLength(20);
});

it("explains a failure and retries", async () => {
  const user = userEvent.setup();
  signInMockSession();
  server.use(
    http.get(
      "*/api/v1/metadata/discover/movies",
      jsonApi(() => envelope(503, "metadata_not_configured", "no key")),
      { once: true },
    ),
  );
  renderApp("/movies");
  expect(await screen.findByRole("alert")).toHaveTextContent("TMDB key");
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await titles()).toHaveLength(20);
});

it("is not offered to an account that cannot request", async () => {
  setMockPermissions(["requests.read.own"]);
  signInMockSession();
  renderApp("/movies");
  expect(
    await screen.findByRole("heading", { name: "Access denied" }),
  ).toBeVisible();
  const sidebar = await findSidebar();
  expect(
    sidebar.queryByRole("link", { name: "Movies" }),
  ).not.toBeInTheDocument();
});

// jsdom has no layout, so the observer is played by hand.
describe("near the end of the grid", () => {
  let reachEnd: (() => void) | undefined;

  beforeEach(() => {
    class FakeObserver {
      readonly #callback: IntersectionObserverCallback;
      constructor(callback: IntersectionObserverCallback) {
        this.#callback = callback;
      }
      observe(): void {
        reachEnd = () => {
          this.#callback(
            [{ isIntersecting: true } as IntersectionObserverEntry],
            this as unknown as IntersectionObserver,
          );
        };
      }
      disconnect(): void {
        reachEnd = undefined;
      }
    }
    Object.assign(globalThis, { IntersectionObserver: FakeObserver });
  });

  afterEach(() => {
    Reflect.deleteProperty(globalThis, "IntersectionObserver");
    reachEnd = undefined;
  });

  it("loads the next page by itself", async () => {
    signInMockSession();
    renderApp("/movies");
    expect(await titles()).toHaveLength(20);
    act(() => reachEnd?.());
    await waitFor(async () => {
      expect(await titles()).toHaveLength(39);
    });
  });

  it("stops after a failed page until it is asked again", async () => {
    const user = userEvent.setup();
    signInMockSession();
    renderApp("/movies");
    await titles();
    server.use(
      http.get(
        "*/api/v1/metadata/discover/movies",
        jsonApi(() => envelope(502, "metadata_provider_failure", "failed")),
        { once: true },
      ),
    );
    act(() => reachEnd?.());
    expect(
      await screen.findByText("More movies could not be loaded."),
    ).toBeVisible();
    expect(reachEnd).toBeUndefined();
    await user.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(async () => {
      expect(await titles()).toHaveLength(39);
    });
  });
});

it("labels partial series visibly on the poster and once in the link name", async () => {
  signInMockSession();
  renderApp("/series");
  await titles("Series");
  const link = screen.getByRole("link", {
    name: /Series, Partially available$/,
  });
  expect(within(link).getByText("Partial")).toBeVisible();
  expect(screen.getAllByText("Partial")).toHaveLength(1);
  expect(
    screen.getByRole("link", { name: /Series, Available$/ }),
  ).toBeVisible();
});
