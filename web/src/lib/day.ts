// Calendar days in the viewer's own time zone, as <input type="date"> uses
// them: YYYY-MM-DD.
const DAY_PATTERN = /^(\d{4})-(\d{2})-(\d{2})$/u;

export function localDay(moment: Date): string {
  const year = String(moment.getFullYear()).padStart(4, "0");
  const month = String(moment.getMonth() + 1).padStart(2, "0");
  const day = String(moment.getDate()).padStart(2, "0");
  return `${year}-${month}-${day}`;
}

export function localTime(moment: Date): string {
  const hours = String(moment.getHours()).padStart(2, "0");
  return `${hours}:${String(moment.getMinutes()).padStart(2, "0")}`;
}

// The last second of that day, so "ends on Friday" includes Friday.
// Undefined for text that is not a real day.
export function endOfLocalDay(day: string): Date | undefined {
  const match = DAY_PATTERN.exec(day);
  if (match === null) {
    return undefined;
  }
  const end = new Date(
    Number(match[1]),
    Number(match[2]) - 1,
    Number(match[3]),
    23,
    59,
    59,
  );
  return localDay(end) === day ? end : undefined;
}
