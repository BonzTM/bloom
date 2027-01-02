import { expect, it } from "@jest/globals";
import type { QueryClient } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  CHANNEL_WEBHOOK_ID,
  envelope,
  jsonApi,
  mockNotificationChannels,
  setMockPermissions,
  signInMockSession,
  UNREACHABLE_CHANNEL_HOST,
} from "../mocks/handlers.js";
import { renderApp, type AppRender } from "../test/render-app.js";
import { openArea } from "../test/navigation.js";
import { server } from "../test/server.js";

type User = ReturnType<typeof userEvent.setup>;

async function openChannels(): Promise<AppRender & { table: HTMLElement }> {
  signInMockSession();
  const rendered = renderApp("/admin/notifications");
  const table = await screen.findByRole("table", {
    name: "Notification channels, ordered by name",
  });
  return { ...rendered, table };
}

async function fillWebhook(
  user: User,
  name: string,
  address: string,
): Promise<void> {
  await user.click(screen.getByRole("button", { name: "Add channel" }));
  const form = screen.getByRole("form", { name: "Register a channel" });
  await user.selectOptions(within(form).getByLabelText("Kind"), "webhook");
  await user.type(within(form).getByLabelText("Name"), name);
  await user.type(within(form).getByLabelText("Webhook address"), address);
  await user.type(
    within(form).getByLabelText("Shared secret"),
    "hook-secret-key",
  );
}

function cachedText(queryClient: QueryClient): string {
  return JSON.stringify([
    queryClient
      .getMutationCache()
      .getAll()
      .map((mutation) => mutation.state),
    queryClient
      .getQueryCache()
      .getAll()
      .map((query) => query.state),
  ]);
}

