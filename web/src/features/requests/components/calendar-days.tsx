import { useState, type CSSProperties, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { formatWeekday } from "../../../lib/when.js";
import type { CalendarEntry } from "../api/calendar-schemas.js";
import {
  daysOf,
  entriesByDay,
  firstColumn,
  firstWeekday,
} from "./calendar-month.js";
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
  // Title pages need requests.create; without it the releases carry no links.
  linkTitles: boolean;
}>;

// One list of days. Styles lay it out as a month on a wide screen, and as the
// days with a release on a phone, so both read the same to everybody.
export function CalendarDays({
  month,
  today,
  entries,
  linkTitles,
}: DaysProps): ReactNode {
  const days = entriesByDay(entries);
  const weekday = firstWeekday(navigator.language);
  const weekdays = [...WEEKDAYS.slice(weekday), ...WEEKDAYS.slice(0, weekday)];
  const start = {
    "--calendar-start": firstColumn(month, weekday),
  } as CSSProperties;
  return (
    <div className="calendar">
      <div className="calendar-weekdays" aria-hidden="true">
        {weekdays.map((name) => (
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
            linkTitles={linkTitles}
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
  linkTitles,
}: Readonly<{
  day: string;
  isToday: boolean;
  entries: readonly CalendarEntry[];
  linkTitles: boolean;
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
          {formatWeekday(day)}
          {isToday ? ", today" : ""}
        </time>
      </h3>
      <ul>
        {(all ? entries : entries.slice(0, SHOWN)).map((entry) => (
          <li key={entryKey(entry)}>
            <CalendarRelease entry={entry} linkTitle={linkTitles} />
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
          <span className="visually-hidden"> on {formatWeekday(day)}</span>
        </button>
      ) : null}
    </li>
  );
}

function CalendarRelease({
  entry,
  linkTitle,
}: Readonly<{ entry: CalendarEntry; linkTitle: boolean }>): ReactNode {
  const className = `calendar-release calendar-release-${entry.kind}`;
  const release = (
    <>
      <Poster posterPath={entry.poster_path} title={entry.title} size="w342" />
      <span className="calendar-release-text">
        <span className="calendar-release-title">{entry.title}</span>
        <span className="calendar-release-what">{describeRelease(entry)}</span>
      </span>
    </>
  );
  return linkTitle ? (
    <Link className={className} to={titlePath(entry)}>
      {release}
    </Link>
  ) : (
    <div className={className}>{release}</div>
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
