import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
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
  signupHelpForGuests,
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

const CABIN_HELP = {
  media_server_id: CABIN,
  media_server_name: "Cabin",
  media_server_url: "https://watch.example",
  username: "mia",
  text: HOSTILE,
};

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
  setMockOwnSignupHelp([CABIN_HELP]);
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
    await screen.findByText("There is no help text for you to read."),
  ).toBeVisible();
  expect(
    screen.queryByRole("heading", { name: "Access denied" }),
  ).not.toBeInTheDocument();
  await openAccountMenu(user);
  expect(
    screen.queryByRole("link", { name: "Sign-in help" }),
  ).not.toBeInTheDocument();
});

// A reader who read the help, left the page, and lost access in the meantime.
async function reopenAfter(lose: () => void): Promise<void> {
  const user = userEvent.setup();
  setMockOwnSignupHelp([CABIN_HELP]);
  signInMockSession();
  renderApp("/sign-in-help");
  expect(await screen.findByText("the app")).toBeVisible();
  await user.click(screen.getByRole("link", { name: "About" }));
  await screen.findByRole("heading", { name: /About/, level: 1 });
  lose();
  await openAccountMenu(user);
  const shown: string[] = [];
  const watcher = new MutationObserver(() => {
    shown.push(document.body.textContent);
  });
  watcher.observe(document.body, { childList: true, subtree: true });
  await user.click(screen.getByRole("link", { name: "Sign-in help" }));
  await screen.findByRole("heading", { name: /Sign-in help|Access denied/ });
  await waitFor(() => {
    expect(screen.queryByText("Loading the help…")).not.toBeInTheDocument();
  });
  watcher.disconnect();
  // Not even for a moment: the old text may be gone for a reason.
  expect(shown.length).toBeGreaterThan(0);
  expect(shown.filter((text) => text.includes("the app"))).toEqual([]);
}

it("AC-10: shows nothing to a reader whose link or text is gone", async () => {
  await reopenAfter(() => {
    setMockOwnSignupHelp([]);
  });
  expect(
    screen.getByText("There is no help text for you to read."),
  ).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Sign-in help" }),
  ).not.toBeInTheDocument();
});

it("AC-10: denies a reader who gets a 403", async () => {
  await reopenAfter(() => {
    server.use(
      http.get(
        "*/api/v1/me/signup-help",
        jsonApi(() => envelope(403, "forbidden", "no permission")),
      ),
    );
  });
  expect(screen.getByRole("heading", { name: "Access denied" })).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Sign-in help" }),
  ).not.toBeInTheDocument();
});

it("AC-10: shows no old text when the server does not answer", async () => {
  await reopenAfter(() => {
    server.use(
      http.get(
        "*/api/v1/me/signup-help",
        jsonApi(() => envelope(500, "internal", "failed")),
      ),
    );
  });
  expect(screen.getByRole("alert")).toHaveTextContent(/The help/);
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

async function openCabin(user: UserEvent) {
  await user.click(
    await screen.findByRole("button", { name: "Sign-in with Cabin" }),
  );
  return screen.findByRole("region", { name: "Signup help" });
}

it("lets an operator write, keep, and remove the text", async () => {
  const user = userEvent.setup();
  setMockSignupHelp(CABIN, "Old text");
  signInMockSession();
  renderApp("/admin/media-servers");
  const help = within(await openCabin(user));
  const field = await help.findByLabelText("Help text");
  expect(field).toHaveValue("Old text");
  const save = async (): Promise<void> => {
    await user.click(help.getByRole("button", { name: "Save help" }));
  };

  await user.clear(field);
  await user.click(field);
  await user.paste("a".repeat(10_001));
  await save();
  expect(help.getByText("Use at most 10,000 characters.")).toBeVisible();
  expect(field).toHaveAttribute("aria-invalid", "true");
  expect(signupHelpForGuests(CABIN)).toEqual({ signup_help: "Old text" });

  await user.clear(field);
  await user.type(field, "New text");
  await save();
  expect(await help.findByText("Signup help saved.")).toBeVisible();
  expect(signupHelpForGuests(CABIN)).toEqual({ signup_help: "New text" });

  await user.clear(field);
  await save();
  await waitFor(() => {
    expect(signupHelpForGuests(CABIN)).toBeUndefined();
  });
  expect(await help.findByText("Signup help saved.")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Close" }));
  const again = within(await openCabin(user));
  expect(await again.findByLabelText("Help text")).toHaveValue("");
});

it("keeps both settings of a server in one panel without a new button", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/media-servers");
  const row = await screen.findByRole("row", { name: /^Cabin/ });
  expect(
    within(row)
      .getAllByRole("button")
      .map((button) => button.textContent),
  ).toEqual([
    "Set the public address of Cabin",
    "Sign-in with Cabin",
    expect.stringMatching(/^Remove/),
  ]);
  const help = within(await openCabin(user));
  expect(await help.findByRole("button", { name: "Save help" })).toBeVisible();
  const signIn = await screen.findByRole("form", {
    name: "Sign-in with Cabin",
  });
  await user.click(
    within(signIn).getByRole("button", { name: "Save sign-in" }),
  );
  expect(
    await within(signIn).findByText("Sign-in settings saved."),
  ).toBeVisible();
  expect(help.queryByText("Signup help saved.")).not.toBeInTheDocument();
});

it("keeps no saved text after sign-out", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { queryClient } = renderApp("/admin/media-servers");
  const help = within(await openCabin(user));
  await user.type(await help.findByLabelText("Help text"), "Only for guests");
  await user.click(help.getByRole("button", { name: "Save help" }));
  expect(await help.findByText("Signup help saved.")).toBeVisible();
  const kept = (): string =>
    JSON.stringify([
      queryClient
        .getMutationCache()
        .getAll()
        .map((mutation) => mutation.state),
      queryClient
        .getQueryCache()
        .getAll()
        .map((query) => query.state.data),
    ]);
  const mutations = (): string =>
    JSON.stringify(
      queryClient
        .getMutationCache()
        .getAll()
        .map((mutation) => mutation.state),
    );
  expect(kept()).toContain("Only for guests");
  expect(mutations()).not.toContain("Only for guests");

  await openAccountMenu(user);
  await user.click(screen.getByRole("button", { name: "Sign out" }));
  await waitFor(() => {
    expect(kept()).not.toContain("Only for guests");
  });
});
