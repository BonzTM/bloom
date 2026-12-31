import { expect, it } from "@jest/globals";
import { resolveScope } from "./activity-filter-options.js";
import {
  activityHref,
  readFilter,
  withoutFilter,
} from "./activity-filter-url.js";

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";
const LOFT = "3d7f1a2b-0000-4000-8000-000000000002";
const none = { server: "", person: "", library: "" };

it("takes the server from a chosen person", () => {
  expect(resolveScope({ ...none, person: `${CABIN}|u|1` }, none)).toEqual({
    mediaServerId: CABIN,
    mediaUserId: "u|1",
  });
});

it("lets go of what lives on another server than the one just chosen", () => {
  const before = {
    server: CABIN,
    person: `${CABIN}|alice`,
    library: `${CABIN}|shows`,
  };
  expect(resolveScope({ ...before, server: LOFT }, before)).toEqual({
    mediaServerId: LOFT,
  });
  expect(resolveScope({ ...before, person: `${LOFT}|bob` }, before)).toEqual({
    mediaServerId: LOFT,
    mediaUserId: "bob",
  });
});

it("lets go of the person and library when all servers are chosen", () => {
  const before = {
    server: CABIN,
    person: `${CABIN}|alice`,
    library: `${CABIN}|shows`,
  };
  expect(resolveScope({ ...before, server: "" }, before)).toEqual({});
  expect(
    resolveScope({ ...before, server: "", person: `${LOFT}|bob` }, before),
  ).toEqual({ mediaServerId: LOFT, mediaUserId: "bob" });
});

it("removes a server together with its person and library", () => {
  const filter = {
    mediaServerId: CABIN,
    mediaUserId: "alice",
    libraryId: "shows",
    client: "Web",
  };
  expect(withoutFilter(filter, "mediaServerId")).toEqual({ client: "Web" });
  expect(withoutFilter(filter, "libraryId")).toEqual({
    mediaServerId: CABIN,
    mediaUserId: "alice",
    client: "Web",
  });
});

it("writes a filter to an address it reads back", () => {
  const filter = {
    mediaServerId: CABIN,
    mediaUserId: "a b&c",
    transcodeReason: "AudioCodecNotSupported",
    importSource: "statistics_backup" as const,
  };
  const href = activityHref(filter);
  expect(readFilter(new URL(href, "http://x").searchParams)).toEqual(filter);
  expect(activityHref({})).toBe("/admin/activity");
});
