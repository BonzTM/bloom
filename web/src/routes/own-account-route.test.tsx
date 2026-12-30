import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockCurrentPassword } from "../mocks/authority.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { mockMediaPassword, setMockMediaSignIn } from "../mocks/sign-in.js";
import { openAccountMenu } from "../test/account-menu.js";
import { renderApp } from "../test/render-app.js";

const LIVING_ROOM = "3d7f1a2b-0000-4000-8000-000000000002";

it("opens from the account menu for a person who may manage only that", async () => {
  const user = userEvent.setup();
  setMockPermissions(["account.manage.own"]);
  signInMockSession();
  renderApp();

  await openAccountMenu(user);
  await user.click(screen.getByRole("link", { name: "My account" }));

  expect(
    await screen.findByRole("heading", { name: "My account", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("My account | Bloom");
  expect(screen.getByText("Bloom password, Single sign-on")).toBeVisible();
});

it("changes the password only with the current one", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/account");

  await user.click(
    await screen.findByRole("button", { name: "Change password" }),
  );
  const form = screen.getByRole("form", { name: "Change password" });
  const fill = async (label: string, value: string): Promise<void> => {
    await user.clear(within(form).getByLabelText(label));
    await user.type(within(form).getByLabelText(label), value);
  };
  const submit = () =>
    user.click(within(form).getByRole("button", { name: "Change password" }));
  await fill("Current password", "wrong");
  await fill("New password", "a new long passphrase");
  await fill("Repeat new password", "something else");
  await submit();
  expect(
    within(form).getByText("The two new passwords are not the same."),
  ).toBeVisible();

  await fill("Repeat new password", "a new long passphrase");
  await submit();
  expect(
    await within(form).findByText("the current password is incorrect"),
  ).toBeVisible();

  await fill("Current password", mockCurrentPassword);
  await submit();
  expect(await screen.findByText(/^Your password is changed\./)).toBeVisible();
});

it("lists sessions and ends one of them", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/account");

  expect(await screen.findByText("Firefox on Linux")).toBeVisible();
  await user.click(
    await screen.findByRole("button", { name: "Sign out Chrome on Android" }),
  );
  await waitFor(() => {
    expect(screen.queryByText("Chrome on Android")).not.toBeInTheDocument();
  });
  // A session from before the last update is not listed, so the page says so
  // and still offers to end it.
  expect(
    screen.getByText(/has not used Bloom since the last update appears here/),
  ).toBeVisible();
  expect(
    screen.getByRole("button", { name: "Sign out everywhere else" }),
  ).toBeEnabled();
});

it("links a media user after its password proves it", async () => {
  const user = userEvent.setup();
  setMockMediaSignIn(LIVING_ROOM, { enabled: true, default_role_id: "" });
  signInMockSession();
  renderApp("/account");

  await user.click(
    await screen.findByRole("button", { name: "Link my Living room account" }),
  );
  const form = screen.getByRole("form", {
    name: "Link your Living room account",
  });
  await user.type(within(form).getByLabelText("Username"), "admin-tv");
  await user.type(within(form).getByLabelText("Password"), "wrong");
  await user.click(within(form).getByRole("button", { name: "Link account" }));
  expect(await within(form).findByRole("alert")).toHaveTextContent(
    "Your Bloom password is missing or incorrect.",
  );
  await user.type(
    within(form).getByLabelText("Your Bloom password"),
    mockCurrentPassword,
  );
  await user.click(within(form).getByRole("button", { name: "Link account" }));
  await waitFor(() => {
    expect(within(form).getByRole("alert")).toHaveTextContent(
      "The username or password is incorrect.",
    );
  });
  await user.clear(within(form).getByLabelText("Password"));
  await user.type(within(form).getByLabelText("Password"), mockMediaPassword);
  await user.click(within(form).getByRole("button", { name: "Link account" }));

  expect(
    await screen.findByText("Your Living room account is linked."),
  ).toBeVisible();
  expect(
    await screen.findByRole("button", { name: "Remove admin-tv" }),
  ).toBeVisible();

  // A password change shows the link and can remove it.
  await user.click(screen.getByRole("button", { name: "Change password" }));
  const change = screen.getByRole("form", { name: "Change password" });
  await user.type(
    within(change).getByLabelText("Current password"),
    mockCurrentPassword,
  );
  await user.type(within(change).getByLabelText("New password"), "a new one");
  await user.type(
    within(change).getByLabelText("Repeat new password"),
    "a new one",
  );
  await user.click(
    within(change).getByRole("checkbox", {
      name: "Remove admin-tv on Living room",
    }),
  );
  await user.click(
    within(change).getByRole("button", { name: "Change password" }),
  );
  await waitFor(() => {
    expect(
      screen.queryByRole("button", { name: "Remove admin-tv" }),
    ).not.toBeInTheDocument();
  });
});

it("removes a link after asking", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/account");

  await user.click(await screen.findByRole("button", { name: "Remove josh" }));
  const question = screen.getByRole("region", {
    name: "Remove josh on Cabin?",
  });
  await user.click(
    within(question).getByRole("button", { name: "Remove link" }),
  );
  expect(await screen.findByText("josh is no longer linked.")).toBeVisible();
});

it("offers My account only to people who may manage it", async () => {
  const user = userEvent.setup();
  setMockPermissions(["stats.read.own"]);
  signInMockSession();
  renderApp("/account");

  expect(
    await screen.findByText(/^You cannot change your own account\./),
  ).toHaveTextContent("Ask an administrator");
  expect(
    screen.queryByRole("button", { name: "Change password" }),
  ).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: /^Signed in as / }));
  expect(
    screen.queryByRole("link", { name: "My account" }),
  ).not.toBeInTheDocument();
});

it("lets someone without any role sign out", async () => {
  const user = userEvent.setup();
  setMockPermissions([]);
  signInMockSession();
  renderApp("/");

  await user.click(
    await screen.findByRole("button", { name: /^Signed in as / }),
  );
  await user.click(screen.getByRole("button", { name: "Sign out" }));
  expect(await screen.findByRole("link", { name: "Sign in" })).toBeVisible();
});
