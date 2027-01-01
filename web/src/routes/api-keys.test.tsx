import { expect, it, jest } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockApiKey } from "../mocks/authority.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { openAccountMenu } from "../test/account-menu.js";
import { renderApp } from "../test/render-app.js";

const ALICE = "/admin/accounts/7a000000-0000-4000-8000-0000000000a1";
// The mock server refuses the keys of this one, as for more permissions.
const STRONGER = "/admin/accounts/7a000000-0000-4000-8000-000000000007";

async function keysSection(): Promise<HTMLElement> {
  const heading = await screen.findByRole("heading", { name: "API keys" });
  const section = heading.closest("section");
  if (section === null) {
    throw new Error("the heading has no section");
  }
  return section;
}

it("OP-8: shows a new key once and then only its name", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/account");
  const section = within(await keysSection());
  expect(await section.findByText("You have no API keys.")).toBeVisible();
  expect(
    section.getByText(
      /stop while your account is disabled, and work again when it is enabled/,
    ),
  ).toBeVisible();

  await user.click(section.getByRole("button", { name: "Create API key" }));
  const form = within(section.getByRole("form", { name: "Create API key" }));
  await user.click(form.getByRole("button", { name: "Create" }));
  expect(form.getByText("Enter a name.")).toBeVisible();
  await user.type(form.getByLabelText("Name"), "Backup script");
  await user.selectOptions(form.getByLabelText("Ends"), "Never");
  await user.click(form.getByRole("button", { name: "Create" }));

  const shown = await section.findByRole("heading", {
    name: "Key for Backup script",
  });
  expect(shown).toHaveFocus();
  expect(section.getByText(mockApiKey)).toBeVisible();
  const write = jest
    .spyOn(navigator.clipboard, "writeText")
    .mockResolvedValue(undefined);
  await user.click(section.getByRole("button", { name: "Copy key" }));
  expect(await section.findByText("Key copied.")).toBeVisible();
  expect(write).toHaveBeenCalledWith(mockApiKey);
  await user.click(section.getByRole("button", { name: "Dismiss" }));
  expect(screen.queryByText(mockApiKey)).not.toBeInTheDocument();
  expect(section.getByText(/never ends/)).toBeVisible();
});

it("says why no more keys can be made", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/account");
  const section = within(await keysSection());
  await user.click(section.getByRole("button", { name: "Create API key" }));
  const form = within(section.getByRole("form", { name: "Create API key" }));
  await user.type(form.getByLabelText("Name"), "One too many");
  await user.click(form.getByRole("button", { name: "Create" }));
  expect(await form.findByRole("alert")).toHaveTextContent(
    "You have 25 API keys, which is the limit.",
  );
});

it("lets a person with only this permission reach their keys", async () => {
  const user = userEvent.setup();
  setMockPermissions(["api_keys.manage.own"]);
  signInMockSession();
  renderApp();
  await openAccountMenu(user);
  await user.click(screen.getByRole("link", { name: "My account" }));
  expect(await keysSection()).toBeVisible();
  expect(screen.queryByText("Where you are signed in")).toBeNull();
});

it("hides the keys from a person without the permission", async () => {
  setMockPermissions(["account.manage.own"]);
  signInMockSession();
  renderApp("/account");
  expect(await screen.findByText("Where you are signed in")).toBeVisible();
  expect(screen.queryByRole("heading", { name: "API keys" })).toBeNull();
});

it("revokes the key of somebody else after a question", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp(ALICE);
  const section = within(await keysSection());
  const revoke = { name: "Revoke Nightly report" };
  await user.click(await section.findByRole("button", revoke));
  expect(
    section.getByText(/stops at its next call\. This cannot be undone\./),
  ).toBeVisible();
  await user.click(section.getByRole("button", { name: "Cancel" }));
  await user.click(section.getByRole("button", revoke));
  await user.click(section.getByRole("button", { name: "Revoke" }));
  await waitFor(() => {
    expect(section.getByText("alice has no API keys.")).toBeVisible();
  });
  expect(section.queryByRole("button", { name: "Create API key" })).toBeNull();
});

it("OP-17: says why the keys of a person with more permissions are hidden", async () => {
  signInMockSession();
  renderApp(STRONGER);
  const section = within(await keysSection());
  expect(await section.findByRole("alert")).toHaveTextContent(
    "This account has permissions that you do not have",
  );
  expect(section.queryByRole("button")).toBeNull();
});
