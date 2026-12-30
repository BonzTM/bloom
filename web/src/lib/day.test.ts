import { expect, it } from "@jest/globals";
import { endOfLocalDay, localDay } from "./day.js";

it("round-trips a day through its last second", () => {
  const end = endOfLocalDay("2027-02-28");
  expect(end?.getHours()).toBe(23);
  expect(end?.getSeconds()).toBe(59);
  expect(localDay(end ?? new Date(0))).toBe("2027-02-28");
});

it.each(["", "2027-02-30", "2027-13-01", "28.02.2027", "tomorrow"])(
  "refuses %j",
  (day) => {
    expect(endOfLocalDay(day)).toBeUndefined();
  },
);
