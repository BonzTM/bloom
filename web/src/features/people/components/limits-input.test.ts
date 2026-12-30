import { expect, it } from "@jest/globals";
import { changedLimits, megabits, readLimits } from "./limits-input.js";

function form(values: Readonly<Record<string, string>>): FormData {
  const data = new FormData();
  for (const [name, value] of Object.entries(values)) {
    data.set(name, value);
  }
  return data;
}

it("reads empty limits as none and missing checkboxes as refused", () => {
  expect(readLimits(form({}))).toEqual({
    limits: {
      allow_downloads: false,
      allow_live_tv: false,
      max_active_sessions: 0,
      remote_bitrate_limit: 0,
    },
  });
});

it.each([
  ["8", 8_000_000],
  ["2.5", 2_500_000],
  ["2,5", 2_500_000],
  ["1.234567", 1_234_567],
  ["0", 0],
])("reads %s Mbps as %d bits per second", (typed, bits) => {
  const result = readLimits(
    form({ allow_downloads: "on", remote_bitrate: typed }),
  );
  expect(result.limits?.remote_bitrate_limit).toBe(bits);
  expect(result.limits?.allow_downloads).toBe(true);
});

it.each(["fast", "-1", "0.01", "9999"])("refuses %s Mbps", (typed) => {
  const result = readLimits(form({ remote_bitrate: typed }));
  expect(result.errors?.remote_bitrate).toMatch(/megabits/);
});

it.each(["101", "2.5", "-1", "many"])("refuses %s devices", (typed) => {
  const result = readLimits(form({ max_active_sessions: typed }));
  expect(result.errors?.max_active_sessions).toMatch(/whole number/);
  expect(result.errors?.remote_bitrate).toBeUndefined();
});

it("shows a stored bitrate in megabits", () => {
  expect(megabits(0)).toBe("");
  expect(megabits(2_500_000)).toBe("2.5");
});

it.each([
  ["a bitrate with odd bits", 0, 1_234_567],
  ["a bitrate below Bloom's minimum", 0, 32_000],
  ["more devices than Bloom allows", 250, 0],
])("keeps %s that was not touched", (_name, sessions, bitrate) => {
  const current = {
    allow_downloads: true,
    allow_live_tv: true,
    max_active_sessions: sessions,
    remote_bitrate_limit: bitrate,
  };
  const untouched = form({
    allow_live_tv: "on",
    max_active_sessions: sessions === 0 ? "" : String(sessions),
    remote_bitrate: megabits(bitrate),
  });
  const result = readLimits(untouched, current);
  expect(result.errors).toBeUndefined();
  expect(result.limits && changedLimits(result.limits, current)).toEqual({
    allow_downloads: false,
  });
});
