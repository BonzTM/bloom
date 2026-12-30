import { z } from "zod/v4";
import { limitBounds, type Limits } from "../api/people-schemas.js";

export type LimitField = "max_active_sessions" | "remote_bitrate";
export type LimitErrors = Partial<Record<LimitField, string>>;
export type ReadLimitsResult =
  | Readonly<{ limits: Limits; errors?: undefined }>
  | Readonly<{ limits?: undefined; errors: LimitErrors }>;

const BITS_PER_MEGABIT = 1_000_000;

const sessionsSchema = z
  .string()
  .trim()
  .regex(/^\d{0,3}$/u)
  .transform(Number)
  .pipe(z.number().max(limitBounds.maxSessions));

const bitrateSchema = z
  .string()
  .trim()
  .regex(/^(?:\d{1,4}(?:[.,]\d{1,6})?)?$/u)
  .transform((text) =>
    Math.round(Number(text.replace(",", ".")) * BITS_PER_MEGABIT),
  )
  .refine(
    (bits) =>
      bits === 0 ||
      (bits >= limitBounds.minBitrate && bits <= limitBounds.maxBitrate),
  );

// Empty means no limit, which the server writes as zero. A value still as the
// form showed it is kept without judging it: the media server may hold one
// Bloom would not accept as new.
export function readLimits(data: FormData, current?: Limits): ReadLimitsResult {
  const sessionsText = text(data, "max_active_sessions");
  const bitrateText = text(data, "remote_bitrate");
  const sessions =
    current !== undefined && sessionsText === count(current.max_active_sessions)
      ? kept(current.max_active_sessions)
      : sessionsSchema.safeParse(sessionsText);
  const bitrate =
    current !== undefined &&
    bitrateText === megabits(current.remote_bitrate_limit)
      ? kept(current.remote_bitrate_limit)
      : bitrateSchema.safeParse(bitrateText);
  if (sessions.success && bitrate.success) {
    return {
      limits: {
        allow_downloads: data.get("allow_downloads") !== null,
        allow_live_tv: data.get("allow_live_tv") !== null,
        max_active_sessions: sessions.data,
        remote_bitrate_limit: bitrate.data,
      },
    };
  }
  const errors: LimitErrors = {};
  if (!sessions.success) {
    errors.max_active_sessions = `Enter a whole number up to ${String(limitBounds.maxSessions)}, or leave it empty for no limit.`;
  }
  if (!bitrate.success) {
    errors.remote_bitrate =
      "Enter megabits per second, such as 8 or 2.5, or leave it empty for no limit.";
  }
  return { errors };
}

function kept(value: number) {
  return { success: true, data: value } as const;
}

// The limits that differ from the current ones.
export function changedLimits(next: Limits, current: Limits): Partial<Limits> {
  const changed: Partial<Limits> = {};
  if (next.allow_downloads !== current.allow_downloads) {
    changed.allow_downloads = next.allow_downloads;
  }
  if (next.allow_live_tv !== current.allow_live_tv) {
    changed.allow_live_tv = next.allow_live_tv;
  }
  if (next.max_active_sessions !== current.max_active_sessions) {
    changed.max_active_sessions = next.max_active_sessions;
  }
  if (next.remote_bitrate_limit !== current.remote_bitrate_limit) {
    changed.remote_bitrate_limit = next.remote_bitrate_limit;
  }
  return changed;
}

export function count(limit: number): string {
  return limit === 0 ? "" : String(limit);
}

// Six decimals hold every whole number of bits per second.
export function megabits(bitsPerSecond: number): string {
  return bitsPerSecond === 0
    ? ""
    : (bitsPerSecond / BITS_PER_MEGABIT).toFixed(6).replace(/\.?0+$/u, "");
}

function text(data: FormData, name: string): string {
  const value = data.get(name);
  return typeof value === "string" ? value : "";
}
