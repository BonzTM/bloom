import { expect, it } from "@jest/globals";
import { readCreateInviteInput } from "./create-invite-input.js";

const SERVER = "3d7f1a2b-0000-4000-8000-000000000001";
const OPEN_LIMITS = {
  allow_downloads: true,
  allow_live_tv: true,
  max_active_sessions: 0,
  remote_bitrate_limit: 0,
};
const NOW = new Date("2026-09-24T12:00:00Z");

function form(fields: Readonly<Record<string, string>>): FormData {
  const data = new FormData();
  // What the form always holds: every library, and both permissions given.
  data.set("library_scope", "all");
  data.set("allow_downloads", "on");
  data.set("allow_live_tv", "on");
  for (const [name, value] of Object.entries(fields)) {
    data.set(name, value);
  }
  return data;
}

it("computes the expiry from the chosen period and trims the label", () => {
  const result = readCreateInviteInput(
    form({
      media_server_id: SERVER,
      label: " Friends ",
      expiry: "week",
      max_uses: "",
    }),
    NOW,
  );
  expect(result.input).toEqual({
    ...OPEN_LIMITS,
    media_server_id: SERVER,
    label: "Friends",
    expires_at: "2026-10-01T12:00:00.000Z",
  });
});

it("omits the expiry for never and reads a use limit", () => {
  const result = readCreateInviteInput(
    form({
      media_server_id: SERVER,
      label: "Family",
      expiry: "never",
      max_uses: "5",
    }),
    NOW,
  );
  expect(result.input).toEqual({
    ...OPEN_LIMITS,
    media_server_id: SERVER,
    label: "Family",
    max_uses: 5,
  });
});

it("reports one message per field that needs attention", () => {
  const result = readCreateInviteInput(
    form({
      media_server_id: "",
      label: "",
      expiry: "someday",
      max_uses: "abc",
    }),
    NOW,
  );
  expect(result.errors).toEqual({
    media_server_id: "Choose the server this invite is for.",
    label: "Enter a label so this invite can be told apart later.",
    expiry: "Choose when the invite expires.",
    max_uses: "Enter a whole number of uses, or leave it empty.",
  });
});

it("bounds the use limit and the label size", () => {
  expect(
    readCreateInviteInput(
      form({
        media_server_id: SERVER,
        label: "x",
        expiry: "day",
        max_uses: "0",
      }),
      NOW,
    ).errors,
  ).toEqual({
    max_uses: "Allow at least one use, or leave it empty for no limit.",
  });
  expect(
    readCreateInviteInput(
      form({
        media_server_id: SERVER,
        label: "x",
        expiry: "day",
        max_uses: "1001",
      }),
      NOW,
    ).errors,
  ).toEqual({ max_uses: "Allow at most 1000 uses." });
  expect(
    readCreateInviteInput(
      form({
        media_server_id: SERVER,
        label: "é".repeat(51),
        expiry: "day",
        max_uses: "",
      }),
      NOW,
    ).errors,
  ).toEqual({ label: "Use a label of at most 100 bytes." });
});

it.each([
  ["0", /at least one day/],
  ["3651", /at most 3650 days/],
  ["soon", /whole number of days/],
])("refuses %s days of access", (days, message) => {
  const result = readCreateInviteInput(
    form({
      media_server_id: SERVER,
      label: "Family",
      expiry: "never",
      account_days: days,
    }),
    NOW,
  );
  expect(result.errors?.account_days).toMatch(message);
});

it.each(["", "2026-09-23"])("refuses %j as the last day", (day) => {
  const result = readCreateInviteInput(
    form({
      media_server_id: SERVER,
      label: "Family",
      expiry: "custom",
      expiry_day: day,
    }),
    NOW,
  );
  expect(Object.keys(result.errors ?? {})).toEqual(["expiry_day"]);
});
