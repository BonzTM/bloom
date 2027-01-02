import { beforeEach, expect, it } from "@jest/globals";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";
const MOVIES = `/admin/libraries/${CABIN}/lib-movies`;
const FAILED = "The name of this library could not be loaded.";

// An operator gets the name from the media server, and anybody else from what was watched.
const SOURCES = {
  "an operator": "*/api/v1/media-servers/:id/libraries",
  "an account without the settings": "*/api/v1/stats/libraries",
};

function answerBusy(source: string): void {
  server.use(
    http.get(source, () =>
      HttpResponse.json(
        {
          code: "unavailable",
          message: "Service Unavailable",
          request_id: "busy",
        },
        { status: 503, headers: { "Retry-After": "1" } },
      ),
    ),
  );
}

beforeEach(() => {
  signInMockSession();
});

it.each(Object.entries(SOURCES))(
  "says that the name did not load for %s, and recovers on retry",
  async (who, source) => {
    const user = userEvent.setup();
    if (who !== "an operator") {
      setMockPermissions(["stats.read.all"]);
    }
    answerBusy(source);
    renderApp(MOVIES);
    expect(await screen.findByText(FAILED)).toBeVisible();
    expect(
      screen.getByRole("heading", { name: "Library", level: 1 }),
    ).toBeVisible();
    expect(
      screen.getByRole("heading", { name: "Browse this library" }),
    ).toBeVisible();
    expect(document.title).toBe("Library | Bloom");
    expect(document.body).not.toHaveTextContent("lib-movies");
    // The rest of the page does not need the name.
    expect(
      await screen.findByRole("figure", { name: "Items by name" }),
    ).toBeVisible();

    server.resetHandlers();
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(
      await screen.findByRole("heading", { name: "Movies", level: 1 }),
    ).toBeVisible();
    expect(screen.queryByText(FAILED)).toBeNull();
    expect(document.title).toBe("Movies | Bloom");
  },
);

it("shows no ID and no failure while the name loads", async () => {
  const gate = createGate();
  server.use(
    http.get(SOURCES["an operator"], async () => {
      await gate.wait;
      return undefined; // The usual answer follows.
    }),
  );
  renderApp(MOVIES);
  expect(
    await screen.findByRole("heading", { name: "Library", level: 1 }),
  ).toBeVisible();
  expect(screen.queryByText(FAILED)).toBeNull();
  gate.open();
  await waitFor(() => {
    expect(
      screen.getByRole("heading", { name: "Movies", level: 1 }),
    ).toBeVisible();
  });
});

it("names a library that the media server does not have any more", async () => {
  renderApp(`/admin/libraries/${CABIN}/0123456789abcdef`);
  expect(
    await screen.findByRole("heading", { name: "Library 01234567", level: 1 }),
  ).toBeVisible();
  expect(screen.queryByText(FAILED)).toBeNull();
});
