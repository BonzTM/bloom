// How Bloom writes a moment, everywhere: how long ago within a week, the
// date otherwise, and the exact time where someone asks for it. Formats follow
// the viewer's own locale and time zone.
const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;
const WEEK = 7 * DAY;

const DATE: Intl.DateTimeFormatOptions = {
  day: "numeric",
  month: "short",
  year: "numeric",
};

// "Sep 23, 2026".
export function formatDate(value: string | Date): string {
  return new Date(value).toLocaleDateString(undefined, DATE);
}

// "Sep 23, 2026, 9:00 PM".
export function formatExact(value: string | Date): string {
  return new Date(value).toLocaleString(undefined, {
    ...DATE,
    hour: "numeric",
    minute: "2-digit",
  });
}

// "9:00 PM".
export function formatTime(value: string | Date): string {
  return new Date(value).toLocaleTimeString(undefined, {
    hour: "numeric",
    minute: "2-digit",
  });
}

// "Sep 23, 2026, 9:00:12 PM", to tell two moments of one minute apart.
export function formatSecond(value: string | Date): string {
  return `${formatDate(value)}, ${formatClock(value)}`;
}

// "9:00:12 PM", for moments inside one evening.
export function formatClock(value: string | Date): string {
  return new Date(value).toLocaleTimeString(undefined);
}

// A day or a month without a time zone. It is Gregorian in every locale, because
// the numbers of the days beside it are.
const PLAIN: Intl.DateTimeFormatOptions = {
  calendar: "gregory",
  timeZone: "UTC",
};

// A calendar day that belongs to no time zone, such as a release date or a
// chart's day: "Sep 23, 2026", or "Sep 23" where the year is plain.
export function formatCalendarDay(day: string, withYear = true): string {
  return new Date(day).toLocaleDateString(undefined, {
    ...PLAIN,
    day: "numeric",
    month: "short",
    ...(withYear ? { year: "numeric" } : {}),
  });
}

// "Monday, March 1".
export function formatWeekday(day: string): string {
  return new Date(day).toLocaleDateString(undefined, {
    ...PLAIN,
    weekday: "long",
    month: "long",
    day: "numeric",
  });
}

// "Sep 2026" for "2026-09".
export function formatMonth(month: string): string {
  return new Date(`${month}-01`).toLocaleDateString(undefined, {
    ...PLAIN,
    month: "short",
    year: "numeric",
  });
}

// "3 h ago", "in 2 days", or the date once a week lies between.
export function formatWhen(value: string, now: number): string {
  const apart = Date.parse(value) - now;
  const distance = Math.abs(apart);
  if (distance >= WEEK) {
    return formatDate(value);
  }
  if (distance < MINUTE) {
    return apart > 0 ? "in a moment" : "just now";
  }
  const span = spanLabel(distance);
  return apart > 0 ? `in ${span}` : `${span} ago`;
}

function spanLabel(distance: number): string {
  if (distance < HOUR) {
    return `${String(Math.floor(distance / MINUTE))} min`;
  }
  if (distance < DAY) {
    return `${String(Math.floor(distance / HOUR))} h`;
  }
  const days = Math.floor(distance / DAY);
  return days === 1 ? "1 day" : `${String(days)} days`;
}
