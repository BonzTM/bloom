import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import {
  envelope,
  jsonApi,
  setMockPermissions,
  signInMockSession,
  VALID_INVITE_CODE,
} from "../mocks/handlers.js";
import {
  setMockOwnSignupHelp,
  setMockSignupHelp,
} from "../mocks/signup-help.js";
import { openAccountMenu } from "../test/account-menu.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";
const LIVING_ROOM = "3d7f1a2b-0000-4000-8000-000000000002";
const HOSTILE = [
  "Get **the app** [here](https://example.com/app).",
  "",
  "- <script>window.hacked = true</script>",
  '- <img src=x onerror="window.hacked = true">',
  "- [bad](JaVaScRiPt:window.hacked=true)",
  "- [worse](data:text/html,<script>window.hacked=true</script>)",
].join("\n");

async function signUp(): Promise<void> {
  const user = userEvent.setup();
  renderApp(`/invite/${VALID_INVITE_CODE}`);
  await user.type(await screen.findByLabelText("Username"), "alice");
  await user.type(
    screen.getByLabelText("Password"),
    "correct horse battery staple",
  );
  await user.click(screen.getByRole("button", { name: "Create my account" }));
  await screen.findByRole("heading", { name: "Your account is ready" });
}

// Everything that could run or lead somewhere, apart from the one real link.
function expectNothingRuns(): void {
  expect(screen.getByRole("link", { name: "here" })).toHaveAttribute(
    "href",
    "https://example.com/app",
  );
  expect(document.querySelectorAll("script, img, [onerror]")).toHaveLength(0);
  for (const link of document.querySelectorAll("a")) {
    expect(link.protocol).toMatch(/^https?:$/);
  }
  expect(
    screen.getByText(/<script>window.hacked = true<\/script>/),
  ).toBeVisible();
  expect(window).not.toHaveProperty("hacked");
}

it("AC-10: shows a guest the text of their server below today's help", async () => {
  setMockSignupHelp(CABIN, HOSTILE);
  setMockSignupHelp(LIVING_ROOM, "Another server.");
  await signUp();

  const signIn = screen.getByText(/Sign in to Cabin as/);
  const back = screen.getByRole("link", { name: "Back to Bloom" });
  const help = screen.getByText("the app");
  expect(help.tagName).toBe("STRONG");
  for (const earlier of [signIn, back]) {
    expect(
      earlier.compareDocumentPosition(help) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).not.toBe(0);
  }
  expect(screen.queryByText("Another server.")).not.toBeInTheDocument();
  expectNothingRuns();
});

it("AC-10: shows nothing new without a text", async () => {
  await signUp();
  expect(document.querySelector(".help-text")).toBeNull();
});

it("AC-10: lets a linked account open the help again", async () => {
  const user = userEvent.setup();
  setMockOwnSignupHelp([
    {
      media_server_id: CABIN,
      media_server_name: "Cabin",
      media_server_url: "https://watch.example",
      username: "mia",
      text: HOSTILE,
    },
  ]);
  setMockPermissions(["requests.read.own"]);
  signInMockSession();
  renderApp();
  await openAccountMenu(user);
  await user.click(await screen.findByRole("link", { name: "Sign-in help" }));

  const section = await screen.findByRole("region", { name: "Cabin" });
  expect(within(section).getByText(/Sign in to Cabin as/)).toHaveTextContent(
    "Sign in to Cabin as mia with the password you chose.",
  );
  expect(
    within(section).getByRole("link", { name: "Open Cabin" }),
  ).toHaveAttribute("href", "https://watch.example");
  expectNothingRuns();
});

it("AC-10: offers no help to an account without one", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/sign-in-help");
  expect(
    await screen.findByText("There is no help for you here."),
  ).toBeVisible();
  await openAccountMenu(user);
  expect(
    screen.queryByRole("link", { name: "Sign-in help" }),
  ).not.toBeInTheDocument();
});

it("AC-10: sends an anonymous visitor to sign in", async () => {
  const { router } = renderApp("/sign-in-help");
  await waitFor(() => {
    expect(router.state.location.pathname).toBe("/login");
  });
});

it("says when the help cannot be loaded", async () => {
  signInMockSession();
  server.use(
    http.get(
      "*/api/v1/me/signup-help",
      jsonApi(() => envelope(500, "internal", "failed")),
    ),
  );
  renderApp("/sign-in-help");
  expect(await screen.findByRole("alert")).toHaveTextContent(/The help/);
});

it("lets an operator write, keep, and remove the text", async () => {
  const user = userEvent.setup();
  setMockSignupHelp(CABIN, "Old text");
  signInMockSession();
  renderApp("/admin/media-servers");
  const open = await screen.findByRole("button", {
    name: "Signup help of Cabin",
  });
  await user.click(open);
  expect(
    screen.getByRole("heading", { name: "Signup help of Cabin" }),
  ).toHaveFocus();
  const field = await screen.findByLabelText("Help text");
  expect(field).toHaveValue("Old text");

  await user.clear(field);
  await user.click(field);
  await user.paste("a".repeat(10_001));
  await user.click(screen.getByRole("button", { name: "Save help" }));
  expect(screen.getByText("Use at most 10,000 characters.")).toBeVisible();
  expect(field).toHaveAttribute("aria-invalid", "true");
  expect(screen.queryByText("Signup help saved.")).not.toBeInTheDocument();

  await user.clear(field);
  await user.type(field, "New text");
  await user.click(screen.getByRole("button", { name: "Save help" }));
  expect(await screen.findByText("Signup help saved.")).toBeVisible();

  await user.click(screen.getByRole("button", { name: "Sign-in with Cabin" }));
  expect(
    await screen.findByRole("form", { name: "Sign-in with Cabin" }),
  ).toBeVisible();
  await user.click(open);
  expect(await screen.findByLabelText("Help text")).toHaveValue("New text");
});
