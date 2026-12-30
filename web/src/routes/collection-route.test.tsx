import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { mockCollectionRef } from "../mocks/discovery-handlers.js";
import { envelope, jsonApi, signInMockSession } from "../mocks/handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

type User = ReturnType<typeof userEvent.setup>;
const PATH = `/collections/${String(mockCollectionRef.id)}`;

async function openDrawer(user: User) {
  await user.click(
    await screen.findByRole("button", { name: "Request 3 missing films" }),
  );
  const drawer = within(
    await screen.findByRole("dialog", { name: "Request missing films" }),
  );
  await drawer.findByRole("button", { name: "Request 3 films" });
  return drawer;
}

it("opens from a movie and lists its films in release order", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp("/requests/movies/438631");
  await user.click(
    await screen.findByRole("link", { name: "Part of Dune Collection" }),
  );
  expect(
    await screen.findByRole("heading", { name: "Dune Collection", level: 1 }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe(PATH);
  expect(document.title).toBe("Dune Collection | Bloom");
  const films = within(screen.getByRole("list", { name: "Films" }));
  expect(films.getAllByRole("link").map((link) => link.textContent)).toEqual([
    expect.stringContaining("Heat (1995)"),
    expect.stringContaining("Fight Club (1999)"),
    expect.stringContaining("Inception (2010)"),
    expect.stringContaining("Dune (2021)"),
  ]);
});

it("requests each missing film and reports the ones that failed", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/requests", async ({ request }) => {
      bodies.push(await request.clone().json());
      return undefined;
    }),
    http.post(
      "*/api/v1/requests",
      jsonApi(async ({ request }) =>
        (await request.clone().text()).includes('"550"')
          ? envelope(404, "not_found", "gone")
          : undefined,
      ),
    ),
  );
  renderApp(PATH);
  const drawer = await openDrawer(user);
  await user.click(drawer.getByRole("button", { name: "Request 3 films" }));

  expect(
    await drawer.findByText("2 of 3 requested. 1 not requested."),
  ).toBeVisible();
  const rows = within(drawer.getByRole("list", { name: "Missing films" }));
  const [heat, fight, dune] = rows.getAllByRole("listitem");
  expect(heat).toHaveTextContent("Heat (1995)Already requested");
  expect(fight).toHaveTextContent(
    "Fight Club (1999)That title or profile no longer exists.",
  );
  expect(dune).toHaveTextContent("Dune (2021)Requested");
  expect(bodies).toHaveLength(3);
  expect(bodies).toContainEqual({
    kind: "movie",
    provider_id: "949",
    profile_id: "9c1d2e3f-0000-4000-8000-000000000001",
    seasons: [],
  });

  // Only the failed film is asked for again.
  await user.click(drawer.getByRole("button", { name: "Try 1 film again" }));
  await waitFor(() => {
    expect(bodies).toHaveLength(4);
  });
  // The page behind already knows Dune is requested. Heat is someone else's
  // request, which the caller's own state does not show.
  await user.click(
    drawer.getByRole("button", { name: "Close request missing films" }),
  );
  expect(
    await screen.findByRole("button", { name: "Request 2 missing films" }),
  ).toBeVisible();
});

it("asks for a few films at a time and stops when the quota is met", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const gate = createGate();
  let open = 0;
  let most = 0;
  let sent = 0;
  const parts = Array.from({ length: 8 }, (_, index) => ({
    kind: "movie",
    provider: "tmdb",
    provider_id: String(100 + index),
    title: `Film ${String(index)}`,
    year: 2000,
    overview: "",
    poster_path: "",
    backdrop_path: "",
    request_state: "none",
  }));
  server.use(
    http.get("*/api/v1/metadata/collections/:id", () =>
      HttpResponse.json({ ...mockCollectionRef, overview: "", parts }),
    ),
    http.post(
      "*/api/v1/requests",
      jsonApi(async () => {
        sent += 1;
        open += 1;
        most = Math.max(most, open);
        await gate.wait;
        open -= 1;
        return envelope(422, "request_quota_exceeded", "quota");
      }),
    ),
  );
  renderApp(PATH);
  await user.click(
    await screen.findByRole("button", { name: "Request 8 missing films" }),
  );
  const drawer = within(await screen.findByRole("dialog"));
  await user.click(
    await drawer.findByRole("button", { name: "Request 8 films" }),
  );
  await waitFor(() => {
    expect(open).toBe(3);
  });
  gate.open();
  expect(
    await drawer.findByText("0 of 8 requested. 8 not requested."),
  ).toBeVisible();
  expect(most).toBe(3);
  expect(sent).toBe(3);
  expect(drawer.getAllByText("Not sent")).toHaveLength(5);
  expect(
    drawer.getAllByText("You have reached your request limit for now."),
  ).toHaveLength(3);
});

it.each(["/collections/1", "/collections/x"])(
  "treats %s as a missing page",
  async (path) => {
    signInMockSession();
    renderApp(path);
    expect(
      await screen.findByRole("heading", { name: "Page not found" }),
    ).toBeVisible();
  },
);
