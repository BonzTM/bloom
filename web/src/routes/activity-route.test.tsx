import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";

async function openActivity(path = "/admin/activity") {
  signInMockSession();
  const rendered = renderApp(path);
  const table = await screen.findByRole("table", {
    name: "Watches matching the filters, newest first",
  });
  return { ...rendered, table };
}

it("lists every watch with each person linked to their own history", async () => {
  const { table } = await openActivity();
  expect(document.title).toBe("Activity | Bloom");
  const rows = within(table).getAllByRole("row").slice(1);
  expect(rows.length).toBeGreaterThan(1);
  const alice = within(table).getAllByRole("link", { name: "alice" })[0];
  expect(alice).toHaveAttribute(
    "href",
    "/admin/activity?server=3d7f1a2b-0000-4000-8000-000000000001&user=u-alice",
  );
  expect(
    within(table).getAllByRole("link", { name: "Fringe S01E01 · Pilot" })[0],
  ).toHaveAttribute(
    "href",
    expect.stringMatching(/^\/admin\/playback\/watches\//),
  );
});

it("filters by title through the URL and offers the servers seen", async () => {
  const user = userEvent.setup();
  const { table } = await openActivity();
  const before = within(table).getAllByRole("row").length;
  const form = screen.getByRole("form", { name: "Filter activity" });
  expect(
    within(form).getByRole("option", { name: "Cabin" }),
  ).toBeInTheDocument();

  await user.type(within(form).getByLabelText("Title contains"), "ronin");
  await user.click(within(form).getByRole("button", { name: "Apply filters" }));

  const filtered = await screen.findByRole("table", {
    name: "Watches matching the filters, newest first",
  });
  await within(filtered).findByText("Ronin");
  expect(within(filtered).getAllByRole("row").length).toBeLessThan(before);
  expect(within(filtered).queryByText("Fringe")).not.toBeInTheDocument();
  // The form re-reads the filter from the address, so the value stays.
  expect(
    within(
      screen.getByRole("form", { name: "Filter activity" }),
    ).getByLabelText("Title contains"),
  ).toHaveValue("ronin");
});

it("reads the filter from a shared address and drops a bad value", async () => {
  await openActivity("/admin/activity?method=direct_stream&server=not-a-uuid");
  const form = screen.getByRole("form", { name: "Filter activity" });
  expect(within(form).getByLabelText("Delivery")).toHaveValue("direct_stream");
  expect(within(form).getByLabelText("Server")).toHaveValue("");
});

it("narrows to a person, then a client, and removes each filter again", async () => {
  const user = userEvent.setup();
  const { table } = await openActivity();
  const bob = within(table).getAllByRole("link", { name: "bob" })[0];
  if (bob === undefined) throw new Error("no link for bob");
  await user.click(bob);
  const chips = await screen.findByRole("list", { name: "Active filters" });
  await waitFor(() => {
    expect(screen.queryByRole("link", { name: "alice" })).toBeNull();
  });
  expect(within(chips).getByText(/Person: bob/)).toBeVisible();
  expect(
    screen.getByRole("link", { name: "See this person's statistics" }),
  ).toHaveAttribute(
    "href",
    "/admin/statistics/users/3d7f1a2b-0000-4000-8000-000000000002/u-bob",
  );
  const findroid = screen.getAllByRole("link", { name: "Findroid" })[0];
  if (findroid === undefined) throw new Error("no client link");
  await user.click(findroid);
  await user.click(
    await screen.findByRole("link", { name: /Remove filter Server/ }),
  );
  // The person lived on that server, so only the client is left.
  expect(
    await screen.findByRole("link", { name: /Remove filter Client: Findroid/ }),
  ).toBeVisible();
  expect(
    screen.queryByRole("link", { name: /Remove filter Person/ }),
  ).not.toBeInTheDocument();
  await user.click(screen.getByRole("link", { name: "Clear all" }));
  await waitFor(() => {
    expect(
      screen.queryByRole("list", { name: "Active filters" }),
    ).not.toBeInTheDocument();
  });
});

it("finds every watch transcoded for one reason", async () => {
  const user = userEvent.setup();
  const { table } = await openActivity();
  await user.click(
    within(table).getByRole("link", { name: "container not supported" }),
  );
  expect(
    await screen.findByRole("link", {
      name: /Remove filter Because: container not supported/,
    }),
  ).toBeVisible();
  await waitFor(() => {
    expect(screen.getAllByRole("row")).toHaveLength(2);
  });
  expect(screen.getByRole("link", { name: "Heat" })).toBeVisible();
});

it("filters by a person and an item type from the form", async () => {
  const user = userEvent.setup();
  await openActivity();
  const form = screen.getByRole("form", { name: "Filter activity" });
  await user.selectOptions(within(form).getByLabelText("Person"), "bob");
  await user.selectOptions(within(form).getByLabelText("Type"), "Movie");
  await user.click(within(form).getByRole("button", { name: "Apply filters" }));
  const chips = await screen.findByRole("list", { name: "Active filters" });
  expect(chips).toHaveTextContent("Person: bob");
  expect(chips).toHaveTextContent("Server: Living room");
  expect(chips).toHaveTextContent("Type: Movie");
});

it("deletes the chosen watches after saying it is for good", async () => {
  const user = userEvent.setup();
  const { table } = await openActivity();
  await user.click(
    within(table).getByRole("checkbox", { name: /^Select Ronin by bob/ }),
  );
  await user.click(
    within(table).getByRole("checkbox", { name: /^Select Heat by bob/ }),
  );
  const group = screen.getByRole("group", { name: "Selected watches" });
  expect(group).toHaveTextContent("2 watches selected");
  await user.click(within(group).getByRole("button", { name: "Delete" }));
  expect(group).toHaveTextContent(
    "This removes 2 watches from history and statistics for good. A later import does not bring them back.",
  );
  expect(within(table).getByText("Ronin")).toBeVisible();
  await user.click(
    within(group).getByRole("button", { name: "Delete 2 watches" }),
  );
  expect(
    await screen.findByText(/^1 watch deleted\. 1 watch kept: still playing/),
  ).toHaveRole("status");
  await waitFor(() => {
    expect(screen.queryByText("Ronin")).not.toBeInTheDocument();
  });
  expect(screen.getByText("Heat")).toBeVisible();
  expect(
    screen.queryByRole("group", { name: "Selected watches" }),
  ).not.toBeInTheDocument();
});

it("offers no deletion to someone who may only read statistics", async () => {
  setMockPermissions(["stats.read.all"]);
  const { table } = await openActivity();
  expect(within(table).queryByRole("checkbox")).not.toBeInTheDocument();
});

it("downloads what the filter matches", async () => {
  await openActivity("/admin/activity?client=Findroid&method=transcode");
  const link = screen.getByRole("link", { name: "Download as CSV" });
  expect(link).toHaveAttribute(
    "href",
    "/api/v1/exports/activity?client=Findroid&play_method=transcode",
  );
  expect(link).toHaveAttribute("download");
});

it("says so when nothing matches", async () => {
  signInMockSession();
  renderApp("/admin/activity?q=zzzz-nothing");
  expect(await screen.findByText("Nothing matches these filters.")).toHaveRole(
    "status",
  );
});

it("refuses the page without stats.read.all", async () => {
  setMockPermissions(["stats.read.own"]);
  signInMockSession();
  renderApp("/admin/activity");
  expect(
    await screen.findByRole("heading", { name: "Access denied", level: 1 }),
  ).toBeVisible();
});
