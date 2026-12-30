import { expect, it } from "@jest/globals";
import { fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { localDay } from "../lib/day.js";
import { envelope, jsonApi, signInMockSession } from "../mocks/handlers.js";
import {
  PERSON_KIM,
  PERSON_ROOT,
  PERSON_SAM,
  VALID_RESET_CODE,
} from "../mocks/people-handlers.js";
import type { Person } from "../features/people/api/people-schemas.js";
import { formatCalendarDay } from "../lib/when.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";
const LIVING_ROOM = "3d7f1a2b-0000-4000-8000-000000000002";
const PERSON = "*/api/v1/people/servers/:serverId/users/:personId";

async function openPerson(
  name: string,
  id: string,
  serverId = CABIN,
): Promise<void> {
  signInMockSession();
  renderApp(`/admin/people/${serverId}/${id}`);
  await screen.findByRole("heading", { name, level: 1 });
}

// Records what the page sends while the shared mock still answers.
function recordChanges(): unknown[] {
  const sent: unknown[] = [];
  server.use(
    http.patch(
      PERSON,
      jsonApi(async ({ request }) => {
        sent.push(await request.clone().json());
        return undefined;
      }),
    ),
  );
  return sent;
}

it("finds a person by any spelling of the id and changes the right one", async () => {
  const user = userEvent.setup();
  const sent = recordChanges();
  await openPerson("sam", PERSON_SAM.replaceAll("-", "").toUpperCase());
  await user.click(screen.getByRole("button", { name: "Disable sam" }));
  await user.click(
    screen.getByRole("button", { name: "Confirm disabling sam" }),
  );
  expect(
    await screen.findByRole("button", { name: "Enable sam" }),
  ).toBeVisible();
  expect(sent).toEqual([{ disabled: true }]);
});

it("opens a person from the list", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp("/admin/people");
  await user.click(await screen.findByRole("link", { name: "Manage sam" }));
  expect(
    await screen.findByRole("heading", { name: "sam", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("sam | Bloom");
  expect(
    screen.getByRole("link", { name: "What sam watched" }),
  ).toHaveAttribute("href", `/admin/statistics/users/${CABIN}/${PERSON_SAM}`);
});

it("disables after a confirmation and enables again", async () => {
  const user = userEvent.setup();
  const sent = recordChanges();
  await openPerson("sam", PERSON_SAM);
  await user.click(screen.getByRole("button", { name: "Disable sam" }));
  expect(sent).toEqual([]);
  await user.click(
    screen.getByRole("button", { name: "Confirm disabling sam" }),
  );
  await user.click(await screen.findByRole("button", { name: "Enable sam" }));
  expect(
    await screen.findByRole("button", { name: "Disable sam" }),
  ).toBeVisible();
  expect(sent).toEqual([{ disabled: true }, { disabled: false }]);
});

it("shows and saves library access and limits", async () => {
  const user = userEvent.setup();
  const sent = recordChanges();
  await openPerson("sam", PERSON_SAM);
  const form = await screen.findByRole("form", { name: "What sam can use" });
  const fields = within(form);
  expect(fields.getByLabelText("Only these libraries")).toBeChecked();
  expect(fields.getByLabelText("Movies")).toBeChecked();
  expect(fields.getByLabelText("Shows")).not.toBeChecked();
  expect(fields.getByLabelText("Allow downloads")).not.toBeChecked();
  expect(fields.getByLabelText("Devices signed in at once")).toHaveValue("2");
  const bitrate = fields.getByLabelText("Bitrate away from home, in Mbps");
  expect(bitrate).toHaveValue("8");

  await user.click(fields.getByLabelText("Shows"));
  await user.click(fields.getByLabelText("Allow downloads"));
  await user.clear(bitrate);
  await user.type(bitrate, "fast");
  await user.click(fields.getByRole("button", { name: "Save access" }));
  expect(bitrate).toBeInvalid();
  expect(bitrate).toHaveFocus();
  expect(sent).toEqual([]);

  await user.clear(bitrate);
  await user.click(fields.getByRole("button", { name: "Save access" }));
  expect(await screen.findByText("Access saved.")).toBeVisible();
  expect(sent).toEqual([
    {
      library_access: {
        all: false,
        library_ids: [
          "f137a2dd21bbc1b99aa5c0f6bf02a805",
          "a656b907eb3a73532e40e44b968d0225",
        ],
      },
      allow_downloads: true,
      remote_bitrate_limit: 0,
    },
  ]);
});

it("sets, changes, and removes the end of access", async () => {
  const user = userEvent.setup();
  await openPerson("sam", PERSON_SAM);
  const form = screen.getByRole("form", { name: "When sam's access ends" });
  const day = within(form).getByLabelText("Last day of access");
  await user.click(within(form).getByRole("button", { name: "Save end date" }));
  expect(day).toHaveAccessibleDescription("Choose a day.");
  fireEvent.change(day, { target: { value: "2020-01-01" } });
  await user.click(within(form).getByRole("button", { name: "Save end date" }));
  expect(day).toHaveAccessibleDescription("Choose today or a later day.");

  const wanted = localDay(new Date(Date.now() + 30 * 24 * 60 * 60 * 1000));
  fireEvent.change(day, { target: { value: wanted } });
  await user.selectOptions(within(form).getByLabelText("After that"), "delete");
  await user.click(within(form).getByRole("button", { name: "Save end date" }));
  expect(
    await screen.findByText(
      `sam's access ends after ${formatCalendarDay(wanted)}.`,
    ),
  ).toBeVisible();
  expect(screen.getByLabelText("Last day of access")).toHaveValue(wanted);
  expect(screen.getByLabelText("After that")).toHaveValue("delete");

  await user.click(screen.getByRole("button", { name: "Remove end date" }));
  expect(
    await screen.findByText("sam's access has no end date."),
  ).toBeVisible();
});

it("says that a new date does not enable someone whose access ended", async () => {
  await openPerson("Kim", PERSON_KIM, LIVING_ROOM);
  expect(
    screen.getByText(
      /Kim's access ended on (Aug 31|Sep 1), 2026.* A new date does not/,
    ),
  ).toBeVisible();
});

it("makes a reset link that is shown once and never cached", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { queryClient } = renderApp(`/admin/people/${CABIN}/${PERSON_SAM}`);
  await user.click(
    await screen.findByRole("button", { name: "Create reset link" }),
  );
  expect(
    await screen.findByRole("heading", { name: "Reset link for sam" }),
  ).toHaveFocus();
  expect(
    screen.getByText(`http://localhost/reset/${VALID_RESET_CODE}`),
  ).toBeVisible();
  const cached = JSON.stringify([
    queryClient
      .getMutationCache()
      .getAll()
      .map((mutation) => mutation.state),
    queryClient
      .getQueryCache()
      .getAll()
      .map((query) => query.state.data),
  ]);
  expect(cached).not.toContain(VALID_RESET_CODE);
  await user.click(screen.getByRole("button", { name: "Dismiss" }));
  expect(screen.queryByText(/\/reset\//)).not.toBeInTheDocument();
});

it("deletes only after the name is typed", async () => {
  const user = userEvent.setup();
  await openPerson("sam", PERSON_SAM);
  await user.click(screen.getByRole("button", { name: "Delete sam" }));
  const input = screen.getByLabelText("Type sam to confirm");
  expect(input).toHaveFocus();
  await user.type(input, "Sam");
  await user.click(screen.getByRole("button", { name: "Delete sam for good" }));
  expect(input).toHaveAccessibleDescription("The name does not match.");

  await user.click(screen.getByRole("button", { name: "Keep sam" }));
  expect(screen.getByRole("button", { name: "Delete sam" })).toHaveFocus();
  await user.click(screen.getByRole("button", { name: "Delete sam" }));
  await user.type(screen.getByLabelText("Type sam to confirm"), "sam");
  await user.click(screen.getByRole("button", { name: "Delete sam for good" }));

  const table = await screen.findByRole("table", {
    name: "People, ordered by name",
  });
  expect(await within(table).findByRole("row", { name: /root/ })).toBeVisible();
  expect(
    within(table).queryByRole("row", { name: /sam/ }),
  ).not.toBeInTheDocument();
});

it("offers nothing to change on an administrator", async () => {
  await openPerson("root", PERSON_ROOT);
  expect(screen.getByText(/Bloom never changes administrators/)).toBeVisible();
  for (const name of [/Disable/, /Delete/, /Save/, /reset/]) {
    expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
  }
});

it.each([
  [
    409,
    "media_user_administrator",
    "Bloom never changes a media-server administrator. Manage them on the server.",
  ],
  [
    502,
    "media_server_failure",
    "The media server refused the change or did not answer.",
  ],
] as const)("explains a refused change (%d)", async (status, code, message) => {
  const user = userEvent.setup();
  server.use(
    http.patch(
      PERSON,
      jsonApi(() => envelope(status, code, "refused")),
    ),
  );
  await openPerson("Kim", PERSON_KIM, LIVING_ROOM);
  await user.click(screen.getByRole("button", { name: "Enable Kim" }));
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent(message);
  expect(alert).toHaveFocus();
});

it("says when the person is gone and when the server is down", async () => {
  signInMockSession();
  const gone = renderApp(`/admin/people/${LIVING_ROOM}/${PERSON_SAM}`);
  expect(
    await screen.findByText("This person is no longer on Living room."),
  ).toBeVisible();
  gone.unmount();
  server.use(
    http.get(
      "*/api/v1/people/servers/:serverId/users",
      jsonApi(() =>
        HttpResponse.json(
          { code: "media_server_failure", message: "x", reason: "unreachable" },
          { status: 502 },
        ),
      ),
    ),
  );
  renderApp(`/admin/people/${CABIN}/${PERSON_SAM}`);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Cabin did not answer",
  );
});

it("treats a malformed address as a missing page", async () => {
  signInMockSession();
  renderApp(`/admin/people/${CABIN}/nobody`);
  expect(
    await screen.findByRole("heading", { name: "Page not found", level: 1 }),
  ).toBeVisible();
});

// Answers the person list with one changed person.
function showPerson(patch: Partial<Person>): void {
  server.use(
    http.get(
      "*/api/v1/people/servers/:serverId/users",
      jsonApi(() =>
        HttpResponse.json({
          items: [
            {
              id: PERSON_SAM,
              name: "sam",
              administrator: false,
              disabled: false,
              library_access: { all: true, library_ids: [] },
              allow_downloads: true,
              allow_live_tv: true,
              max_active_sessions: 0,
              remote_bitrate_limit: 0,
              ...patch,
            },
          ],
          skipped: 0,
        }),
      ),
    ),
  );
}

it("saves a library change beside limits Bloom would not accept", async () => {
  const user = userEvent.setup();
  showPerson({ max_active_sessions: 250, remote_bitrate_limit: 1_234_567 });
  const sent = recordChanges();
  await openPerson("sam", PERSON_SAM);
  await user.click(await screen.findByLabelText("Only these libraries"));
  await user.click(screen.getByLabelText("Music"));
  await user.click(screen.getByRole("button", { name: "Save access" }));
  expect(await screen.findByText("Access saved.")).toBeVisible();
  expect(sent).toEqual([
    {
      library_access: {
        all: false,
        library_ids: [
          "f137a2dd21bbc1b99aa5c0f6bf02a805",
          "a656b907eb3a73532e40e44b968d0225",
        ],
      },
    },
  ]);
});

it("does not undo a restriction someone else made meanwhile", async () => {
  const user = userEvent.setup();
  showPerson({});
  const sent = recordChanges();
  await openPerson("sam", PERSON_SAM);
  await screen.findByRole("button", { name: "Save access" });
  showPerson({
    disabled: true,
    library_access: { all: false, library_ids: [] },
    allow_downloads: false,
  });
  // Any change to the person reads them again.
  await user.click(screen.getByRole("button", { name: "Disable sam" }));
  await user.click(
    screen.getByRole("button", { name: "Confirm disabling sam" }),
  );
  await screen.findByRole("button", { name: "Enable sam" });
  const bitrate = screen.getByLabelText("Bitrate away from home, in Mbps");
  await user.type(bitrate, "8");
  await user.click(screen.getByRole("button", { name: "Save access" }));
  expect(await screen.findByText("Access saved.")).toBeVisible();
  // Saved values are the new starting point.
  await user.click(screen.getByRole("button", { name: "Save access" }));
  expect(await screen.findByText("Nothing was changed.")).toBeVisible();
  expect(sent).toEqual([{ disabled: true }, { remote_bitrate_limit: 8000000 }]);
});

it("sends nothing when nothing was changed", async () => {
  const user = userEvent.setup();
  const sent = recordChanges();
  await openPerson("sam", PERSON_SAM);
  await user.click(await screen.findByRole("button", { name: "Save access" }));
  expect(await screen.findByText("Nothing was changed.")).toBeVisible();
  expect(sent).toEqual([]);
});

it("explains a block list instead of offering libraries", async () => {
  const user = userEvent.setup();
  showPerson({ blocked_library_ids: ["7e64e319657a9516ec78490da03edccb"] });
  const sent = recordChanges();
  await openPerson("sam", PERSON_SAM);
  expect(
    await screen.findByText(/sam sees every library except Music/),
  ).toBeVisible();
  expect(screen.queryByLabelText("Only these libraries")).toBeNull();
  await user.click(screen.getByLabelText("Allow downloads"));
  await user.click(screen.getByRole("button", { name: "Save access" }));
  await screen.findByText("Access saved.");
  expect(sent).toEqual([{ allow_downloads: false }]);
});

it("shows the time when access ends before its day does", async () => {
  const end = new Date(2099, 4, 6, 14, 5, 0);
  showPerson({
    expiry: {
      expires_at: end.toISOString(),
      action: "disable",
      state: "scheduled",
    },
  });
  await openPerson("sam", PERSON_SAM);
  expect(
    screen.getByText(/^sam's access ends at May 6, 2099, 2:05\sPM\.$/),
  ).toBeVisible();
});

it("explains why someone who signs in to Bloom cannot be changed", async () => {
  const user = userEvent.setup();
  server.use(
    http.post(
      `${PERSON}/password-reset`,
      jsonApi(() => envelope(403, "permission_not_held", "not held")),
    ),
    http.patch(
      PERSON,
      jsonApi(() => envelope(409, "last_role_administrator", "last one")),
    ),
  );
  await openPerson("sam", PERSON_SAM);
  await user.click(screen.getByRole("button", { name: "Disable sam" }));
  await user.click(
    screen.getByRole("button", { name: "Confirm disabling sam" }),
  );
  expect(
    await screen.findByText(/the last account that can administer roles/),
  ).toBeVisible();
  await user.click(
    screen.getByRole("button", { name: /password reset link|reset link/i }),
  );
  expect(
    await screen.findByText(/This person may sign in to Bloom/),
  ).toBeVisible();
});

it("says why an end date waits for another administrator", async () => {
  server.use(
    http.get(
      "*/api/v1/people/servers/:serverId/users",
      jsonApi(() =>
        HttpResponse.json({
          items: [
            {
              id: PERSON_SAM,
              name: "sam",
              disabled: false,
              administrator: false,
              library_access: { all: true, library_ids: [] },
              allow_downloads: true,
              allow_live_tv: true,
              max_active_sessions: 0,
              remote_bitrate_limit: 0,
              expiry: {
                expires_at: "2026-09-01T12:00:00Z",
                action: "disable",
                state: "scheduled",
                last_error:
                  "this is the only way into the last account that can manage roles; give another account that permission",
              },
            },
          ],
          skipped: 0,
        }),
      ),
    ),
  );
  await openPerson("sam", PERSON_SAM);
  expect(
    screen.getByText(/Bloom keeps trying: this is the only way into the last/),
  ).toBeVisible();
});
