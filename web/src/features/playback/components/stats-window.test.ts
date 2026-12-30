import { expect, it } from "@jest/globals";
import {
  bucketLabel,
  localDay,
  rangeProblem,
  seriesTitle,
  windowParams,
} from "./stats-window.js";

it("asks the server for exactly one kind of window", () => {
  expect(windowParams({ kind: "days", days: 7 })).toEqual({ days: 7 });
  expect(windowParams({ kind: "all" })).toEqual({ range: "all" });
  expect(
    windowParams({ kind: "range", from: "2026-01-01", to: "2026-01-31" }),
  ).toEqual({ from: "2026-01-01", to: "2026-01-31" });
});

it("explains a range that cannot be used", () => {
  const today = "2026-09-24";
  expect(rangeProblem("2026-09-01", "2026-09-01", today)).toBe("");
  expect(rangeProblem("", "2026-09-01", today)).toMatch(/first and a last/);
  expect(rangeProblem("2026-09-02", "2026-09-01", today)).toMatch(/before/);
  expect(rangeProblem("2026-09-25", "2026-09-26", today)).toMatch(/future/);
});

it("names days, weeks, and months", () => {
  expect(localDay(new Date(2026, 2, 1), 1)).toBe("2026-02-28");
  expect(seriesTitle("watch_seconds", "week")).toBe("Watch time per week");
  expect(bucketLabel("2026-09-01", "month")).toBe("2026-09");
  expect(bucketLabel("2026-09-21", "week")).toBe("2026-09-21");
});
