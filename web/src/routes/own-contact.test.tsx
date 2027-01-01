import { beforeEach, expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  MOCK_CONFIRM_CODE,
  setMockContact,
} from "../mocks/contact-handlers.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const CAROL = "/admin/accounts/7a000000-0000-4000-8000-0000000000c1";

beforeEach(() => {
  signInMockSession();
});

it("AC-5 sends a link and shows the address that waits", async () => {
  const user = userEvent.setup();
  renderApp("/notifications");
  const form = await screen.findByRole("form", { name: "Email address" });
  expect(within(form).getByText("No confirmed address.")).toBeVisible();

  const field = within(form).getByLabelText("Email address");
  await user.type(field, "mia");
  await user.click(within(form).getByRole("button", { name: "Send link" }));
  expect(await within(form).findByRole("alert")).toHaveTextContent(
    "Enter one complete email address",
  );

  await user.type(field, "@example.com");
  await user.click(within(form).getByRole("button", { name: "Send link" }));
  expect(
    await within(form).findByText("Link sent to mia@example.com."),
  ).toHaveRole("status");
  expect(await within(form).findByText(/waits for you/)).toHaveTextContent(
    "mia@example.com waits for you to open its link",
  );
});

it("AC-5 confirms only after the person presses the button", async () => {
  const user = userEvent.setup();
  setMockContact({ pending_email: "mia@example.com" });
  renderApp(`/confirm-email/${MOCK_CONFIRM_CODE}`);
  await user.click(
    await screen.findByRole("button", { name: "Confirm address" }),
  );
  expect(
    await screen.findByRole("heading", { name: "Your address is confirmed" }),
  ).toBeVisible();
  await user.click(
    screen.getByRole("link", { name: "Choose what Bloom tells you about" }),
  );
  expect(await screen.findByText(/Messages to you go to/)).toHaveTextContent(
    "mia@example.com",
  );
});

it("AC-5 says the same about every link that does not work", async () => {
  const user = userEvent.setup();
  renderApp(`/confirm-email/${MOCK_CONFIRM_CODE}`);
  await user.click(
    await screen.findByRole("button", { name: "Confirm address" }),
  );
  expect(
    await screen.findByRole("heading", { name: "Link not available" }),
  ).toBeVisible();
});

it("AC-5 lets a person remove their address and their Discord ID", async () => {
  const user = userEvent.setup();
  setMockContact({ email: "mia@example.com", discord_id: "80351110224678912" });
  renderApp("/notifications");
  await user.click(
    await screen.findByRole("button", { name: "Remove email address" }),
  );
  expect(await screen.findByText("No confirmed address.")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Remove Discord ID" }));
  expect(
    await screen.findByText("No Discord ID. An administrator can add yours."),
  ).toBeVisible();
});

it("AC-6 lets a person choose how they hear about their report", async () => {
  const user = userEvent.setup();
  setMockContact({ email: "mia@example.com", discord_id: "80351110224678912" });
  renderApp("/notifications");
  const email = await screen.findByRole("checkbox", {
    name: /^Send me an email/,
  });
  const mention = screen.getByRole("checkbox", {
    name: /^Mention me on Discord/,
  });
  expect(email).toBeChecked();
  expect(mention).not.toBeChecked();
  expect(mention).toHaveAccessibleName(
    expect.stringContaining(
      "Everybody in the shared channel then sees that you reported the problem",
    ),
  );
  await user.click(email);
  expect(await screen.findByText("Your choice is saved.")).toBeVisible();
  expect(email).not.toBeChecked();
  expect(email).toHaveFocus();
  expect(mention).not.toBeChecked();
  await user.click(mention);
  await waitFor(() => {
    expect(mention).toBeChecked();
  });
  // One choice never changes the other.
  expect(email).not.toBeChecked();
  expect(screen.getByText("mia@example.com")).toBeVisible();
});

it("AC-6 keeps the stored choice when saving fails", async () => {
  const user = userEvent.setup();
  server.use(
    http.put(
      "*/api/v1/me/contact/problem-reports",
      () => new HttpResponse(null, { status: 500 }),
    ),
  );
  renderApp("/notifications");
  const email = await screen.findByRole("checkbox", {
    name: /^Send me an email.*This needs a confirmed email address/,
  });
  expect(
    screen.getByRole("checkbox", { name: /This needs a Discord ID/ }),
  ).not.toBeChecked();
  await user.click(email);
  expect(await screen.findByRole("alert")).toBeVisible();
  expect(email).toBeChecked();
});

it("explains that Bloom has no email channel", async () => {
  setMockContact({ email_available: false });
  renderApp("/notifications");
  expect(await screen.findByText(/Bloom cannot send email yet/)).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Send link" }),
  ).not.toBeInTheDocument();
});

it("lets an operator set and remove a Discord ID", async () => {
  const user = userEvent.setup();
  renderApp(CAROL);
  const form = await screen.findByRole("form", { name: "Discord ID" });
  const field = within(form).getByLabelText("Discord user ID");
  await user.type(field, "carol");
  await user.click(
    within(form).getByRole("button", { name: "Save Discord ID" }),
  );
  expect(within(form).getByRole("alert")).toHaveTextContent("17 to 20 digits");
  await user.clear(field);
  await user.type(field, "80351110224678912");
  await user.click(
    within(form).getByRole("button", { name: "Save Discord ID" }),
  );
  expect(
    await screen.findByText("Discord ID: 80351110224678912"),
  ).toBeVisible();
  await user.click(
    within(form).getByRole("button", { name: "Remove Discord ID" }),
  );
  expect(await screen.findByText("No Discord ID.")).toBeVisible();
});

it("AC-13 refuses the confirmation page without the permission", async () => {
  setMockPermissions(["requests.create"]);
  renderApp(`/confirm-email/${MOCK_CONFIRM_CODE}`);
  expect(
    await screen.findByRole("heading", { name: "Access denied" }),
  ).toBeVisible();
});

it("AC-13 hides the contact when the permission is gone", async () => {
  const user = userEvent.setup();
  setMockContact({ email: "mia@example.com", discord_id: "80351110224678912" });
  renderApp("/notifications");
  expect(await screen.findByText("mia@example.com")).toBeVisible();
  setMockPermissions(["requests.create"]);
  await user.click(screen.getByRole("button", { name: "Remove Discord ID" }));
  expect(
    await screen.findByRole("heading", { name: "Access denied" }),
  ).toBeVisible();
  expect(screen.queryByText("mia@example.com")).not.toBeInTheDocument();
});

it("hides the contact when the sign-in is not confirmed", async () => {
  const user = userEvent.setup();
  setMockContact({ email: "mia@example.com", discord_id: "80351110224678912" });
  server.use(
    http.delete("*/api/v1/me/contact/discord", () =>
      HttpResponse.json(
        { code: "unauthorized", message: "no" },
        { status: 401 },
      ),
    ),
  );
  renderApp("/notifications");
  expect(await screen.findByText("mia@example.com")).toBeVisible();
  server.use(
    http.get("*/api/v1/me/contact", () =>
      HttpResponse.json(
        { code: "unauthorized", message: "no" },
        { status: 401 },
      ),
    ),
  );
  await user.click(screen.getByRole("button", { name: "Remove Discord ID" }));
  expect(
    await screen.findByText(/your sign-in could not be confirmed/),
  ).toBeVisible();
  expect(screen.queryByText("mia@example.com")).not.toBeInTheDocument();
});
