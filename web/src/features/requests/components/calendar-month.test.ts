import { describe, expect, it } from "@jest/globals";
import {
  daysOf,
  firstColumn,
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
    expect(firstColumn(month)).toBe(column);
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
