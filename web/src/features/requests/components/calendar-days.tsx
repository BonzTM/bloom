import { useState, type CSSProperties, type ReactNode } from "react";
import { Link } from "react-router-dom";
import type { CalendarEntry } from "../api/calendar-schemas.js";
import { daysOf, entriesByDay, firstColumn } from "./calendar-month.js";
import { releaseTypeLabel } from "./detail-format.js";
import { Poster } from "./poster.js";
import { titlePath } from "./title-grid.js";

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"] as const;

// A day shows this many releases before its button for the rest.
const SHOWN = 4;

type DaysProps = Readonly<{
  month: string;
  today: string;
  entries: readonly CalendarEntry[];
}>;

// One list of days. Styles lay it out as a month on a wide screen, and as the
// days with a release on a phone, so both read the same to everybody.
export function CalendarDays({ month, today, entries }: DaysProps): ReactNode {
  const days = entriesByDay(entries);
  const start = { "--calendar-start": firstColumn(month) } as CSSProperties;
  return (
    <div className="calendar">
      <div className="calendar-weekdays" aria-hidden="true">
        {WEEKDAYS.map((name) => (
          <span key={name}>{name}</span>
        ))}
      </div>
      <ol className="calendar-days" style={start}>
        {daysOf(month).map((day) => (
          <CalendarDay
            key={day}
            day={day}
            isToday={day === today}
            entries={days.get(day) ?? []}
          />
        ))}
      </ol>
    </div>
  );
}

function CalendarDay({
  day,
  isToday,
  entries,
}: Readonly<{
  day: string;
  isToday: boolean;
  entries: readonly CalendarEntry[];
}>): ReactNode {
  const [all, setAll] = useState(false);
  const number = (
    <span className="calendar-number" aria-hidden="true">
      {Number(day.slice(8))}
    </span>
  );
  if (entries.length === 0) {
    return (
      <li
        className={`calendar-day calendar-day-empty${isToday ? " calendar-today" : ""}`}
        aria-hidden="true"
      >
        {number}
      </li>
    );
  }
  const hidden = entries.length - SHOWN;
  return (
    <li
      className={`calendar-day${isToday ? " calendar-today" : ""}`}
      aria-current={isToday ? "date" : undefined}
    >
      <h3>
        {number}
        <time dateTime={day} className="calendar-date">
          {formatDay(day)}
          {isToday ? ", today" : ""}
        </time>
      </h3>
      <ul>
        {(all ? entries : entries.slice(0, SHOWN)).map((entry) => (
          <li key={entryKey(entry)}>
            <CalendarRelease entry={entry} />
          </li>
        ))}
      </ul>
      {hidden > 0 ? (
        <button
          type="button"
          className="btn-ghost calendar-more"
          aria-expanded={all}
          onClick={() => {
            setAll(!all);
          }}
        >
          {all ? "Show fewer" : `Show ${String(hidden)} more`}
          <span className="visually-hidden"> on {formatDay(day)}</span>
        </button>
      ) : null}
    </li>
  );
}

function CalendarRelease({
  entry,
}: Readonly<{ entry: CalendarEntry }>): ReactNode {
  return (
    <Link
      className={`calendar-release calendar-release-${entry.kind}`}
      to={titlePath(entry)}
    >
      <Poster posterPath={entry.poster_path} title={entry.title} size="w342" />
      <span className="calendar-release-text">
        <span className="calendar-release-title">{entry.title}</span>
        <span className="calendar-release-what">{describeRelease(entry)}</span>
      </span>
    </Link>
  );
}

// "Digital", "S2 E3 · The Return", or "Special 1 · Reunion".
export function describeRelease(entry: CalendarEntry): string {
  if (entry.release_type !== "episode") {
    return releaseTypeLabel(entry.release_type);
  }
  if (entry.episode === null) {
    return "Episode";
  }
  const { season_number, episode_number, name } = entry.episode;
  const number =
    season_number === 0
      ? `Special ${String(episode_number)}`
      : `S${String(season_number)} E${String(episode_number)}`;
  return name === "" ? number : `${number} · ${name}`;
}

// A title has each kind of date once, and each episode once.
function entryKey(entry: CalendarEntry): string {
  return [
    entry.kind,
    entry.provider_id,
    entry.release_type,
    entry.episode?.season_number,
    entry.episode?.episode_number,
  ].join("-");
}

// "Monday, March 1".
function formatDay(day: string): string {
  return new Date(day).toLocaleDateString(undefined, {
    weekday: "long",
    month: "long",
    day: "numeric",
    timeZone: "UTC",
  });
}
