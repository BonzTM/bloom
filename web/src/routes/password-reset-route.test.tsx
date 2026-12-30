import { expect, it } from "@jest/globals";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { envelope, jsonApi } from "../mocks/handlers.js";
import { VALID_RESET_CODE } from "../mocks/people-handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const LINK = `/reset/${VALID_RESET_CODE}`;
const PASSWORD = "correct horse battery staple";

it("sets a new password without a sign-in and forgets the code", async () => {
  const user = userEvent.setup();
  const { queryClient, router } = renderApp(LINK);
  expect(
    await screen.findByRole("heading", { name: "Choose a new password" }),
  ).toBeVisible();
  expect(document.title).toBe("New password | Bloom");
  const input = screen.getByLabelText("New password");
  await user.type(input, "short");
  await user.click(screen.getByRole("button", { name: "Set new password" }));
  expect(input).toHaveAccessibleDescription(/at least 15 characters/);
  expect(input).toHaveFocus();

  await user.clear(input);
  await user.type(input, PASSWORD);
  await user.click(screen.getByRole("button", { name: "Set new password" }));
  expect(
    await screen.findByRole("heading", { name: "Your password is changed" }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe("/reset/done");
  expect(screen.getByRole("status")).toHaveTextContent("Sign in to Cabin");
  expect(screen.getByRole("link", { name: "Open Cabin" })).toHaveAttribute(
    "href",
    "https://watch.example",
  );
  const kept = JSON.stringify([
    queryClient
      .getMutationCache()
      .getAll()
      .map((mutation) => mutation.state),
    router.state.location,
  ]);
  expect(kept).not.toContain(PASSWORD);
  expect(kept).not.toContain(VALID_RESET_CODE);
});

it("keeps the form when the media server is down", async () => {
  const user = userEvent.setup();
  server.use(
    http.post(
      "*/api/v1/password-reset/:code",
      jsonApi(() => envelope(502, "media_server_failure", "Bad Gateway")),
      { once: true },
    ),
  );
  renderApp(LINK);
  await user.type(await screen.findByLabelText("New password"), PASSWORD);
  await user.click(screen.getByRole("button", { name: "Set new password" }));
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("Your link still works");
  expect(screen.getByLabelText("New password")).toHaveValue(PASSWORD);
  await user.click(screen.getByRole("button", { name: "Set new password" }));
  expect(
    await screen.findByRole("heading", { name: "Your password is changed" }),
  ).toBeVisible();
});

it.each(["/reset/nope", "/reset/AAAAAAAAAAAAAAAAAAAAAAAAAA"])(
  "explains a dead link at %s",
  async (path) => {
    renderApp(path);
    expect(
      await screen.findByRole("heading", { name: "Link not available" }),
    ).toBeVisible();
    expect(screen.getByRole("alert")).toHaveTextContent(/not valid/);
  },
);

it("offers a retry when the link cannot be checked", async () => {
  const user = userEvent.setup();
  server.use(
    http.get(
      "*/api/v1/password-reset/:code",
      jsonApi(() => envelope(429, "rate_limited", "slow down")),
      { once: true },
    ),
  );
  renderApp(LINK);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Too many attempts.",
  );
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByLabelText("New password")).toBeVisible();
});

it("links nowhere when no address is set or the state is not trusted", async () => {
  renderApp({
    pathname: "/reset/done",
    state: { server: { name: "Cabin", url: "javascript:alert(1)" } },
  });
  expect(await screen.findByText(/Sign in to your media server/)).toBeVisible();
  expect(screen.queryByRole("link", { name: /^Open/ })).not.toBeInTheDocument();
});
