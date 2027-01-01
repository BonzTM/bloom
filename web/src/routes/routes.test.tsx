import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  jsonApi,
  localProvider,
  mockAccount,
  mockSession,
  oidcProvider,
  setMockPermissions,
  setMockProviders,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { openAccountMenu } from "../test/account-menu.js";
import type { Session } from "../features/auth/api/auth-schemas.js";
import { authKeys } from "../features/auth/hooks/auth-queries.js";
import { createGate } from "../test/gate.js";
import { server } from "../test/server.js";

it("renders the home page with the server version from the API", async () => {
  renderApp();

  expect(
    screen.getByRole("heading", { name: "Bloom", level: 1 }),
  ).toBeVisible();
  expect(await screen.findByText(/Version 0\.1\.0-dev/)).toBeVisible();
  expect(screen.getByText("0123456")).toBeVisible();
  const main = within(screen.getByRole("main"));
  expect(
    main.getByRole("link", { name: "Sign in to get started" }),
  ).toHaveAttribute("href", "/login");
  // A visitor sees only the areas open to everyone.
  const nav = within(
    screen.getByRole("navigation", { name: "Main navigation" }),
  );
  expect(nav.getAllByRole("link").map((link) => link.textContent)).toEqual([
    "Home",
    "About",
  ]);
  expect(document.title).toBe("Home | Bloom");
});

it("shows the dashboard to a signed-in administrator", async () => {
  signInMockSession();
  renderApp();

  expect(
    await screen.findByRole("heading", { name: "Playing now", level: 2 }),
  ).toBeVisible();
  expect(
    screen.getByRole("heading", { name: "Trending", level: 2 }),
  ).toBeVisible();
  expect(
    screen.getByRole("heading", { name: "My requests", level: 2 }),
  ).toBeVisible();
  expect(await screen.findByRole("heading", { name: "alice" })).toBeVisible();
  // The mock trending row lists Heat more than once.
  const trending = await screen.findAllByRole("link", {
    name: "Heat (1995) Movie, Requested",
  });
  expect(trending[0]).toHaveAttribute("href", "/requests/movies/949");
  expect(
    await screen.findByRole("link", { name: "Inception (2010)" }),
  ).toBeVisible();
  expect(screen.getByRole("link", { name: "All playback" })).toHaveAttribute(
    "href",
    "/admin/playback",
  );
  // The sidebar lists each area once, in a fixed order.
  const nav = within(
    screen.getByRole("navigation", { name: "Main navigation" }),
  );
  expect(nav.getAllByRole("link").map((link) => link.textContent)).toEqual([
    "Home",
    "Movies",
    "Series",
    "Calendar",
    "Requests",
    "Playback",
    "Statistics",
    "Libraries",
    "Users",
    "Settings",
    "About",
  ]);
});

it("shows requests but not trending to an account that cannot request", async () => {
  setMockPermissions(["requests.read.own"]);
  signInMockSession();
  renderApp();

  expect(
    await screen.findByRole("heading", { name: "My requests", level: 2 }),
  ).toBeVisible();
  expect(
    screen.queryByRole("heading", { name: "Trending", level: 2 }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("heading", { name: "Playing now", level: 2 }),
  ).not.toBeInTheDocument();
  // Title pages need requests.create, so nothing here leads to one.
  expect(
    await screen.findByRole("heading", { name: "Inception (2010)", level: 3 }),
  ).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Inception (2010)" }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("link", { name: "Search for a title" }),
  ).not.toBeInTheDocument();
});

