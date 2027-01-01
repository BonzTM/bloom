import { expect, it, jest } from "@jest/globals";
import {
  formatCalendarDay,
  formatDate,
  formatExact,
  formatMonth,
  formatWeekday,
  formatWhen,
} from "./when.js";

const NOW = Date.parse("2026-09-24T12:00:00Z");
const before = (ms: number): string => new Date(NOW - ms).toISOString();
const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

it("counts back within a week and names the date after it", () => {
  expect(formatWhen(before(20_000), NOW)).toBe("just now");
  expect(formatWhen(before(5 * MINUTE), NOW)).toBe("5 min ago");
  expect(formatWhen(before(3 * HOUR + 59 * MINUTE), NOW)).toBe("3 h ago");
  expect(formatWhen(before(DAY), NOW)).toBe("1 day ago");
  expect(formatWhen(before(7 * DAY - 1), NOW)).toBe("6 days ago");
  expect(formatWhen(before(7 * DAY), NOW)).toBe(formatDate(before(7 * DAY)));
});

it("counts forward the same way", () => {
  expect(formatWhen(before(-30_000), NOW)).toBe("in a moment");
  expect(formatWhen(before(-2 * DAY), NOW)).toBe("in 2 days");
});

it("keeps a calendar day the same day in every time zone", () => {
  expect(formatCalendarDay("2026-09-23")).toBe("Sep 23, 2026");
  expect(formatCalendarDay("2026-09-23", false)).toBe("Sep 23");
  expect(formatMonth("2026-09")).toBe("Sep 2026");
});

// A locale with another calendar would count days that do not fit the numbers.
it("keeps plain days and months Gregorian in every locale", () => {
  const asked = jest.spyOn(Date.prototype, "toLocaleDateString");
  const persian = (format: () => string): string => {
    asked.mockImplementationOnce(function (this: Date, _, options) {
      return new Intl.DateTimeFormat("fa-IR-u-nu-latn", options).format(this);
    });
    return format();
  };
  expect(persian(() => formatMonth("2027-03"))).toContain("2027");
  expect(persian(() => formatCalendarDay("2027-03-31"))).toContain("31");
  expect(persian(() => formatWeekday("2027-03-31"))).toContain("31");
  asked.mockRestore();
});

it("spells the exact moment out", () => {
  expect(formatExact(new Date(2026, 8, 23, 21, 0))).toMatch(
    /^Sep 23, 2026, 9:00\sPM$/,
  );
});
