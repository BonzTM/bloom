import { beforeEach, expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import {
  localProvider,
  oidcProvider,
  setMockProviders,
  signInMockSession,
} from "../mocks/handlers.js";
import {
  mockMediaPassword,
  mockMediaUsers,
  setMockMediaSignIn,
} from "../mocks/sign-in.js";
import { renderApp } from "../test/render-app.js";

const server = { id: "3d7f1a2b-0000-4000-8000-000000000001", name: "Cabin" };

beforeEach(() => {
  setMockMediaSignIn(server.id, { enabled: true, default_role_id: "" });
});

async function submitMediaSignIn(
  user: UserEvent,
  username: string,
  password: string = mockMediaPassword,
): Promise<void> {
  await user.click(
    await screen.findByRole("button", { name: `Sign in with ${server.name}` }),
  );
  await user.type(screen.getByLabelText("Username"), username);
  await user.type(screen.getByLabelText("Password"), password);
  await user.click(screen.getByRole("button", { name: "Sign in" }));
}

it("offers one button for each way to sign in", async () => {
  setMockProviders([localProvider, oidcProvider]);
  renderApp("/login");

  const choices = await screen.findByRole("region", {
    name: "Ways to sign in",
  });
  expect(
    within(choices)
      .getAllByRole("button")
      .map((button) => button.textContent),
  ).toEqual([
    `Sign in with ${server.name}`,
    "Continue with Homelab SSO",
    "Bloom account",
  ]);
  expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
});

it("signs in with a media-server account", async () => {
  const user = userEvent.setup();
  renderApp("/login");

  await submitMediaSignIn(user, mockMediaUsers.linked);

  expect(
    await screen.findByRole("button", { name: /^Signed in as / }),
  ).toBeVisible();
});

it("explains a refused takeover, a wrong password, and a server that is down", async () => {
  const user = userEvent.setup();
  renderApp("/login");

  await submitMediaSignIn(user, mockMediaUsers.conflict);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "A Bloom account already uses this username.",
  );

  await user.click(
    screen.getByRole("button", { name: "Other ways to sign in" }),
  );
  await submitMediaSignIn(user, mockMediaUsers.linked, "wrong");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The username or password is incorrect.",
  );

  await user.click(
    screen.getByRole("button", { name: "Other ways to sign in" }),
  );
  await submitMediaSignIn(user, mockMediaUsers.serverDown);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    `${server.name} is not answering`,
  );
});

it("keeps the Bloom password form one step away", async () => {
  const user = userEvent.setup();
  renderApp("/login");

  await user.click(
    await screen.findByRole("button", { name: "Bloom account" }),
  );

  expect(
    screen.getByRole("heading", { name: "Bloom account" }),
  ).toBeInTheDocument();
  expect(screen.getByLabelText("Password")).toBeInTheDocument();
});

it("lets an operator turn sign-in on and warns about an administrative role", async () => {
  const user = userEvent.setup();
  setMockMediaSignIn(server.id, { enabled: false, default_role_id: "" });
  signInMockSession();
  renderApp("/admin/media-servers");

  await user.click(
    await screen.findByRole("button", { name: `Sign-in with ${server.name}` }),
  );
  const form = await screen.findByRole("form", {
    name: `Sign-in with ${server.name}`,
  });
  const matching = within(form).getByRole("checkbox", {
    name: "Link accounts to Cabin users with the same username",
  });
  expect(matching).toHaveAccessibleDescription(/always the same person/);
  await user.click(
    within(form).getByRole("checkbox", { name: /^People can sign in/ }),
  );
  const role = within(form).getByLabelText("Role for new accounts");
  await user.selectOptions(role, "admin");
  expect(within(form).getByRole("alert")).toHaveTextContent(
    "able to administer Bloom",
  );
  await user.selectOptions(role, "member");
  expect(within(form).queryByRole("alert")).not.toBeInTheDocument();
  await user.click(within(form).getByRole("button", { name: "Save sign-in" }));

  expect(
    await within(form).findByText("Sign-in settings saved."),
  ).toBeInTheDocument();
});

it("opens with the media server that a link names", async () => {
  renderApp(`/login?server=${server.id}`);
  expect(
    await screen.findByRole("heading", {
      name: `Sign in with ${server.name}`,
    }),
  ).toBeVisible();
  expect(screen.getByLabelText("Password")).toBeVisible();
});

it("ignores a link to a server that offers no sign-in", async () => {
  renderApp("/login?server=somewhere-else");
  expect(
    await screen.findByRole("region", { name: "Ways to sign in" }),
  ).toBeVisible();
});
