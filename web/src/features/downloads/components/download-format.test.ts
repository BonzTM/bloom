import { expect, it } from "@jest/globals";
import type { Download } from "../api/download-schemas.js";
import { mockDownload } from "../../../mocks/download-handlers.js";
import { reasonText, viewOf } from "./download-format.js";

type State = NonNullable<Download["job"]>["state"];

const at = (state: State, removed = false): Download =>
  mockDownload(1, {
    phase: "following",
    client: { ...mockDownload(1).client, removed },
    job: { state, left: 0, seen_at: "2027-01-02T12:00:00Z" },
  });

it("needs a person for what stalls or is missing, but not when it was done", () => {
  const missing_since = "2027-01-02T12:00:00Z";
  expect(viewOf({ ...at("downloading"), stalled: true })).toBe("attention");
  expect(viewOf({ ...at("paused"), missing_since })).toBe("attention");
  expect(viewOf({ ...at("finished"), missing_since })).toBe("ended");
  expect(viewOf({ ...at("downloading", true), missing_since })).toBe("ended");
});

it("needs a person for what is left behind, until it is handled", () => {
  const handled_at = "2027-01-02T12:00:00Z";
  expect(viewOf({ ...at("finished"), leftover: true })).toBe("attention");
  for (const state of ["finished", "failed", "needs_attention"] as const) {
    expect(viewOf({ ...at(state), handled_at })).toBe("ended");
  }
});

it("needs a person for the files of a removed job, until it is handled", () => {
  const removed_at = "2027-01-02T12:00:00Z";
  for (const state of ["downloading", "finished", "failed"] as const) {
    expect(viewOf({ ...at(state), removed_at })).toBe("attention");
    expect(viewOf({ ...at(state), removed_at, handled_at: removed_at })).toBe(
      "ended",
    );
  }
});

// The same table as testDownloadViews of the server.
it.each([
  ["waiting", "running"],
  ["sending", "running"],
  ["uncertain", "attention"],
  ["failed", "attention"],
  ["given_up", "ended"],
] as const)("lists one that is %s under %s", (phase, view) => {
  expect(viewOf(mockDownload(1, { phase }))).toBe(view);
});

it.each([
  ["queued", "running"],
  ["downloading", "running"],
  ["paused", "running"],
  ["processing", "running"],
  ["unknown", "running"],
  ["finished", "ended"],
  ["needs_attention", "attention"],
  ["failed", "attention"],
] as const)("lists a job that is %s under %s", (state, view) => {
  expect(viewOf(at(state))).toBe(view);
  expect(viewOf(at(state, true))).toBe("ended");
});

it("says that the file of the site was too large, and what Bloom takes", () => {
  expect(
    reasonText({
      ...mockDownload(1, { phase: "failed", reason: "site_too_large" }),
      release: { name: "Release.1", site_name: "Site", protocol: "newznab" },
    }),
  ).toBe("Site sent a file that is too large. Bloom takes at most 32 MiB.");
});

it("speaks of other sites only for a torrent that was blocked", () => {
  const blocked = (protocol: "newznab" | "torznab") =>
    reasonText({
      ...mockDownload(1, { phase: "failed", reason: "release_blocked" }),
      release: { name: "Release.1", site_name: "Site", protocol },
    });
  expect(blocked("newznab")).toBe(
    "This release was blocked. So Bloom did not send it.",
  );
  expect(blocked("torznab")).toContain("the same torrent from another site");
});
