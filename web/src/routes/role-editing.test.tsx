import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const TABLE = { name: "Roles, ordered by name" };

it("creates a role from described permissions", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/roles");

  await user.click(await screen.findByRole("button", { name: "Create role" }));
  const form = screen.getByRole("form", { name: "Create a role" });
  expect(screen.getByRole("heading", { name: "Create a role" })).toHaveFocus();
  await user.type(within(form).getByLabelText("Name"), "a-team");
  await user.click(
    await within(form).findByRole("checkbox", {
      name: /See their own watch statistics\./,
    }),
  );
  await user.click(within(form).getByRole("button", { name: "Save role" }));

  expect(await screen.findByText("a-team saved.")).toBeVisible();
  const table = await screen.findByRole("table", TABLE);
  expect(
    await within(table).findByRole("row", { name: /^a-team / }),
  ).toHaveTextContent("stats.read.own");
});

// AC-8: an operator gives automatic approval without the right to decide.
it("gives a role automatic approval of its own requests", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/roles");

  await user.click(await screen.findByRole("button", { name: "Create role" }));
  const form = screen.getByRole("form", { name: "Create a role" });
  await user.type(within(form).getByLabelText("Name"), "a-trusted");
  const requests = await within(form).findByRole("group", { name: "Requests" });
  await user.click(
    within(requests).getByRole("checkbox", {
      name: /Get their own requests approved at once\./,
    }),
  );
  await user.click(within(form).getByRole("button", { name: "Save role" }));

  const table = await screen.findByRole("table", TABLE);
  const row = await within(table).findByRole("row", { name: /^a-trusted / });
  expect(row).toHaveTextContent("requests.auto_approve");
  expect(row).not.toHaveTextContent("requests.approve");
});

it("explains a name that is taken and keeps the form open", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/roles");

  await user.click(await screen.findByRole("button", { name: "Create role" }));
  const form = screen.getByRole("form", { name: "Create a role" });
  await within(form).findAllByRole("checkbox");
  await user.click(within(form).getByRole("button", { name: "Save role" }));
  expect(within(form).getByText("Enter a name.")).toBeVisible();

  await user.type(within(form).getByLabelText("Name"), "Member");
  await user.click(within(form).getByRole("button", { name: "Save role" }));
  expect(await within(form).findByRole("alert")).toHaveTextContent(
    "That name is already in use.",
  );
});

it("offers no permission that the person does not hold", async () => {
  const user = userEvent.setup();
  setMockPermissions(["admin.roles"]);
  signInMockSession();
  renderApp("/admin/roles");

  await user.click(await screen.findByRole("button", { name: "Create role" }));
  expect(
    await screen.findByRole("checkbox", { name: /admin\.roles/ }),
  ).toBeEnabled();
  expect(
    screen.getByRole("checkbox", { name: /users\.manage/ }),
  ).toBeDisabled();
});

it("edits and deletes a custom role but not a built-in one", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/roles");
  const table = await screen.findByRole("table", TABLE);
  const admin = within(table).getByRole("row", { name: /^admin / });
  expect(
    within(admin).queryByRole("button", { name: /^(Edit|Delete)/ }),
  ).not.toBeInTheDocument();

  await user.click(
    within(table).getByRole("button", { name: "Edit custom-01" }),
  );
  const form = screen.getByRole("form", { name: "Edit custom-01" });
  expect(
    await within(form).findByRole("checkbox", { name: /requests\.read\.own/ }),
  ).toBeChecked();
  await user.click(within(form).getByRole("button", { name: "Cancel" }));

  await user.click(
    within(table).getByRole("button", { name: "Delete custom-01" }),
  );
  const question = screen.getByRole("region", { name: "Delete custom-01?" });
  expect(question).toHaveAccessibleDescription(/loses its permissions/);
  await user.click(
    within(question).getByRole("button", { name: "Delete role" }),
  );
  await waitFor(() => {
    expect(
      within(screen.getByRole("table", TABLE)).queryByRole("row", {
        name: /^custom-01 /,
      }),
    ).not.toBeInTheDocument();
  });
});

it("keeps a role form opened while the one before it was still saving", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const answer = createGate();
  server.use(http.post("*/api/v1/roles", () => answer.wait));
  renderApp("/admin/roles");

  const open = await screen.findByRole("button", { name: "Create role" });
  await user.click(open);
  await user.type(screen.getByLabelText("Name"), "first");
  await user.click(
    await screen.findByRole("checkbox", {
      name: /See their own watch statistics\./,
    }),
  );
  await user.click(screen.getByRole("button", { name: "Save role" }));
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  await user.click(open);
  expect(screen.getByRole("button", { name: "Saving…" })).toBeDisabled();
  await user.type(screen.getByLabelText("Name"), "second");

  answer.open();

  expect(await screen.findByText("first saved.")).toBeVisible();
  expect(screen.getByLabelText("Name")).toHaveValue("second");
  expect(screen.getByRole("button", { name: "Save role" })).toBeEnabled();
});

it("starts a new role with the own-account permission and says what it is for", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/roles");

  await user.click(await screen.findByRole("button", { name: "Create role" }));
  expect(
    await screen.findByRole("checkbox", { name: /Manage their own account/ }),
  ).toBeChecked();
  expect(
    screen.getAllByRole("checkbox").filter((box) => box.matches(":checked")),
  ).toHaveLength(1);
  expect(
    screen.getByText(/cannot change their password, end their sessions/),
  ).toBeVisible();
});
