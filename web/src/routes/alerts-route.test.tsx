import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { setMockAlerts } from "../mocks/connections-handlers.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const alert = {
  id: "7d8e9f0a-0000-4000-8000-000000000001",
  kind: "service_fails",
  name: "Films",
  reason: "unreachable",
  since: "2026-12-31T11:50:00Z",
  opened_at: "2026-12-31T12:00:00Z",
  quiet: false,
};

it("OP-6 lists the open alerts with their state and reason", async () => {
  setMockAlerts([
    alert,
    {
      ...alert,
      id: "7d8e9f0a-0000-4000-8000-000000000002",
      name: "Living room",
      reason: "a_later_code",
      quiet: true,
    },
  ]);
  signInMockSession();
  renderApp("/admin/alerts");
  const table = await screen.findByRole("table", {
    name: "Open alerts, newest first",
  });
  const films = within(table).getByRole("row", { name: /^Films / });
  expect(films).toHaveTextContent("Does not work");
  expect(films).toHaveTextContent("It does not answer.");
  const room = within(table).getByRole("row", { name: /^Living room / });
  expect(room).toHaveTextContent("Works again");
  expect(room).toHaveTextContent("Its last checks failed.");
  expect(document.title).toBe("Alerts | Bloom");
});

it("OP-5 says why an indexer fails, and where to look when none works", async () => {
  setMockAlerts([
    {
      ...alert,
      kind: "no_indexer_answers",
      name: "All indexers",
      reason: "",
    },
    {
      ...alert,
      id: "7d8e9f0a-0000-4000-8000-000000000002",
      kind: "indexer_fails",
      name: "Alpha",
      reason: "timeout",
    },
  ]);
  signInMockSession();
  renderApp("/admin/alerts");
  expect(
    await screen.findByRole("row", { name: /^All indexers / }),
  ).toHaveTextContent("Settings → Indexers has the reason of each one.");
  expect(screen.getByRole("row", { name: /^Alpha / })).toHaveTextContent(
    "The site took too long to answer.",
  );
});

it("says that no alert is open", async () => {
  signInMockSession();
  renderApp("/admin/alerts");
  expect(await screen.findByText("No alert is open.")).toBeVisible();
});

it("does not show a failed read as no alert", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/alerts", () => new HttpResponse(null, { status: 500 }), {
      once: true,
    }),
  );
  signInMockSession();
  renderApp("/admin/alerts");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The alerts could not be loaded.",
  );
  expect(screen.queryByText("No alert is open.")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByText("No alert is open.")).toBeVisible();
});

it("needs admin.settings", async () => {
  setMockPermissions(["users.manage"]);
  signInMockSession();
  renderApp("/admin/alerts");
  expect(
    await screen.findByRole("heading", { name: "Access denied", level: 1 }),
  ).toBeVisible();
});

it("has the words of the daily backup for its alert", async () => {
  setMockAlerts([
    { ...alert, kind: "backup_fails", name: "Daily backup", reason: "too_old" },
  ]);
  signInMockSession();
  renderApp("/admin/alerts");

  const row = await screen.findByRole("row", { name: /^Daily backup / });
  expect(row).toHaveTextContent("The last good backup is older than two days.");
});

it.each([
  ["refused", "The client refused the last 3 releases."],
  [
    "takes_nothing",
    "The client works and takes nothing, because of a setting there. The download names it.",
  ],
  [
    "uncertain",
    "Bloom does not know whether the client took a release. Send it again, or give it up.",
  ],
  ["of_a_later_version", "Downloads do not get through to the client."],
])("says why downloads are stuck: %s", async (reason, text) => {
  setMockAlerts([{ ...alert, kind: "sends_stuck", name: "SAB", reason }]);
  signInMockSession();
  renderApp("/admin/alerts");

  const row = await screen.findByRole("row", { name: /^SAB / });
  expect(row).toHaveTextContent(text);
});
