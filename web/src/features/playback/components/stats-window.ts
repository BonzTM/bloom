import { z } from "zod/v4";
import type { StatsParams, StatsWindow } from "../api/stats-schemas.js";

// The window a dashboard is computed for: the last days, everything, or
// whole calendar days in the viewer's zone, both ends included.
export type StatsWindowChoice =
  | Readonly<{ kind: "days"; days: number }>
  | Readonly<{ kind: "all" }>
  | Readonly<{ kind: "range"; from: string; to: string }>;

export const DEFAULT_WINDOW: StatsWindowChoice = { kind: "days", days: 30 };

export function windowParams(
  choice: StatsWindowChoice,
): Pick<StatsParams, "days" | "range" | "from" | "to"> {
  switch (choice.kind) {
    case "days":
      return { days: choice.days };
    case "all":
      return { range: "all" };
    case "range":
      return { from: choice.from, to: choice.to };
  }
}

const daySchema = z.iso.date();

// A range is used once both days are real and in order; until then the
// dashboard keeps the window it has.
export function rangeProblem(from: string, to: string, today: string): string {
  if (!daySchema.safeParse(from).success || !daySchema.safeParse(to).success) {
    return "Choose a first and a last day.";
  }
  if (to < from) {
    return "The last day must not be before the first day.";
  }
  if (from > today) {
    return "The first day must not be in the future.";
  }
  return "";
}

// A local calendar day, days before now.
export function localDay(now: Date, daysAgo = 0): string {
  const day = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  day.setDate(day.getDate() - daysAgo);
  const pad = (value: number): string => String(value).padStart(2, "0");
  return `${String(day.getFullYear())}-${pad(day.getMonth() + 1)}-${pad(day.getDate())}`;
}

export type StatsMetric = "plays" | "watch_seconds";

// "Plays per week": what a series over time is called for its bucket.
export function seriesTitle(
  metric: StatsMetric,
  bucket: StatsWindow["bucket"],
): string {
  return `${metric === "plays" ? "Plays" : "Watch time"} per ${bucket}`;
}

export const BUCKET_HEADINGS: Readonly<Record<StatsWindow["bucket"], string>> =
  {
    day: "Day",
    week: "Week from",
    month: "Month",
  };

// A month is named by itself, a day or week by its first day.
export function bucketLabel(
  date: string,
  bucket: StatsWindow["bucket"],
): string {
  return bucket === "month" ? date.slice(0, 7) : date;
}