it("offers notifications from the Settings tabs", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp();
  await openArea(user, "Settings", "Notifications");
  expect(
    await screen.findByRole("heading", { name: "Notifications", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Notifications | Bloom");
});

it("hides notifications without admin.settings", async () => {
  setMockPermissions(["requests.approve"]);
  signInMockSession();
  renderApp("/admin");
  expect(await screen.findByRole("link", { name: "Requests" })).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Notifications" }),
  ).not.toBeInTheDocument();
});

it("lists channels with kind, state, and events", async () => {
  const { table } = await openChannels();
  const discord = within(table).getByRole("row", { name: /^chat-ops / });
  expect(discord).toHaveTextContent("Discord");
  expect(discord).toHaveTextContent("Enabled");
  expect(discord).toHaveTextContent("Degraded");
  expect(discord).toHaveTextContent("Request approved, Available to watch");
  const webhook = within(table).getByRole("row", { name: /^ops-hooks / });
  expect(webhook).toHaveTextContent("Webhook");
  expect(webhook).not.toHaveTextContent("Degraded");
});

it("registers a webhook and keeps the secret out of the cache", async () => {
  const user = userEvent.setup();
  const { queryClient, table } = await openChannels();
  await fillWebhook(user, "alerts", "https://hooks.example/alerts");

  await user.click(screen.getByRole("button", { name: "Register channel" }));

  expect(await screen.findByText("Saved alerts.")).toBeVisible();
  expect(
    await within(table).findByRole("row", { name: /^alerts / }),
  ).toBeVisible();
  expect(screen.queryByLabelText("Name")).not.toBeInTheDocument();
  expect(cachedText(queryClient)).not.toContain("hook-secret-key");
  expect(document.body.textContent).not.toContain("hook-secret-key");
});

it("refuses plaintext HTTP without the override before sending anything", async () => {
  const user = userEvent.setup();
  let posts = 0;
  server.use(
    http.post(
      "*/api/v1/notification-channels",
      jsonApi(() => {
        posts += 1;
        return envelope(500, "internal", "boom");
      }),
    ),
  );
  await openChannels();
  await fillWebhook(user, "lan", "http://10.0.0.9/hook");

  await user.click(screen.getByRole("button", { name: "Register channel" }));

  const override = screen.getByLabelText(/Allow plaintext HTTP/);
  expect(override).toBeInvalid();
  expect(override).toHaveFocus();
  expect(override).toHaveAccessibleDescription(
    "Plaintext HTTP needs the explicit override.",
  );
  expect(posts).toBe(0);
});

it("explains a destination that cannot be reached and keeps the input", async () => {
  const user = userEvent.setup();
  await openChannels();
  await fillWebhook(user, "far", `https://${UNREACHABLE_CHANNEL_HOST}/hook`);

  await user.click(screen.getByRole("button", { name: "Register channel" }));

  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent(
    "The channel could not be reached or refused the message.",
  );
  expect(alert).toHaveFocus();
  expect(screen.getByLabelText("Name")).toHaveValue("far");
});

it("AC-6 says who sees the reporter on a Discord channel", async () => {
  const user = userEvent.setup();
  const { table } = await openChannels();
  for (const [channel, mentions] of [
    ["chat-ops", true],
    ["ops-hooks", false],
  ] as const) {
    await user.click(
      within(table).getByRole("button", { name: `Edit ${channel}` }),
    );
    const choice = within(
      screen.getByRole("form", { name: `Edit channel ${channel}` }),
    ).getByLabelText("Problem reports");
    expect(choice).toHaveAccessibleDescription(/does not say who reported/);
    const warning =
      /mention of the reporter, if they allowed it\. Everybody in the channel then sees who reported/;
    if (mentions) {
      expect(choice).toHaveAccessibleDescription(warning);
    } else {
      expect(choice).not.toHaveAccessibleDescription(warning);
    }
  }
});

it("edits a channel without resending its stored secrets", async () => {
  const user = userEvent.setup();
  let body: unknown;
  const webhook = mockNotificationChannels.find(
    (channel) => channel.id === CHANNEL_WEBHOOK_ID,
  );
  server.use(
    http.put(
      "*/api/v1/notification-channels/:id",
      jsonApi(async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({ ...webhook, name: "ops-hooks-2" });
      }),
    ),
  );
  const { table } = await openChannels();
  await user.click(
    within(table).getByRole("button", { name: "Edit ops-hooks" }),
  );
  const heading = screen.getByRole("heading", {
    name: "Edit ops-hooks",
    level: 2,
  });
  expect(heading).toHaveFocus();
  const form = screen.getByRole("form", { name: "Edit channel ops-hooks" });
  expect(within(form).getByLabelText("Kind")).toHaveValue("webhook");
  expect(
    within(form).getByLabelText("Webhook address"),
  ).toHaveAccessibleDescription(/Stored\. Leave blank to keep it\./);
  const name = within(form).getByLabelText("Name");
  await user.clear(name);
  await user.type(name, "ops-hooks-2");

  await user.click(within(form).getByRole("button", { name: "Save channel" }));

  expect(await screen.findByText("Saved ops-hooks-2.")).toBeVisible();
  expect(body).toEqual({
    kind: "webhook",
    name: "ops-hooks-2",
    problem_reports: true,
    health_alerts: true,
    enabled: true,
    subscriptions: ["created", "approved", "declined", "available", "failed"],
    subject_template: "",
    body_template: "{{.Title}} is {{.Status}}",
    webhook: { allow_insecure: false, allow_private: true },
  });
  expect(
    screen.queryByRole("form", { name: /channel/ }),
  ).not.toBeInTheDocument();
});

it("reports a test send and its failure", async () => {
  const user = userEvent.setup();
  const { table } = await openChannels();
  await user.click(
    within(table).getByRole("button", { name: "Test ops-hooks" }),
  );
  expect(
    await screen.findByText("Test message sent through ops-hooks."),
  ).toBeVisible();

  await user.click(
    within(table).getByRole("button", { name: "Test chat-ops" }),
  );
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent(
    "The channel could not be reached or refused the message.",
  );
});

