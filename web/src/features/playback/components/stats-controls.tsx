import { useId, useState, type ReactNode } from "react";
import {
  localDay,
  rangeProblem,
  type StatsMetric,
  type StatsWindowChoice,
} from "./stats-window.js";

export const WINDOW_CHOICES = [7, 30, 90, 365] as const;

// The viewer's own zone, as the browser reports it; UTC when it cannot.
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

export type LibraryChoice = Readonly<{
  serverId: string;
  id: string;
  name: string;
}>;

export type LibraryFilter = Readonly<{ serverId: string; id: string }>;

type StatsControlsProps = Readonly<{
  window: StatsWindowChoice;
  onWindowChange: (window: StatsWindowChoice) => void;
  servers: readonly { id: string; name: string }[];
  serverId: string | undefined;
  onServerChange: (id: string | undefined) => void;
  // Libraries with recorded watches; choosing one also selects its server.
  libraries: readonly LibraryChoice[];
  library: LibraryFilter | undefined;
  onLibraryChange: (library: LibraryFilter | undefined) => void;
  timeZone: string;
}>;

const LIBRARY_SEPARATOR = "|";

function libraryValue(library: LibraryFilter): string {
  return `${library.serverId}${LIBRARY_SEPARATOR}${library.id}`;
}

// The window and server a dashboard is computed for, and the zone its
// days and hours are in.
export function StatsControls({
  window,
  onWindowChange,
  servers,
  serverId,
  onServerChange,
  libraries,
  library,
  onLibraryChange,
  timeZone,
}: StatsControlsProps): ReactNode {
  const id = useId();
  return (
    <div className="filter stats-controls">
      <WindowControl window={window} onWindowChange={onWindowChange} />
      {servers.length > 1 || serverId !== undefined ? (
        <>
          <label htmlFor={`${id}-server`}>Server</label>
          <select
            id={`${id}-server`}
            value={serverId ?? ""}
            onChange={(event) => {
              onServerChange(
                event.target.value === "" ? undefined : event.target.value,
              );
            }}
          >
            <option value="">All servers</option>
            {servers.map((server) => (
              <option key={server.id} value={server.id}>
                {server.name}
              </option>
            ))}
          </select>
        </>
      ) : null}
      {libraries.length > 0 || library !== undefined ? (
        <>
          <label htmlFor={`${id}-library`}>Library</label>
          <select
            id={`${id}-library`}
            value={library === undefined ? "" : libraryValue(library)}
            onChange={(event) => {
              const chosen = libraries.find(
                (choice) =>
                  libraryValue({ serverId: choice.serverId, id: choice.id }) ===
                  event.target.value,
              );
              onLibraryChange(
                chosen === undefined
                  ? undefined
                  : { serverId: chosen.serverId, id: chosen.id },
              );
            }}
          >
            <option value="">All libraries</option>
            {libraries.map((choice) => (
              <option
                key={libraryValue({ serverId: choice.serverId, id: choice.id })}
                value={libraryValue({
                  serverId: choice.serverId,
                  id: choice.id,
                })}
              >
                {choice.name}
              </option>
            ))}
          </select>
        </>
      ) : null}
      <span className="row-detail">Days and hours in {timeZone}.</span>
    </div>
  );
}

const CUSTOM = "range";

// The rolling windows, everything, or two days of the viewer's own. Choosing
// "Custom range" opens the days on the last thirty, so there is always a
// valid window behind the charts.
export function WindowControl({
  window,
  onWindowChange,
}: Pick<StatsControlsProps, "window" | "onWindowChange">): ReactNode {
  const id = useId();
  return (
    <>
      <label htmlFor={id}>Window</label>
      <select
        id={id}
        value={window.kind === "days" ? String(window.days) : window.kind}
        onChange={(event) => {
          onWindowChange(readWindow(event.target.value));
        }}
      >
        {WINDOW_CHOICES.map((choice) => (
          <option key={choice} value={String(choice)}>
            Last {String(choice)} days
          </option>
        ))}
        <option value="all">All time</option>
        <option value={CUSTOM}>Custom range</option>
      </select>
      {window.kind === "range" ? (
        <RangeFields
          from={window.from}
          to={window.to}
          onChange={(from, to) => {
            onWindowChange({ kind: "range", from, to });
          }}
        />
      ) : null}
    </>
  );
}

function readWindow(value: string): StatsWindowChoice {
  if (value === "all") {
    return { kind: "all" };
  }
  if (value === CUSTOM) {
    const now = new Date();
    return { kind: "range", from: localDay(now, 29), to: localDay(now) };
  }
  return { kind: "days", days: Number(value) };
}

// The days keep what was typed; only a usable pair changes the window.
function RangeFields({
  from,
  to,
  onChange,
}: Readonly<{
  from: string;
  to: string;
  onChange: (from: string, to: string) => void;
}>): ReactNode {
  const id = useId();
  const [draft, setDraft] = useState({ from, to });
  const today = localDay(new Date());
  const problem = rangeProblem(draft.from, draft.to, today);
  function change(next: Readonly<{ from: string; to: string }>): void {
    setDraft(next);
    if (rangeProblem(next.from, next.to, today) === "") {
      onChange(next.from, next.to);
    }
  }
  return (
    <>
      <label htmlFor={`${id}-from`}>First day</label>
      <input
        id={`${id}-from`}
        type="date"
        max={today}
        value={draft.from}
        onChange={(event) => {
          change({ ...draft, from: event.target.value });
        }}
      />
      <label htmlFor={`${id}-to`}>Last day</label>
      <input
        id={`${id}-to`}
        type="date"
        max={today}
        value={draft.to}
        onChange={(event) => {
          change({ ...draft, to: event.target.value });
        }}
      />
      {problem === "" ? null : (
        <p role="alert" className="field-error">
          {problem}
        </p>
      )}
    </>
  );
}

const METRICS: readonly (readonly [StatsMetric, string])[] = [
  ["plays", "Plays"],
  ["watch_seconds", "Watch time"],
];

// What the charts over time measure.
export function MetricSwitch({
  metric,
  onChange,
}: Readonly<{
  metric: StatsMetric;
  onChange: (metric: StatsMetric) => void;
}>): ReactNode {
  const name = useId();
  return (
    <fieldset className="metric-switch">
      <legend className="visually-hidden">Measure</legend>
      {METRICS.map(([value, label]) => (
        <label key={value}>
          <input
            type="radio"
            name={name}
            checked={metric === value}
            onChange={() => {
              onChange(value);
            }}
          />
          {label}
        </label>
      ))}
    </fieldset>
  );
}
