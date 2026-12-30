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
  .regex(/^(?:\d{1,4}(?:[.,]\d{1,3})?)?$/u)
  .transform((text) =>
    Math.round(Number(text.replace(",", ".")) * BITS_PER_MEGABIT),
  )
  .refine(
    (bits) =>
      bits === 0 ||
      (bits >= limitBounds.minBitrate && bits <= limitBounds.maxBitrate),
  );

// Empty means no limit, which the server writes as zero.
export function readLimits(data: FormData): ReadLimitsResult {
  const sessions = sessionsSchema.safeParse(text(data, "max_active_sessions"));
  const bitrate = bitrateSchema.safeParse(text(data, "remote_bitrate"));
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

export function megabits(bitsPerSecond: number): string {
  return bitsPerSecond === 0 ? "" : String(bitsPerSecond / BITS_PER_MEGABIT);
}

function text(data: FormData, name: string): string {
  const value = data.get(name);
  return typeof value === "string" ? value : "";
}
