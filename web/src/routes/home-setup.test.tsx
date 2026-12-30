import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import {
  jsonApi,
  setMockPermissions,
  setMockTmdbKeyConfigured,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

function withoutServers(): void {
  server.use(
    http.get(
      "*/api/v1/media-servers",
      jsonApi(() => HttpResponse.json({ items: [], next_cursor: "" })),
    ),
  );
}

it("leads a new administrator to each missing step", async () => {
  withoutServers();
  signInMockSession();
  renderApp();
  const setup = await screen.findByRole("region", {
    name: "Finish setting up",
  });
  expect(
    within(setup).getByRole("link", { name: "Add a media server" }),
  ).toHaveAttribute("href", "/admin/media-servers");
  expect(
    within(setup).getByRole("link", { name: "Add a TMDB token" }),
  ).toHaveAttribute("href", "/admin/request-profiles");
});

it("marks a finished step and keeps the other", async () => {
  signInMockSession();
  renderApp();
  const setup = await screen.findByRole("region", {
    name: "Finish setting up",
  });
  expect(setup).toHaveTextContent("Add a media server, done");
  expect(within(setup).getAllByRole("link")).toHaveLength(1);
});

it("is gone once everything is set up", async () => {
  setMockTmdbKeyConfigured(true);
  signInMockSession();
  renderApp();
  await screen.findByRole("list", { name: "Playing now" });
  await waitFor(() => {
    expect(screen.queryByText("Finish setting up")).not.toBeInTheDocument();
  });
});

it("is not shown to someone who cannot change the settings", async () => {
  setMockPermissions(["stats.read.all"]);
  withoutServers();
  signInMockSession();
  renderApp();
  await screen.findByRole("list", { name: "Playing now" });
  expect(screen.queryByText("Finish setting up")).not.toBeInTheDocument();
});
