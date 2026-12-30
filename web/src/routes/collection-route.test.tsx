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
    await screen.findByRole("button", { name: "Request 2 missing films" }),
  );
  const drawer = within(
    await screen.findByRole("dialog", { name: "Request missing films" }),
  );
  await drawer.findByRole("button", { name: "Request 2 films" });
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
  await user.click(drawer.getByRole("button", { name: "Request 2 films" }));

  expect(
    await drawer.findByText("1 of 2 requested. 1 not requested."),
  ).toBeVisible();
  const rows = within(drawer.getByRole("list", { name: "Missing films" }));
  const [fight, dune] = rows.getAllByRole("listitem");
  expect(fight).toHaveTextContent(
    "Fight Club (1999)That title or profile no longer exists.",
  );
  expect(dune).toHaveTextContent("Dune (2021)Requested");
  expect(bodies).toHaveLength(2);
  expect(bodies).toContainEqual({
    kind: "movie",
    provider_id: "438631",
    profile_id: "9c1d2e3f-0000-4000-8000-000000000001",
    seasons: [],
  });

  // Only the failed film is asked for again.
  await user.click(drawer.getByRole("button", { name: "Try 1 film again" }));
  await waitFor(() => {
    expect(bodies).toHaveLength(3);
  });
  // The page behind already knows Dune is requested.
  await user.click(
    drawer.getByRole("button", { name: "Close request missing films" }),
  );
  expect(
    await screen.findByRole("button", { name: "Request 1 missing film" }),
  ).toBeVisible();
});

it("leaves out films the library holds or someone asked for", async () => {
  signInMockSession();
  renderApp(PATH);
  // Inception is held and Heat is another account's request.
  expect(
    await screen.findByRole("button", { name: "Request 2 missing films" }),
  ).toBeVisible();
  const films = within(screen.getByRole("list", { name: "Films" }));
  expect(
    films.getByRole("link", { name: "Inception (2010) Movie, Available" }),
  ).toBeVisible();
  expect(
    films.getByRole("link", { name: "Heat (1995) Movie, Requested" }),
  ).toBeVisible();
});

it("tells a film that arrived meanwhile from one someone asked for", async () => {
  const user = userEvent.setup();
  signInMockSession();
  server.use(
    http.post(
      "*/api/v1/requests",
      jsonApi(async ({ request }) =>
        (await request.clone().text()).includes('"550"')
          ? envelope(409, "title_already_available", "held")
          : envelope(409, "already_exists", "requested"),
      ),
    ),
  );
  renderApp(PATH);
  const drawer = await openDrawer(user);
  await user.click(drawer.getByRole("button", { name: "Request 2 films" }));
  expect(
    await drawer.findByText("1 of 2 requested. 1 already in the library."),
  ).toBeVisible();
  const [fight, dune] = within(
    drawer.getByRole("list", { name: "Missing films" }),
  ).getAllByRole("listitem");
  expect(fight).toHaveTextContent("Fight Club (1999)In the library");
  expect(dune).toHaveTextContent("Dune (2021)Already requested");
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
    availability: "none",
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