it("forgets a test message when its channel is changed or removed", async () => {
  const user = userEvent.setup();
  const { table } = await openChannels();
  const press = async (name: string) => {
    await user.click(await within(table).findByRole("button", { name }));
  };
  await press("Test ops-hooks");
  expect(
    await screen.findByText("Test message sent through ops-hooks."),
  ).toBeVisible();
  await press("Edit ops-hooks");
  await user.click(screen.getByRole("button", { name: "Save channel" }));
  expect(await screen.findByText("Saved ops-hooks.")).toBeVisible();
  expect(screen.queryByText(/^Test message sent/)).not.toBeInTheDocument();

  await press("Test chat-ops");
  expect(await screen.findByRole("alert")).toBeVisible();
  await press("Remove chat-ops");
  await press("Confirm removing chat-ops");
  await waitFor(() => {
    expect(
      within(table).queryByRole("row", { name: /^chat-ops / }),
    ).not.toBeInTheDocument();
  });
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("shows the deliveries of one channel", async () => {
  const user = userEvent.setup();
  const { table } = await openChannels();
  await user.click(
    within(table).getByRole("button", { name: "Deliveries of ops-hooks" }),
  );
  const deliveries = await screen.findByRole("table", {
    name: "Deliveries of ops-hooks, newest first",
  });
  const failed = within(deliveries).getByRole("row", {
    name: /^Request approved /,
  });
  expect(failed).toHaveTextContent("failed");
  expect(failed).toHaveTextContent("destination answered 500");
  expect(
    within(deliveries).getByRole("row", { name: /^Available to watch / }),
  ).toHaveTextContent("sent");

  await user.click(
    within(table).getByRole("button", { name: "Deliveries of ops-hooks" }),
  );
  expect(
    screen.queryByRole("table", {
      name: "Deliveries of ops-hooks, newest first",
    }),
  ).not.toBeInTheDocument();
});

it("names the service that an alert in the log is about", async () => {
  const at = "2027-01-01T12:10:00Z";
  const delivery = {
    event_type: "alert.opened",
    alert_id: "7d8e9f0a-0000-4000-8000-000000000001",
    status: "pending",
    attempts: 1,
    last_error: "delivery unavailable",
    next_attempt_at: at,
    created_at: at,
    updated_at: at,
  };
  server.use(
    http.get("*/api/v1/notification-channels/:id/deliveries", () =>
      HttpResponse.json({
        items: [
          {
            ...delivery,
            id: "7d8e9f0a-0000-4000-8000-000000000002",
            alert_name: "Films",
          },
          {
            ...delivery,
            id: "7d8e9f0a-0000-4000-8000-000000000003",
            event_type: "alert.ended",
          },
        ],
        next_cursor: "",
      }),
    ),
  );
  const user = userEvent.setup();
  const { table } = await openChannels();
  await user.click(
    within(table).getByRole("button", { name: "Deliveries of ops-hooks" }),
  );
  const opened = await screen.findByRole("row", { name: /^Alert opened / });
  expect(opened).toHaveTextContent("Service Films");
  const ended = screen.getByRole("row", { name: /^Alert ended / });
  expect(ended).toHaveTextContent("Service without a name in the message");
});

it("removes a channel after confirmation", async () => {
  const user = userEvent.setup();
  const { table } = await openChannels();
  await user.click(
    within(table).getByRole("button", { name: "Remove chat-ops" }),
  );
  await user.click(
    within(table).getByRole("button", { name: "Confirm removing chat-ops" }),
  );
  expect(
    await within(table).findByRole("button", { name: "Remove ops-hooks" }),
  ).toBeVisible();
  expect(
    within(table).queryByRole("row", { name: /^chat-ops / }),
  ).not.toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("keeps playback events from someone who may not see everyone's statistics", async () => {
  const user = userEvent.setup();
  setMockPermissions(["admin.settings"]);
  await openChannels();
  await fillWebhook(user, "alerts", "https://hooks.example/alerts");
  const playback = screen.getByRole("checkbox", { name: "Playback started" });
  expect(playback).toBeDisabled();
  expect(playback).toHaveAccessibleDescription(
    /needs the permission to see everyone's statistics/,
  );
  await user.click(screen.getByRole("button", { name: "Register channel" }));
  expect(await screen.findByText("Saved alerts.")).toBeVisible();
});

it("explains a playback subscription that the server refuses", async () => {
  const user = userEvent.setup();
  await openChannels();
  await fillWebhook(user, "alerts", "https://hooks.example/alerts");
  await user.click(screen.getByRole("checkbox", { name: "Playback started" }));
  // The permission went away after the page loaded.
  setMockPermissions(["admin.settings"]);
  await user.click(screen.getByRole("button", { name: "Register channel" }));
  expect(
    await screen.findByText(/^Playback events need the permission/),
  ).toBeVisible();
  expect(screen.getByLabelText("Name")).toHaveValue("alerts");
});
