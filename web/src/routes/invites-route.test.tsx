import { expect, it } from "@jest/globals";
import type { QueryClient } from "@tanstack/react-query";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { endOfLocalDay, localDay } from "../lib/day.js";
import {
  envelope,
  jsonApi,
  setMockPermissions,
  setMockProvisioningFailures,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp, type AppRender } from "../test/render-app.js";
import { createGate } from "../test/gate.js";
import { openArea } from "../test/navigation.js";
import { server } from "../test/server.js";

type User = ReturnType<typeof userEvent.setup>;

async function openInvites(): Promise<AppRender & { table: HTMLElement }> {
  signInMockSession();
  const rendered = renderApp("/admin/invites");
  const table = await screen.findByRole("table", {
    name: "Invites, newest first",
  });
  return { ...rendered, table };
}

async function openForm(user: User): Promise<void> {
  await user.click(screen.getByRole("button", { name: "New invite" }));
  await screen.findByRole("heading", { name: "Create an invite" });
}

async function fillInvite(user: User, label: string): Promise<void> {
  await openForm(user);
  await user.selectOptions(
    await screen.findByLabelText("Media server"),
    "Cabin",
  );
  await user.type(screen.getByLabelText("Label"), label);
  await screen.findByLabelText("All libraries, including new ones");
}

function cachedMutationText(queryClient: QueryClient): string {
  return JSON.stringify(
    queryClient
      .getMutationCache()
      .getAll()
      .map((mutation) => mutation.state),
  );
}

it("still shows the one-time link when the form was opened again", async () => {
  const user = userEvent.setup();
  const answer = createGate();
  server.use(http.post("*/api/v1/invites", () => answer.wait));
  await openInvites();
  await fillInvite(user, "slow");
  await user.click(screen.getByRole("button", { name: "Create invite" }));
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  await openForm(user);
  await user.type(screen.getByLabelText("Label"), "next");

  answer.open();

  expect(
    await screen.findByRole("button", { name: "Copy link" }),
  ).toBeVisible();
  expect(screen.getByLabelText("Label")).toHaveValue("next");
});

