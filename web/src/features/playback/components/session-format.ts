import type { Watch } from "../api/playback-schemas.js";
import {
  formatActiveTime,
  playMethodLabel,
  streamSummary,
  transcodeReasonsLabel,
} from "./watch-format.js";

// "Transcode to 720p", or only the method when the size is not known.
export function deliveryLabel(watch: Watch): string {
  const method = playMethodLabel(watch.play_method);
  const height = watch.stream?.height ?? 0;
  if (height === 0) {
    return method;
  }
  return watch.play_method === "transcode"
    ? `${method} to ${String(height)}p`
    : `${method} · ${String(height)}p`;
}

export function percentWatched(watch: Watch): number {
  if (watch.runtime_ms === null || watch.runtime_ms <= 0) {
    return 0;
  }
  return Math.min(
    100,
    Math.floor((watch.position_ms / watch.runtime_ms) * 100),
  );
}

// " · ends at 21:40" in the viewer's own time, counted from the moment the
// position was read. A paused stream has no expected end.
export function endsAt(watch: Watch, asOf: number): string {
  if (watch.paused || watch.runtime_ms === null || watch.runtime_ms <= 0) {
    return "";
  }
  const remaining = Math.max(0, watch.runtime_ms - watch.position_ms);
  const end = new Date(asOf + remaining).toLocaleTimeString(undefined, {
    hour: "numeric",
    minute: "2-digit",
  });
  return ` · ends at ${end}`;
}

export function streamFacts(
  watch: Watch,
): readonly (readonly [string, string])[] {
  const stream = streamSummary(watch.stream);
  const reasons = transcodeReasonsLabel(watch.stream);
  const channels = watch.stream?.audio_channels ?? 0;
  const facts: [string, string][] = [
    ["Stream", stream === "" ? "Not reported" : stream],
  ];
  if (channels > 0) {
    facts.push(["Audio", channelsLabel(channels)]);
  }
  if (watch.play_method === "transcode") {
    facts.push(["Because", reasons === "" ? "Not reported" : reasons]);
  }
  facts.push(["Watched", formatActiveTime(watch.active_seconds)]);
  return facts;
}

const CHANNEL_NAMES: Readonly<Record<number, string>> = {
  1: "Mono",
  2: "Stereo",
  6: "5.1",
  8: "7.1",
};

function channelsLabel(channels: number): string {
  return CHANNEL_NAMES[channels] ?? `${String(channels)} channels`;
}

// "3 streams · 1 transcoding · 12.2 Mbit/s". A stream whose bitrate the media
// server does not report is left out of the sum, so the sum says "at least".
export function streamTotalsLabel(
  watches: readonly Watch[],
  more: boolean,
): string {
  const transcodes = watches.filter(
    (w) => w.play_method === "transcode",
  ).length;
  const bitrates = watches.map((w) => w.stream?.bitrate ?? 0);
  const total = bitrates.reduce((sum, bitrate) => sum + bitrate, 0);
  const partial = more || bitrates.includes(0);
  const count = `${String(watches.length)}${more ? "+" : ""}`;
  const parts = [
    `${count} ${watches.length === 1 && !more ? "stream" : "streams"}`,
    `${String(transcodes)}${more ? "+" : ""} transcoding`,
  ];
  parts.push(
    total === 0
      ? "bandwidth not reported"
      : `${partial ? "at least " : ""}${(total / 1_000_000).toFixed(1)} Mbit/s`,
  );
  return parts.join(" · ");
}