it("shows a viewer only the panels their permissions allow", async () => {
  setMockPermissions(["stats.read.own"]);
  signInMockSession();
  renderApp();

  expect(
    await screen.findByRole("heading", { name: "Bloom", level: 1 }),
  ).toBeVisible();
  await screen.findByText(/Version 0\.1\.0-dev/);
  expect(
    screen.queryByRole("heading", { name: "Playing now", level: 2 }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("heading", { name: "Trending", level: 2 }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("heading", { name: "My requests", level: 2 }),
  ).not.toBeInTheDocument();
  // Statistics leads to the account's own page; nothing else is offered.
  const nav = within(
    screen.getByRole("navigation", { name: "Main navigation" }),
  );
  expect(nav.getByRole("link", { name: "Statistics" })).toHaveAttribute(
    "href",
    "/statistics",
  );
  expect(nav.queryByRole("link", { name: "Playback" })).not.toBeInTheDocument();
});

it("navigates to the lazy about route and updates the page title", async () => {
  const user = userEvent.setup();
  renderApp();
  await screen.findByText(/Version 0\.1\.0-dev/);

  await user.click(screen.getByRole("link", { name: "About" }));

  expect(
    await screen.findByRole("heading", { name: "About Bloom", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("About | Bloom");
  expect(screen.getByRole("link", { name: "About" })).toHaveAttribute(
    "aria-current",
    "page",
  );
});

it("loads the about route from a cold deep link", async () => {
  renderApp("/about");

  expect(
    await screen.findByRole("heading", { name: "About Bloom", level: 1 }),
  ).toBeVisible();
  expect(screen.getByRole("link", { name: "Return to home" })).toBeVisible();
});

it("returns to the home page from the about route", async () => {
  const user = userEvent.setup();
  renderApp("/about");
  await screen.findByRole("heading", { name: "About Bloom", level: 1 });

  await user.click(screen.getByRole("link", { name: "Return to home" }));

  expect(
    await screen.findByRole("heading", { name: "Bloom", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Home | Bloom");
});

it("renders the not-found route for an unknown path inside the layout", async () => {
  renderApp("/no-such-page");

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The requested page does not exist",
  );
  expect(
    screen.getByRole("heading", { name: "Page not found", level: 1 }),
  ).toBeVisible();
  expect(
    screen.getByRole("navigation", { name: "Main navigation" }),
  ).toBeVisible();
  expect(document.title).toBe("Page not found | Bloom");
});

it("signs in from the login page and shows the account in the navigation", async () => {
  const user = userEvent.setup();
  renderApp("/login");

  expect(
    await screen.findByRole("heading", { name: "Sign in", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Sign in | Bloom");

  await user.type(screen.getByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "correct horse");
  await user.click(screen.getByRole("button", { name: "Sign in" }));

  expect(
    await screen.findByRole("heading", { name: "Bloom", level: 1 }),
  ).toBeVisible();
  expect(screen.getByText("Signed in as admin")).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Sign in" }),
  ).not.toBeInTheDocument();
});

it("keeps the person on the login page after a rejected sign-in", async () => {
  const user = userEvent.setup();
  renderApp("/login");
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  await user.type(screen.getByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "wrong");
  await user.click(screen.getByRole("button", { name: "Sign in" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The username or password is incorrect.",
  );
  expect(screen.getByLabelText("Username")).toHaveValue("admin");
  expect(document.title).toBe("Sign in | Bloom");
});

it("shows the retry delay when the server rate limits sign-in", async () => {
  const user = userEvent.setup();
  renderApp("/login");
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  await user.type(screen.getByLabelText("Username"), "locked");
  await user.type(screen.getByLabelText("Password"), "anything");
  await user.click(screen.getByRole("button", { name: "Sign in" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Try again in 30 seconds.",
  );
});

it("signs out from the navigation and offers sign-in again", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp();

  await openAccountMenu(user);
  await user.click(screen.getByRole("button", { name: "Sign out" }));

  expect(await screen.findByRole("link", { name: "Sign in" })).toBeVisible();
  expect(screen.queryByText("Signed in as admin")).not.toBeInTheDocument();
});

it("sends an already signed-in visitor away from the login page", async () => {
  signInMockSession();
  renderApp("/login");

  expect(
    await screen.findByRole("heading", { name: "Bloom", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Home | Bloom");
});

it("returns to the page that asked for sign-in", async () => {
  const user = userEvent.setup();
  renderApp({ pathname: "/login", state: { from: "/about" } });
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  await user.type(screen.getByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "correct horse");
  await user.click(screen.getByRole("button", { name: "Sign in" }));

  expect(
    await screen.findByRole("heading", { name: "About Bloom", level: 1 }),
  ).toBeVisible();
});

it("ignores a hostile return destination and goes home", async () => {
  const user = userEvent.setup();
  renderApp({ pathname: "/login", state: { from: "https://evil.example/" } });
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  await user.type(screen.getByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "correct horse");
  await user.click(screen.getByRole("button", { name: "Sign in" }));

  expect(
    await screen.findByRole("heading", { name: "Bloom", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Home | Bloom");
});

it("treats a malformed sign-in response as a failure, not a session", async () => {
  const user = userEvent.setup();
  server.use(
    http.post(
      "*/api/v1/auth/login",
      jsonApi(() => HttpResponse.json({ account: { id: mockAccount.id } })),
    ),
  );
  renderApp("/login");
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  await user.type(screen.getByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "correct horse");
  await user.click(screen.getByRole("button", { name: "Sign in" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Sign-in failed. Please try again.",
  );
  expect(document.title).toBe("Sign in | Bloom");
});

it("moves focus to the main region after navigation", async () => {
  const user = userEvent.setup();
  renderApp();
  await screen.findByText(/Version 0\.1\.0-dev/);

  await user.click(screen.getByRole("link", { name: "About" }));
  await screen.findByRole("heading", { name: "About Bloom", level: 1 });

  expect(screen.getByRole("main")).toHaveFocus();
});

it("brings the person back to the page where they chose to sign in", async () => {
  const user = userEvent.setup();
  renderApp("/about");
  await screen.findByRole("heading", { name: "About Bloom", level: 1 });

  await user.click(await screen.findByRole("link", { name: "Sign in" }));
  await screen.findByRole("heading", { name: "Sign in", level: 1 });
  await user.type(screen.getByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "correct horse");
  await user.click(screen.getByRole("button", { name: "Sign in" }));

  expect(
    await screen.findByRole("heading", { name: "About Bloom", level: 1 }),
  ).toBeVisible();
  expect(screen.getByText("Signed in as admin")).toBeVisible();
});

it("does not redirect while a sign-in is still pending, then redirects exactly once", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  server.use(
    http.post(
      "*/api/v1/auth/login",
      jsonApi(async () => {
        await gate.wait;
        signInMockSession();
        return HttpResponse.json(mockSession);
      }),
    ),
  );
  const { queryClient, router } = renderApp("/login");
  await screen.findByRole("heading", { name: "Sign in", level: 1 });
  let arrivals = 0;
  let previous = router.state.location.key;
  const unsubscribe = router.subscribe((state) => {
    if (state.location.key !== previous) {
      previous = state.location.key;
      if (state.location.pathname === "/") {
        arrivals += 1;
      }
    }
  });

  await user.type(screen.getByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "correct horse");
  await user.click(screen.getByRole("button", { name: "Sign in" }));
  await screen.findByRole("button", { name: "Signing in…" });

  // A stale cached account must not eject the person mid sign-in.
  queryClient.setQueryData<Session | null>(authKeys.session(), mockSession);
  expect(
    screen.getByRole("heading", { name: "Sign in", level: 1 }),
  ).toBeVisible();

  gate.open();
  expect(
    await screen.findByRole("heading", { name: "Bloom", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Home | Bloom");
  expect(arrivals).toBe(1);
  unsubscribe();
});

it("lets the person correct a rejected password and sign in with Enter", async () => {
  const user = userEvent.setup();
  renderApp("/login");
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  await user.type(screen.getByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "wrong{Enter}");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The username or password is incorrect.",
  );

  await user.clear(screen.getByLabelText("Password"));
  await user.type(screen.getByLabelText("Password"), "correct horse{Enter}");

  expect(
    await screen.findByRole("heading", { name: "Bloom", level: 1 }),
  ).toBeVisible();
  expect(screen.getByText("Signed in as admin")).toBeVisible();
});

it("offers single sign-on when the server enables it, returning to the page that asked", async () => {
  setMockProviders([localProvider, oidcProvider]);
  renderApp({ pathname: "/login", state: { from: "/about" } });
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  const button = await screen.findByRole("button", {
    name: "Continue with Homelab SSO",
  });
  const form = button.closest("form");
  expect(form).toHaveAttribute("method", "post");
  expect(form).toHaveAttribute(
    "action",
    "http://localhost/api/v1/auth/oidc/start",
  );
  expect(form?.querySelector('input[name="return_to"]')).toHaveValue("/about");
  expect(screen.getByLabelText("Username")).toBeVisible();
});

it("shows only the password form when single sign-on is not enabled", async () => {
  renderApp("/login");
  await screen.findByRole("heading", { name: "Sign in", level: 1 });
  await screen.findByLabelText("Username");

  expect(
    screen.queryByRole("button", { name: /Continue with/ }),
  ).not.toBeInTheDocument();
});

it("keeps password sign-in available when the provider list cannot load", async () => {
  server.use(
    http.get(
      "*/api/v1/auth/providers",
      jsonApi(() => new HttpResponse("upstream down", { status: 502 })),
    ),
  );
  renderApp("/login");

  expect(await screen.findByLabelText("Username")).toBeVisible();
  expect(
    screen.queryByRole("button", { name: /Continue with/ }),
  ).not.toBeInTheDocument();
});

it("explains a failed single sign-on attempt sent back by the server", async () => {
  renderApp("/login?error=unknown_identity");
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  expect(screen.getByRole("alert")).toHaveTextContent(
    "not linked to a Bloom account",
  );
  expect(screen.getByLabelText("Username")).toBeVisible();
});

it.each([
  ["an external URL", { from: "https://evil.example/" }, "/"],
  ["a protocol-relative URL", { from: "//evil.example/" }, "/"],
  [
    "a query and fragment",
    { from: "/stats?range=7d#top" },
    "/stats?range=7d#top",
  ],
])(
  "posts a validated return path to the single sign-on start for %s",
  async (_label, state, expected) => {
    setMockProviders([localProvider, oidcProvider]);
    renderApp({ pathname: "/login", state });

    const button = await screen.findByRole("button", {
      name: "Continue with Homelab SSO",
    });
    const form = button.closest("form");
    expect(form).toHaveAttribute(
      "action",
      "http://localhost/api/v1/auth/oidc/start",
    );
    expect(form?.querySelector('input[name="return_to"]')).toHaveValue(
      expected,
    );
  },
);

it.each([
  ["an unknown code", "error=something_else"],
  ["a hostile value", "error=%3Cscript%3Ealert(1)%3C%2Fscript%3E"],
  ["an oversized value", `error=${"a".repeat(65)}`],
])(
  "shows one generic alert and never the raw value for %s",
  async (_label, query) => {
    renderApp(`/login?${query}`);
    await screen.findByRole("heading", { name: "Sign in", level: 1 });

    const alerts = screen.getAllByRole("alert");
    expect(alerts).toHaveLength(1);
    expect(alerts[0]).toHaveTextContent(
      "Single sign-on failed. Please try again.",
    );
    expect(document.body.textContent).not.toContain("something_else");
    expect(document.body.textContent).not.toContain("<script>");
  },
);

it("shows no single sign-on alert without an error code", async () => {
  renderApp("/login");
  await screen.findByRole("heading", { name: "Sign in", level: 1 });

  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});
