import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { envelope, jsonApi, signInMockSession } from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

function filmography(): string[] {
  return within(screen.getByRole("list", { name: "Filmography" }))
    .getAllByRole("listitem")
    .map((item) => item.textContent);
}

it("opens from a cast member and shows who they are", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp("/requests/movies/438631");
  const cast = await screen.findByRole("list", { name: "Cast" });
  await user.click(
    within(cast).getByRole("link", { name: "Timothée Chalamet Paul" }),
  );
  expect(
    await screen.findByRole("heading", { name: "Timothée Chalamet", level: 1 }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe("/people/1");
  expect(document.title).toBe("Timothée Chalamet | Bloom");
  expect(screen.getByText("Born December 27, 1995")).toBeVisible();
  const known = within(screen.getByRole("list", { name: "Known for" }));
  expect(known.getByRole("link", { name: /^Dune \(2021\)/ })).toHaveAttribute(
    "href",
    "/requests/movies/438631",
  );
});

it("links the crew to their pages", async () => {
  signInMockSession();
  renderApp("/requests/movies/438631");
  expect(
    await screen.findByRole("link", { name: "Denis Villeneuve" }),
  ).toHaveAttribute("href", "/people/10");
});

it("lists each title with its roles and orders them two ways", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/people/1");
  await screen.findByRole("list", { name: "Filmography" });
  expect(filmography()[0]).toMatch(/Dune: Part Two.*Paul, Producer$/);
  expect(filmography()[3]).toContain("Untitled Project");
  await user.selectOptions(screen.getByLabelText("Sort by"), "Most popular");
  expect(filmography()[0]).toContain("Dune (2021)");
});

it("folds a long biography", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/people/1");
  const more = await screen.findByRole("button", { name: /Show more/ });
  expect(more).toHaveAttribute("aria-expanded", "false");
  await user.click(more);
  expect(screen.getByRole("button", { name: /Show less/ })).toHaveAttribute(
    "aria-expanded",
    "true",
  );
});

it("shows a person TMDB knows little about", async () => {
  signInMockSession();
  renderApp("/people/2");
  expect(await screen.findByText("No biography is available.")).toBeVisible();
  expect(
    screen.queryByRole("list", { name: "Filmography" }),
  ).not.toBeInTheDocument();
});

it.each(["/people/404", "/people/01", "/people/abc"])(
  "treats %s as a missing page",
  async (path) => {
    signInMockSession();
    renderApp(path);
    expect(
      await screen.findByRole("heading", { name: "Page not found" }),
    ).toBeVisible();
    expect(document.title).toBe("Page not found | Bloom");
  },
);

it("explains a failure and retries", async () => {
  const user = userEvent.setup();
  signInMockSession();
  server.use(
    http.get(
      "*/api/v1/metadata/people/:id",
      jsonApi(() => envelope(502, "metadata_provider_failure", "failed")),
      { once: true },
    ),
  );
  renderApp("/people/1");
  expect(await screen.findByRole("alert")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(
    await screen.findByRole("heading", { name: "Timothée Chalamet" }),
  ).toBeVisible();
});
