import { z } from "zod/v4";
import {
  activityFilterSchema,
  type ActivityFilter,
} from "../api/playback-schemas.js";

// The activity filter as it lives in the address, so a view can be shared,
// linked to from other pages, and returned to with the back button.
const ACTIVITY_PATH = "/admin/activity";

const QUERY_KEYS: readonly (readonly [keyof ActivityFilter, string])[] = [
  ["mediaServerId", "server"],
  ["mediaUserId", "user"],
  ["libraryId", "library"],
  ["q", "q"],
  ["client", "client"],
  ["deviceId", "device"],
  ["itemType", "type"],
  ["playMethod", "method"],
  ["transcodeReason", "reason"],
  ["source", "source"],
  ["importSource", "import"],
  ["startedAfter", "after"],
  ["startedBefore", "before"],
];

// The page address that shows only what the filter matches.
export function activityHref(filter: ActivityFilter): string {
  const query = new URLSearchParams(writeFilter(filter)).toString();
  return query === "" ? ACTIVITY_PATH : `${ACTIVITY_PATH}?${query}`;
}

// A URL written by hand may carry anything; each value is read on its own
// and a bad one is dropped rather than failing the page.
export function readFilter(params: URLSearchParams): ActivityFilter {
  const filter: Record<string, string> = {};
  for (const [key, name] of QUERY_KEYS) {
    const raw = params.get(name);
    if (raw !== null && raw !== "") {
      filter[key] =
        key === "startedAfter" || key === "startedBefore"
          ? dayToInstant(raw, key === "startedBefore")
          : raw;
    }
  }
  const parsed = activityFilterSchema.safeParse(filter);
  return parsed.success ? parsed.data : readEachField(filter);
}

function readEachField(filter: Record<string, string>): ActivityFilter {
  const valid: Record<string, string> = {};
  for (const [key] of QUERY_KEYS) {
    const value = filter[key];
    if (value === undefined) {
      continue;
    }
    if (activityFilterSchema.safeParse({ [key]: value }).success) {
      valid[key] = value;
    }
  }
  return activityFilterSchema.parse(valid);
}

export function writeFilter(filter: ActivityFilter): Record<string, string> {
  const next: Record<string, string> = {};
  for (const [key, name] of QUERY_KEYS) {
    const value = filter[key];
    if (value !== undefined && value !== "") {
      next[name] = value;
    }
  }
  return next;
}

// A person and a library belong to one server, so taking the server away
// takes them with it.
export function withoutFilter(
  filter: ActivityFilter,
  key: keyof ActivityFilter,
): ActivityFilter {
  const next = new URLSearchParams(writeFilter(filter));
  const dropped: readonly (keyof ActivityFilter)[] =
    key === "mediaServerId"
      ? ["mediaServerId", "mediaUserId", "libraryId"]
      : [key];
  for (const [name, param] of QUERY_KEYS) {
    if (dropped.includes(name)) {
      next.delete(param);
    }
  }
  return readFilter(next);
}

const daySchema = z.iso.date();

// A day from a date input becomes the instant it starts, or the instant the
// next day starts for an exclusive upper bound; browser local time.
export function dayToInstant(day: string, endOfDay: boolean): string {
  if (!daySchema.safeParse(day).success) {
    return day;
  }
  const [year = 0, month = 1, date = 1] = day.split("-").map(Number);
  // setFullYear keeps years below 100 as written; the Date constructor
  // would move them into the 1900s.
  const local = new Date(0);
  local.setFullYear(year, month - 1, date + (endOfDay ? 1 : 0));
  local.setHours(0, 0, 0, 0);
  if (Number.isNaN(local.getTime())) {
    return day;
  }
  return local.toISOString();
}

export function instantToDay(
  instant: string | undefined,
  endOfDay: boolean,
): string {
  if (instant === undefined) {
    return "";
  }
  const local = new Date(instant);
  if (Number.isNaN(local.getTime())) {
    return "";
  }
  if (endOfDay) {
    local.setDate(local.getDate() - 1);
  }
  const pad = (value: number): string => String(value).padStart(2, "0");
  return `${String(local.getFullYear())}-${pad(local.getMonth() + 1)}-${pad(local.getDate())}`;
}
