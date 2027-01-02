import { beforeEach, expect, it } from "@jest/globals";
import type { QueryClient } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  MOCK_CONFIRM_CODE,
  setMockContact,
} from "../mocks/contact-handlers.js";
import { signInMockSession } from "../mocks/handlers.js";
import { setMockIndexerSites } from "../mocks/indexer-handlers.js";
import { setMockMediaSignIn } from "../mocks/sign-in.js";
import { renderApp } from "../test/render-app.js";

const LIVING_ROOM = "3d7f1a2b-0000-4000-8000-000000000002";

beforeEach(() => {
  signInMockSession();
});

// What the mutations that ended still hold while the page is open: what was sent, and the
// answer. A variable that is a function gets an API that writes down what it is asked to
// send.
function retained(queryClient: QueryClient): string[] {
  return queryClient
    .getMutationCache()
    .getAll()
    .map(({ state }) => {
      const sent: unknown[] = [];
      const recorder = new Proxy(
        {},
        {
          get:
            () =>
            (...values: unknown[]) => {
              sent.push(values);
              return Promise.resolve();
            },
        },
      );
      if (typeof state.variables === "function") {
        const change = state.variables as (api: unknown) => unknown;
        void change(recorder);
      }
      return `${state.status} ${JSON.stringify([state.variables, sent, state.data])}`;
    });
}

it("keeps no password after a refused password change", async () => {
  const user = userEvent.setup();
  const { queryClient } = renderApp("/account");
  await user.click(
    await screen.findByRole("button", { name: "Change password" }),
  );
  const form = screen.getByRole("form", { name: "Change password" });
  const fields = within(form);
  await user.type(fields.getByLabelText("Current password"), "old-secret");
  await user.type(fields.getByLabelText("New password"), "new-secret-phrase");
  await user.type(
    fields.getByLabelText("Repeat new password"),
    "new-secret-phrase",
  );
  await user.click(fields.getByRole("button", { name: "Change password" }));
  await fields.findByText("the current password is incorrect");

  expect(retained(queryClient)).toEqual(["error [null,[],null]"]);
});

it("keeps no password after a refused link to a media user", async () => {
  setMockMediaSignIn(LIVING_ROOM, { enabled: true, default_role_id: "" });
  const user = userEvent.setup();
  const { queryClient } = renderApp("/account");
  await user.click(
    await screen.findByRole("button", { name: "Link my Living room account" }),
  );
  const fields = within(
    screen.getByRole("form", { name: "Link your Living room account" }),
  );
  await user.type(fields.getByLabelText("Username"), "admin-tv");
  await user.type(fields.getByLabelText("Password"), "media-secret");
  await user.type(fields.getByLabelText("Your Bloom password"), "old-secret");
  await user.click(fields.getByRole("button", { name: "Link account" }));
  await fields.findByRole("alert");

  expect(retained(queryClient)).toEqual(["error [null,[],null]"]);
});

// The server refuses an address with a key in it, which an operator can paste by mistake.
it("keeps no address of a source for definitions", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  const { queryClient } = renderApp("/admin/indexers");
  await user.click(
    await screen.findByRole("button", { name: "Change source" }),
  );
  await user.click(screen.getByLabelText("Another address"));
  await user.type(
    screen.getByLabelText("Address"),
    "https://source.example.org/set.zip?key=pasted-key",
  );
  await user.click(screen.getByRole("button", { name: "Save and download" }));
  await screen.findByText(/Nothing was changed/);

  expect(retained(queryClient)).toEqual(["error [null,[],null]"]);
});

it("keeps no email address after the link is sent", async () => {
  const user = userEvent.setup();
  const { queryClient } = renderApp("/notifications");
  const fields = within(
    await screen.findByRole("form", { name: "Email address" }),
  );
  await user.type(fields.getByLabelText("Email address"), "mia@example.com");
  await user.click(fields.getByRole("button", { name: "Send link" }));
  await fields.findByText("Link sent to mia@example.com.");

  expect(retained(queryClient)).toEqual(["success [null,[],null]"]);
});

it("keeps no contact after the choice about problem reports", async () => {
  const user = userEvent.setup();
  setMockContact({ email: "mia@example.com", discord_id: "80351110224678912" });
  const { queryClient } = renderApp("/notifications");
  await user.click(
    await screen.findByRole("checkbox", { name: /^Send me an email/ }),
  );
  await screen.findByText("Your choice is saved.");

  expect(retained(queryClient)).toEqual(["success [null,[],null]"]);
});

it("keeps no code after an address is confirmed", async () => {
  const user = userEvent.setup();
  setMockContact({ pending_email: "mia@example.com" });
  const { queryClient } = renderApp(`/confirm-email/${MOCK_CONFIRM_CODE}`);
  await user.click(
    await screen.findByRole("button", { name: "Confirm address" }),
  );
  await screen.findByRole("heading", { name: "Your address is confirmed" });

  await waitFor(() => {
    expect(retained(queryClient)).toEqual(["success [null,[],null]"]);
  });
});
