import { describe, expect, it } from "@jest/globals";
import {
  daysOf,
  firstColumn,
  firstWeekday,
  localDay,
  readMonth,
  shiftMonth,
} from "./calendar-month.js";

describe("calendar months", () => {
  it.each([
    ["2027-01", -1, "2026-12"],
    ["2026-12", 1, "2027-01"],
    ["2027-03", 1, "2027-04"],
  ])("moves %s by %i to %s", (month, by, want) => {
    expect(shiftMonth(month, by)).toBe(want);
  });

  it.each([
    ["2027-02", 28, 2],
    ["2028-02", 29, 3],
    ["2027-08", 31, 1],
  ])("gives %s its %i days from column %i", (month, days, column) => {
    expect(daysOf(month)).toHaveLength(days);
    expect(daysOf(month).at(-1)).toBe(`${month}-${String(days)}`);
    expect(firstColumn(month, 0)).toBe(column);
  });

  it.each([
    ["2027-08", 1, 7],
    ["2027-03", 1, 1],
    ["2027-03", 6, 3],
  ])(
    "puts the first of %s in weeks from day %i in column %i",
    (month, first, column) => {
      expect(firstColumn(month, first)).toBe(column);
    },
  );

  it("begins the week as the language does, or with Sunday", () => {
    expect(firstWeekday("en-US")).toBe(0);
    expect(firstWeekday("de-DE")).toBe(1);
    expect(firstWeekday("fa-IR")).toBe(6);
    expect(firstWeekday("de-DE", { weekInfo: { firstDay: 1 } })).toBe(1);
    expect(firstWeekday("de-DE", {})).toBe(0);
  });

  it.each([null, "", "2027-13", "2027-3", "march", "0000-01"])(
    "opens the current month for %p",
    (value) => {
      expect(readMonth(value, "2027-03-01")).toBe("2027-03");
    },
  );

  it("takes today from the clock on the wall", () => {
    const evening = new Date(2027, 2, 1, 23, 30).getTime();
    expect(localDay(evening)).toBe("2027-03-01");
  });
});
