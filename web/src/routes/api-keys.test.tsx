import { expect, it, jest } from "@jest/globals";
import {
  act,
  screen,
  waitFor,
  within,
  type BoundFunctions,
  type queries,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { mockApiKey } from "../mocks/authority.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { server } from "../test/server.js";
import { openAccountMenu } from "../test/account-menu.js";
import { renderApp } from "../test/render-app.js";

const ALICE = "/admin/accounts/7a000000-0000-4000-8000-0000000000a1";
// The mock server refuses the keys of this one, as for more permissions.
const STRONGER = "/admin/accounts/7a000000-0000-4000-8000-000000000007";

const KEYS = "*/api/v1/me/api-keys";

function storedKey(
  id: number,
  more: Readonly<{
    created_at?: string;
    expires_at?: string;
    expired?: boolean;
  }>,
) {
  return {
    id: `7e000000-0000-4000-8000-00000000000${String(id)}`,
    name: "Backup script",
    created_at: "2026-12-01T12:00:00Z",
    expires_at: null,
    expired: false,
    ...more,
  };
}

async function fillForm(
  user: ReturnType<typeof userEvent.setup>,
  section: BoundFunctions<typeof queries>,
): Promise<void> {
  await user.click(section.getByRole("button", { name: "Create API key" }));
  const form = within(section.getByRole("form", { name: "Create API key" }));
  await user.type(form.getByLabelText("Name"), "Backup script");
  await user.click(form.getByRole("button", { name: "Create" }));
}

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
  const revoke = { name: /^Revoke Nightly report, created / };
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

it.each([
  ["permission_not_held", /has permissions that you do not have/],
  ["forbidden", /may not see these keys any more/],
])(
  "hides the keys and the question after the access is lost: %s",
  async (code, reason) => {
    const user = userEvent.setup();
    signInMockSession();
    const { queryClient } = renderApp(ALICE);
    const section = within(await keysSection());
    await user.click(
      await section.findByRole("button", { name: /^Revoke Nightly report/ }),
    );
    server.use(
      http.get("*/api/v1/accounts/:id/api-keys", () =>
        HttpResponse.json(
          { code, message: "no", request_id: "r" },
          { status: 403 },
        ),
      ),
    );
    await act(() =>
      queryClient.invalidateQueries({ queryKey: ["accounts", "api-keys"] }),
    );
    expect(await section.findByRole("alert")).toHaveTextContent(reason);
    expect(section.queryByText(/Nightly report/)).toBeNull();
    expect(section.queryByRole("button")).toBeNull();
  },
);

it("keeps the value of a key that is being made, and shows it at once", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/account");
  const section = within(await keysSection());
  await section.findByText("You have no API keys.");
  let answer = (): void => undefined;
  const asked = new Promise<void>((resolve) => {
    answer = resolve;
  });
  server.use(
    http.post(KEYS, async () => {
      await asked;
      return HttpResponse.json(
        { key: mockApiKey, api_key: storedKey(1, {}) },
        { status: 201 },
      );
    }),
    // The list does not answer, and nobody waits for it.
    http.get(KEYS, () => delay("infinite")),
  );
  await fillForm(user, section);
  expect(await section.findByRole("button", { name: "Cancel" })).toBeDisabled();
  answer();
  expect(await section.findByText(mockApiKey)).toBeVisible();
});

it("removes the value of a new key when it is revoked", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/account");
  const section = within(await keysSection());
  await fillForm(user, section);
  expect(await section.findByText(mockApiKey)).toBeVisible();
  await user.click(
    await section.findByRole("button", { name: /^Revoke Backup script/ }),
  );
  await user.click(section.getByRole("button", { name: "Revoke" }));
  expect(await section.findByText("You have no API keys.")).toBeVisible();
  expect(section.queryByText(mockApiKey)).toBeNull();
});

it("says that a key has ended, by the clock of the page or of the server", async () => {
  const soon = new Date(Date.now() - 90_000).toISOString();
  const later = new Date(Date.now() + 120_000).toISOString();
  signInMockSession();
  server.use(
    http.get(KEYS, () =>
      HttpResponse.json({
        items: [
          storedKey(1, { expires_at: soon }),
          storedKey(2, { expires_at: later, expired: true }),
          storedKey(3, { expires_at: later }),
        ],
      }),
    ),
  );
  renderApp("/account");
  const section = within(await keysSection());
  const rows = await section.findAllByRole("listitem");
  expect(rows.map((row) => row.textContent)).toEqual([
    expect.stringMatching(/Expired.*ended 1 min ago/),
    expect.stringMatching(/Expired.*ended just now/),
    expect.stringMatching(/^(?!.*Expired).*ends in [12] min/),
  ]);
});

it("tells two keys with one name apart", async () => {
  const user = userEvent.setup();
  signInMockSession();
  server.use(
    http.get(KEYS, () =>
      HttpResponse.json({
        items: [
          storedKey(1, { created_at: "2026-12-01T12:00:01Z" }),
          storedKey(2, { created_at: "2026-12-01T12:00:02Z" }),
        ],
      }),
    ),
  );
  renderApp("/account");
  const section = within(await keysSection());
  const buttons = await section.findAllByRole("button", {
    name: /^Revoke Backup script, created .*:0[12]/,
  });
  expect(new Set(buttons.map((button) => button.textContent)).size).toBe(2);
  await user.click(buttons[1] ?? document.body);
  expect(section.getByText(/It was created .*:02/)).toBeVisible();
});
