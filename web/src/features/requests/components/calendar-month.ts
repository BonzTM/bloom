import type { CalendarEntry } from "../api/calendar-schemas.js";

// Months and days of the release calendar, as text such as "2027-03" and
// "2027-03-01". They belong to no time zone, so all sums are in UTC.
const MONTH = /^\d{4}-(0[1-9]|1[0-2])$/;

// The day on the viewer's own wall calendar.
export function localDay(now: number): string {
  const date = new Date(now);
  return [
    String(date.getFullYear()).padStart(4, "0"),
    String(date.getMonth() + 1).padStart(2, "0"),
    String(date.getDate()).padStart(2, "0"),
  ].join("-");
}

// The month of an address, or the current one when it names none.
export function readMonth(value: string | null, today: string): string {
  return value !== null && MONTH.test(value) && value > "1000"
    ? value
    : today.slice(0, 7);
}

export function shiftMonth(month: string, by: number): string {
  const date = new Date(`${month}-01T00:00:00Z`);
  date.setUTCMonth(date.getUTCMonth() + by);
  return date.toISOString().slice(0, 7);
}

export function daysOf(month: string): string[] {
  const date = new Date(`${shiftMonth(month, 1)}-01T00:00:00Z`);
  date.setUTCDate(0);
  return Array.from(
    { length: date.getUTCDate() },
    (_, index) => `${month}-${String(index + 1).padStart(2, "0")}`,
  );
}

// The column of the month's first day, from 1 for Sunday.
export function firstColumn(month: string): number {
  return new Date(`${month}-01T00:00:00Z`).getUTCDay() + 1;
}

export function entriesByDay(
  entries: readonly CalendarEntry[],
): ReadonlyMap<string, readonly CalendarEntry[]> {
  const days = new Map<string, CalendarEntry[]>();
  for (const entry of entries) {
    const list = days.get(entry.day);
    if (list === undefined) {
      days.set(entry.day, [entry]);
    } else {
      list.push(entry);
    }
  }
  return days;
}
