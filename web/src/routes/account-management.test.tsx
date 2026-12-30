import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  mockAccount,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";

const CAROL = "/admin/accounts/7a000000-0000-4000-8000-0000000000c1";
const ALICE = "/admin/accounts/7a000000-0000-4000-8000-0000000000a1";

it("creates an account with the member role", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/accounts");

  await user.click(
    await screen.findByRole("button", { name: "Create account" }),
  );
  const form = screen.getByRole("form", { name: "Create an account" });
  await user.type(within(form).getByLabelText("Username"), "mia");
  await user.type(within(form).getByLabelText("Password"), "a long passphrase");
  expect(
    await within(form).findByRole("option", { name: "member", selected: true }),
  ).toBeInTheDocument();
  await user.click(within(form).getByRole("button", { name: "Create" }));

  expect(await screen.findByText("mia can sign in now.")).toBeVisible();
});

it("adds and removes a role", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(CAROL);

  const form = await screen.findByRole("form", { name: "Add a role" });
  await within(form).findByRole("option", { name: "reviewer" });
  await user.selectOptions(
    within(form).getByLabelText("Add a role"),
    "reviewer",
  );
  await user.click(within(form).getByRole("button", { name: "Add role" }));
  await user.click(
    await screen.findByRole("button", { name: "Remove reviewer" }),
  );
  expect(await screen.findByText(/^No roles\./)).toBeVisible();
});

it("keeps a single sign-on role and says who owns it", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(ALICE);

  await user.click(
    await screen.findByRole("button", { name: "Remove viewer" }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Single sign-on gives this role.",
  );
});

it("disables, enables, and deletes an account after asking", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(CAROL);

  await user.click(
    await screen.findByRole("button", { name: "Disable account" }),
  );
  const question = screen.getByRole("region", { name: "Disable carol?" });
  expect(question).toHaveAccessibleDescription(/signed out everywhere/);
  await user.click(within(question).getByRole("button", { name: "Disable" }));
  expect(await screen.findByText("Disabled")).toBeVisible();
  await user.click(
    await screen.findByRole("button", { name: "Enable account" }),
  );
  await user.click(
    await screen.findByRole("button", { name: "Delete account" }),
  );
  await user.click(screen.getByRole("button", { name: "Delete" }));
  expect(
    await screen.findByRole("heading", { name: "Accounts", level: 1 }),
  ).toBeVisible();
});

it("explains why an account with history cannot be deleted", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(ALICE);

  await user.click(
    await screen.findByRole("button", { name: "Delete account" }),
  );
  await user.click(screen.getByRole("button", { name: "Delete" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Disable it instead.",
  );
});

it("links and unlinks a media user", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(CAROL);

  const form = await screen.findByRole("form", { name: "Link a media user" });
  await within(form).findByRole("option", { name: "Cabin" });
  await user.selectOptions(
    within(form).getByLabelText("Media server"),
    "Cabin",
  );
  await within(form).findByRole("option", { name: "carol" });
  await user.selectOptions(within(form).getByLabelText("Media user"), "carol");
  await user.click(
    within(form).getByRole("button", { name: "Link media user" }),
  );
  await user.click(await screen.findByRole("button", { name: "Unlink carol" }));
  await user.click(screen.getByRole("button", { name: "Unlink" }));
  expect(await screen.findByText("No media users are linked.")).toBeVisible();
});

it("sets a request quota for one account", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(CAROL);

  await user.click(
    await screen.findByRole("button", { name: "Quota for carol" }),
  );
  const form = await screen.findByRole("form", {
    name: "Request quota for carol",
  });
  expect(form).toHaveTextContent("No own quota");
  const limit = within(form).getByLabelText("Movie limit");
  await user.clear(limit);
  await user.type(limit, "2");
  const period = within(form).getByLabelText("Movie period (days)");
  await user.clear(period);
  await user.type(period, "7");
  await user.click(within(form).getByRole("button", { name: "Save quota" }));
  expect(await screen.findByText("Quota for carol saved.")).toBeVisible();
});

it("shows only the sections the person may change, and never self-deletion", async () => {
  setMockPermissions(["users.manage"]);
  signInMockSession();
  renderApp(`/admin/accounts/${mockAccount.id}`);

  await screen.findByRole("heading", { name: /^admin/, level: 1 });
  for (const name of ["Roles", "Media users", "Request quota", "Access"]) {
    expect(screen.queryByRole("heading", { name })).not.toBeInTheDocument();
  }
});

it("lets an operator allow sign-in and warns before a promotion", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(`/admin/accounts/${mockAccount.id}`);

  expect(
    await screen.findByText(/same username only; cannot sign in/),
  ).toBeVisible();
  const form = screen.getByRole("form", { name: "Add a role" });
  await within(form).findByRole("option", { name: "reviewer" });
  const role = within(form).getByLabelText("Add a role");
  await user.selectOptions(role, "reviewer");
  expect(within(form).queryByText(/gets this role too/)).toBeNull();
  await user.selectOptions(role, "");

  const link = screen.getByRole("form", { name: "Link a media user" });
  await within(link).findByRole("option", { name: "Cabin" });
  await user.selectOptions(
    within(link).getByLabelText("Media server"),
    "Cabin",
  );
  await within(link).findByRole("option", { name: "alice" });
  await user.selectOptions(within(link).getByLabelText("Media user"), "alice");
  await user.click(
    within(link).getByRole("button", { name: "Link media user" }),
  );
  expect(await screen.findByText(/, can sign in$/)).toBeVisible();
  await user.selectOptions(role, "reviewer");
  expect(within(form).getByText(/gets this role too/)).toHaveTextContent(
    "alice on Cabin can sign in as admin",
  );
});
