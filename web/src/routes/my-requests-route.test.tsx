import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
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

const NEWEST = { name: "Your requests, newest first" };

it("is a page of its own for a requester without approval rights", async () => {
  const user = userEvent.setup();
  setMockPermissions(["requests.create", "requests.read.own"]);
  signInMockSession();
  renderApp();
  await user.click(
    await (await findSidebar()).findByRole("link", { name: "Requests" }),
  );
  expect(
    await screen.findByRole("heading", { name: "My requests", level: 1 }),
  ).toBeVisible();
  const list = await screen.findByRole("list", NEWEST);
  expect(within(list).getAllByRole("listitem")).toHaveLength(3);
  expect(
    await within(list).findByRole("group", {
      name: "Progress of The Matrix (1999)",
    }),
  ).toHaveTextContent("75% done");
});

it("filters and reorders the account's own requests", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/my-requests");
  await screen.findByRole("list", NEWEST);
  await user.selectOptions(screen.getByLabelText("Sort"), "Oldest first");
  const list = await screen.findByRole("list", {
    name: "Your requests, oldest first",
  });
  expect(within(list).getAllByRole("listitem")[0]).toHaveTextContent(
    "Inception",
  );
  await user.selectOptions(screen.getByLabelText("Kind"), "Series");
  expect(await screen.findByText("None of your requests match.")).toBeVisible();
  // One person's list has nobody else to filter by.
  expect(screen.queryByLabelText("Requester")).not.toBeInTheDocument();
});

async function requestDune(user: ReturnType<typeof userEvent.setup>) {
  setMockPermissions(["requests.create", "requests.read.own"]);
  signInMockSession();
  renderApp("/requests/movies/438631");
  await user.click(await screen.findByRole("button", { name: "Request Dune" }));
  const dialog = await screen.findByRole("dialog");
  const form = await within(dialog).findByRole("form", {
    name: "Request Dune",
  });
  await user.click(within(form).getByRole("button", { name: "Request" }));
  await user.click(
    await within(dialog).findByRole("link", { name: "See your requests." }),
  );
  await user.click(
    await screen.findByRole("button", { name: "Cancel request Dune (2021)" }),
  );
}

it("takes a pending request back after confirming", async () => {
  const user = userEvent.setup();
  await requestDune(user);
  await user.click(
    screen.getByRole("button", { name: "Confirm cancellation Dune (2021)" }),
  );
  const list = screen.getByRole("list", NEWEST);
  expect(await within(list).findByText("Cancelled")).toBeVisible();
  expect(
    screen.queryByRole("button", { name: /^Cancel request/ }),
  ).not.toBeInTheDocument();
});

it("explains a cancellation that came too late", async () => {
  const user = userEvent.setup();
  server.use(
    http.post(
      "*/api/v1/requests/:id/cancel",
      jsonApi(() => envelope(409, "invalid_request_transition", "decided")),
    ),
  );
  await requestDune(user);
  await user.click(
    screen.getByRole("button", { name: "Confirm cancellation Dune (2021)" }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "already been decided",
  );
});