it("offers the invites page from the Users tabs", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp();
  await openArea(user, "Users", "Invites");
  expect(
    await screen.findByRole("heading", { name: "Invites", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Invites | Bloom");
});

it("hides the invites link without users.invite", async () => {
  setMockPermissions(["admin.roles"]);
  signInMockSession();
  renderApp("/admin");
  expect(
    await screen.findByRole("heading", { name: "Roles", level: 1 }),
  ).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Invites" }),
  ).not.toBeInTheDocument();
});

it("lists invites with their server, status, uses, and dates", async () => {
  const { table } = await openInvites();
  const family = within(table).getByRole("row", { name: /^Family / });
  expect(family).toHaveTextContent("Cabin");
  expect(family).toHaveTextContent("Active");
  expect(family).toHaveTextContent("1 of 5");
  // The exact moment is on hover; the text depends on how far off it is.
  expect(within(family).getByTitle(/^Dec 3[01], 2026, /)).toBeVisible();
  expect(
    within(family).getByRole("button", { name: "Revoke Family" }),
  ).toBeVisible();
  const old = within(table).getByRole("row", { name: /^Old link / });
  expect(old).toHaveTextContent("Revoked");
  expect(old).toHaveTextContent("2, no limit");
  expect(old).toHaveTextContent("Never");
  expect(old).toHaveTextContent("1 library, 30 days");
  expect(
    within(old).queryByRole("button", { name: /Revoke/ }),
  ).not.toBeInTheDocument();
  expect(within(table).getAllByRole("rowheader")[0]).toHaveTextContent(
    "Family",
  );
});

it("creates an invite, shows its link once, and keeps the code out of the cache", async () => {
  const user = userEvent.setup();
  const { queryClient } = await openInvites();
  await fillInvite(user, "Friends");
  await user.type(screen.getByLabelText("Use limit"), "2");

  await user.click(screen.getByRole("button", { name: "Create invite" }));

  const heading = await screen.findByRole("heading", {
    name: "Invite Friends is ready",
    level: 3,
  });
  expect(heading).toHaveFocus();
  const link = screen.getByText(/\/invite\/ABCDEFGHIJKLMNOPQRSTUVWXAA$/);
  expect(link).toHaveTextContent(
    "http://localhost/invite/ABCDEFGHIJKLMNOPQRSTUVWXAA",
  );
  expect(cachedMutationText(queryClient)).not.toContain(
    "ABCDEFGHIJKLMNOPQRSTUVWXAA",
  );
  expect(
    await screen.findByRole("rowheader", { name: "Friends" }),
  ).toBeVisible();
  expect(screen.getByRole("row", { name: /^Friends / })).toHaveTextContent(
    "0 of 2",
  );
  expect(screen.queryByLabelText("Label")).not.toBeInTheDocument();
  expect(
    screen.getByRole("img", { name: "QR code for the Friends invite" }),
  ).toBeVisible();

  await user.click(screen.getByRole("button", { name: "Copy link" }));
  expect(await screen.findByText("Link copied.")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Dismiss" }));
  expect(screen.queryByText(/\/invite\//)).not.toBeInTheDocument();
});

it("explains what is missing before sending anything", async () => {
  const user = userEvent.setup();
  await openInvites();
  await openForm(user);

  await user.click(
    await screen.findByRole("button", { name: "Create invite" }),
  );

  const serverField = screen.getByLabelText("Media server");
  expect(serverField).toBeInvalid();
  expect(serverField).toHaveFocus();
  expect(serverField).toHaveAccessibleDescription(
    "Choose the server this invite is for.",
  );
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("reports a server that disappeared", async () => {
  const user = userEvent.setup();
  await openInvites();
  server.use(
    http.post(
      "*/api/v1/invites",
      jsonApi(() => envelope(404, "not_found", "media server not found")),
    ),
  );
  await fillInvite(user, "Attic");

  await user.click(screen.getByRole("button", { name: "Create invite" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "That media server no longer exists.",
  );
  expect(screen.getByRole("alert")).toHaveFocus();
});

it("revokes an invite after an in-row confirmation", async () => {
  const user = userEvent.setup();
  const { table } = await openInvites();

  await user.click(
    within(table).getByRole("button", { name: "Revoke Family" }),
  );
  expect(
    within(table).getByRole("button", { name: "Confirm revoking Family" }),
  ).toHaveFocus();
  await user.click(
    within(table).getByRole("button", { name: "Cancel revoking Family" }),
  );
  expect(
    within(table).getByRole("button", { name: "Revoke Family" }),
  ).toHaveFocus();

  await user.click(
    within(table).getByRole("button", { name: "Revoke Family" }),
  );
  await user.click(
    within(table).getByRole("button", { name: "Confirm revoking Family" }),
  );

  const family = await within(table).findByRole("row", {
    name: /^Family .*Revoked/,
  });
  expect(family).toHaveTextContent("Revoked");
  expect(
    within(family).queryByRole("button", { name: /revok/i }),
  ).not.toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("lets an inviter without admin.settings choose a server", async () => {
  const user = userEvent.setup();
  setMockPermissions(["users.invite"]);
  await openInvites();
  await openForm(user);
  const select = await screen.findByLabelText("Media server");
  expect(within(select).getByRole("option", { name: "Cabin" })).toBeVisible();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("offers a retry when the servers cannot be listed", async () => {
  const user = userEvent.setup();
  let failing = true;
  server.use(
    http.get(
      "*/api/v1/invites/servers",
      jsonApi(() => (failing ? envelope(500, "internal", "boom") : undefined)),
    ),
  );
  await openInvites();
  await openForm(user);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The media servers could not be loaded",
  );
  failing = false;
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByLabelText("Media server")).toBeVisible();
});

it("focuses the explanation when a revocation fails", async () => {
  const user = userEvent.setup();
  const { table } = await openInvites();
  server.use(
    http.delete(
      "*/api/v1/invites/:id",
      jsonApi(() => envelope(404, "not_found", "invite not found")),
    ),
  );
  await user.click(
    within(table).getByRole("button", { name: "Revoke Family" }),
  );
  await user.click(
    within(table).getByRole("button", { name: "Confirm revoking Family" }),
  );
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("That invite was already gone.");
  expect(alert).toHaveFocus();
});

it("sends one request when the form is submitted twice", async () => {
  const user = userEvent.setup();
  let requests = 0;
  server.use(
    http.post(
      "*/api/v1/invites",
      jsonApi(() => {
        requests += 1;
        return undefined;
      }),
    ),
  );
  await openInvites();
  await fillInvite(user, "Twice");
  const submit = screen.getByRole("button", { name: "Create invite" });

  await user.dblClick(submit);

  expect(
    await screen.findByRole("heading", { name: "Invite Twice is ready" }),
  ).toBeVisible();
  expect(requests).toBe(1);
  expect(screen.getAllByText(/\/invite\//)).toHaveLength(1);
});

it("stops paging servers at a failed later page and resumes on retry", async () => {
  const user = userEvent.setup();
  let secondPageFails = true;
  server.use(
    http.get(
      "*/api/v1/invites/servers",
      jsonApi(({ request }) => {
        const cursor = new URL(request.url).searchParams.get("cursor");
        if (cursor === null) {
          return undefined;
        }
        if (secondPageFails) {
          return envelope(500, "internal", "boom");
        }
        return HttpResponse.json({ items: [], next_cursor: "" });
      }),
    ),
    http.get(
      "*/api/v1/invites/servers",
      jsonApi(({ request }) =>
        new URL(request.url).searchParams.has("cursor")
          ? undefined
          : HttpResponse.json({
              items: [],
              next_cursor: "offset:2",
            }),
      ),
    ),
  );
  await openInvites();
  await openForm(user);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The media servers could not be loaded",
  );
  secondPageFails = false;
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(
    await screen.findByRole("link", { name: "Register one first." }),
  ).toBeVisible();
});

it("points at registration when no server exists yet", async () => {
  const user = userEvent.setup();
  server.use(
    http.get(
      "*/api/v1/invites/servers",
      jsonApi(() => HttpResponse.json({ items: [], next_cursor: "" })),
    ),
  );
  await openInvites();
  await openForm(user);
  expect(
    await screen.findByRole("link", { name: "Register one first." }),
  ).toHaveAttribute("href", "/admin/media-servers");
});

// Records what the page sends while the shared mock still answers.
function recordCreated(): unknown[] {
  const sent: unknown[] = [];
  server.use(
    http.post(
      "*/api/v1/invites",
      jsonApi(async ({ request }) => {
        sent.push(await request.clone().json());
        return undefined;
      }),
    ),
  );
  return sent;
}

it("limits an invite to chosen libraries, limits, a day, and a duration", async () => {
  const user = userEvent.setup();
  const sent = recordCreated();
  await openInvites();
  await fillInvite(user, "Guests");
  await user.selectOptions(screen.getByLabelText("Expires"), "On a date");
  const wanted = localDay(new Date(Date.now() + 5 * 24 * 60 * 60 * 1000));
  const submit = screen.getByRole("button", { name: "Create invite" });
  await user.click(submit);
  const day = screen.getByLabelText("Last day the invite works");
  expect(day).toHaveFocus();
  fireEvent.change(day, { target: { value: wanted } });

  await user.type(screen.getByLabelText("Days of access after signup"), "30");
  await user.click(screen.getByLabelText("Only these libraries"));
  for (const name of ["Movies", "Shows", "Music"]) {
    await user.click(screen.getByLabelText(name));
  }
  await user.click(submit);
  // An empty list would mean every library, so it is never sent.
  expect(screen.getByText("Choose at least one library.")).toBeVisible();
  expect(sent).toEqual([]);

  await user.click(screen.getByLabelText("Shows"));
  await user.click(screen.getByLabelText("Allow downloads"));
  await user.type(screen.getByLabelText("Devices signed in at once"), "2");
  await user.click(submit);
  await screen.findByRole("heading", { name: "Invite Guests is ready" });
  expect(sent).toEqual([
    {
      media_server_id: "3d7f1a2b-0000-4000-8000-000000000001",
      label: "Guests",
      expires_at: endOfLocalDay(wanted)?.toISOString(),
      account_duration_days: 30,
      library_ids: ["a656b907eb3a73532e40e44b968d0225"],
      allow_downloads: false,
      allow_live_tv: true,
      max_active_sessions: 2,
      remote_bitrate_limit: 0,
    },
  ]);
});

it("starts a new invite from an existing one", async () => {
  const user = userEvent.setup();
  const { table } = await openInvites();
  await user.click(
    within(table).getByRole("button", { name: "Duplicate Old link" }),
  );
  expect(
    await screen.findByRole("heading", {
      name: "Create an invite like Old link",
    }),
  ).toHaveFocus();
  expect(await screen.findByLabelText("Only these libraries")).toBeChecked();
  expect(screen.getByLabelText("Movies")).toBeChecked();
  expect(screen.getByLabelText("Shows")).not.toBeChecked();
  expect(screen.getByLabelText("Media server")).toHaveDisplayValue(
    "Living room",
  );
  expect(screen.getByLabelText("Label")).toHaveValue("Old link");
  expect(screen.getByLabelText("Expires")).toHaveDisplayValue("Never");
  expect(screen.getByLabelText("Days of access after signup")).toHaveValue(
    "30",
  );
  expect(screen.getByLabelText("Allow downloads")).not.toBeChecked();
  expect(screen.getByLabelText("Devices signed in at once")).toHaveValue("2");
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(
    screen.getByRole("button", { name: "Duplicate Old link" }),
  ).toHaveFocus();
});

it("creates nothing while the libraries cannot be loaded", async () => {
  const user = userEvent.setup();
  let failing = true;
  const sent = recordCreated();
  server.use(
    http.get(
      "*/api/v1/invites/servers/:id/libraries",
      jsonApi(() =>
        failing
          ? envelope(502, "media_server_failure", "x", {}, "unreachable")
          : undefined,
      ),
    ),
  );
  const { table } = await openInvites();
  await user.click(
    within(table).getByRole("button", { name: "Duplicate Old link" }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The libraries on this server could not be loaded",
  );
  await user.click(screen.getByRole("button", { name: "Create invite" }));
  expect(
    screen.getByText("Wait until the libraries are loaded."),
  ).toBeVisible();
  expect(sent).toEqual([]);
  failing = false;
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByLabelText("Movies")).toBeChecked();
});

const FAILURE = {
  id: "7c1b2c3d-0000-4000-8000-000000000001",
  media_server_name: "Cabin",
  media_user_owned: true,
  username: "newbie",
  reason: "cleanup_failed",
  attempts: 2,
  last_error: "media server delete_user: unavailable",
  created_at: "2026-09-24T09:00:00Z",
} as const;

it("shows unfinished signups only when there are any, and dismisses them", async () => {
  const user = userEvent.setup();
  setMockProvisioningFailures([
    FAILURE,
    {
      ...FAILURE,
      id: "7c1b2c3d-0000-4000-8000-000000000002",
      username: "stranger",
      media_user_owned: false,
      attempts: 0,
    },
  ]);
  await openInvites();
  const section = await screen.findByRole("region", {
    name: "Unfinished signups",
  });
  expect(section).toHaveTextContent("Bloom keeps trying to remove newbie");
  expect(section).toHaveTextContent("tried 2 times");
  expect(section).toHaveTextContent("Check Cabin for stranger");

  server.use(
    http.delete(
      "*/api/v1/invites/provisioning-failures/:id",
      jsonApi(() =>
        envelope(409, "invite_provisioning_failure_leased", "leased"),
      ),
      { once: true },
    ),
  );
  for (const attempt of ["leased", "free"]) {
    await user.click(
      within(section).getByRole("button", { name: "Dismiss newbie" }),
    );
    await user.click(
      within(section).getByRole("button", {
        name: "Confirm dismissing newbie",
      }),
    );
    if (attempt === "leased") {
      expect(await screen.findByRole("alert")).toHaveTextContent(
        "Bloom is working on that signup right now.",
      );
    }
  }
  await waitFor(() => {
    expect(section).not.toHaveTextContent("newbie");
  });
  await user.click(
    within(section).getByRole("button", { name: "Dismiss stranger" }),
  );
  await user.click(
    within(section).getByRole("button", {
      name: "Confirm dismissing stranger",
    }),
  );
  await waitFor(() => {
    expect(section).not.toBeInTheDocument();
  });
});

it("never asks for unfinished signups without admin.settings", async () => {
  setMockPermissions(["users.invite"]);
  setMockProvisioningFailures([FAILURE]);
  let asked = false;
  server.use(
    http.get(
      "*/api/v1/invites/provisioning-failures",
      jsonApi(() => {
        asked = true;
        return undefined;
      }),
    ),
  );
  await openInvites();
  expect(asked).toBe(false);
  expect(screen.queryByText("Unfinished signups")).not.toBeInTheDocument();
});
