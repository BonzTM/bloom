import { expect, it } from "@jest/globals";
import { mockNowPlaying } from "../../../mocks/handlers.js";
import type { Watch } from "../api/playback-schemas.js";
import {
  deliveryLabel,
  endsAt,
  percentWatched,
  streamFacts,
  streamTotalsLabel,
} from "./session-format.js";

const [direct, transcoded] = mockNowPlaying as [Watch, Watch];
const bare: Watch = { ...direct };
delete bare.stream;

it("sums streams, transcodes, and bandwidth, and admits what is missing", () => {
  expect(streamTotalsLabel([direct, transcoded], false)).toBe(
    "2 streams · 1 transcoding · 12.2 Mbit/s",
  );
  expect(streamTotalsLabel([direct, bare], false)).toBe(
    "2 streams · 0 transcoding · at least 8.2 Mbit/s",
  );
  expect(streamTotalsLabel([bare], false)).toBe(
    "1 stream · 0 transcoding · bandwidth not reported",
  );
  expect(streamTotalsLabel([direct], true)).toBe(
    "1+ streams · 0+ transcoding · at least 8.2 Mbit/s",
  );
});

it("expects an end only while something plays and its length is known", () => {
  const asOf = new Date(2026, 8, 24, 20, 0, 0).getTime();
  const half = { ...direct, position_ms: 600_000, runtime_ms: 1_200_000 };
  expect(endsAt(half, asOf)).toMatch(/ends at 0?8:10|20:10/);
  expect(endsAt({ ...half, paused: true }, asOf)).toBe("");
  expect(endsAt({ ...half, runtime_ms: null }, asOf)).toBe("");
  expect(percentWatched(half)).toBe(50);
  expect(percentWatched({ ...half, position_ms: 9_000_000 })).toBe(100);
});

it("says how a stream is delivered and why it is transcoded", () => {
  expect(deliveryLabel(transcoded)).toBe("Transcode to 720p");
  expect(deliveryLabel(direct)).toBe("Direct play · 1080p");
  expect(deliveryLabel(bare)).toBe("Direct play");
  expect(streamFacts(transcoded)).toContainEqual([
    "Because",
    "container not supported, audio codec not supported",
  ]);
  expect(streamFacts(direct)).toContainEqual(["Audio", "5.1"]);
  expect(streamFacts(bare)[0]).toEqual(["Stream", "Not reported"]);
});
