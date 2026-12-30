import { useId, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../../../components/async-status.js";
import { BarChart } from "../../../components/charts/bar-chart.js";
import {
  formatCount,
  formatDuration,
  type ChartFormat,
  type ChartPoint,
} from "../../../components/charts/chart-data.js";
import { LineChart } from "../../../components/charts/line-chart.js";
import type {
  StatsBreakdown,
  StatsDailyBucket,
  StatsLibrary,
  StatsPatterns,
  StatsTitle,
  StatsTotals,
  StatsUser,
  StatsWindow,
} from "../api/stats-schemas.js";
import { libraryPath } from "../../catalog/components/catalog-format.js";
import { activityHref } from "./activity-filter-url.js";
import {
  BUCKET_HEADINGS,
  bucketLabel,
  seriesTitle,
  type StatsMetric,
} from "./stats-window.js";
import { TitleTiles, type TitleMetric } from "./title-tiles.js";
import { playMethodLabel } from "./watch-format.js";

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

export function TotalsCards({
  totals,
}: Readonly<{ totals: StatsTotals }>): ReactNode {
  const cards = [
    { label: "Plays", value: formatCount(totals.plays) },
    { label: "Watch time", value: formatDuration(totals.watch_seconds) },
    { label: "People", value: formatCount(totals.unique_users) },
    { label: "Titles", value: formatCount(totals.unique_titles) },
  ];
  return (
    <ul className="stat-cards" aria-label="Totals">
      {cards.map((card) => (
        <li key={card.label} className="stat-card">
          <span className="stat-card-label">{card.label}</span>
          <strong className="stat-card-value">{card.value}</strong>
        </li>
      ))}
    </ul>
  );
}

export function DailyCharts({
  items,
  metric,
  bucket,
}: Readonly<{
  items: readonly StatsDailyBucket[];
  metric: StatsMetric;
  bucket: StatsWindow["bucket"];
}>): ReactNode {
  return (
    <LineChart
      title={seriesTitle(metric, bucket)}
      labelHeading={BUCKET_HEADINGS[bucket]}
      valueHeading={METRIC_NAMES[metric]}
      points={items.map((item) => ({
        label: bucketLabel(item.date, bucket),
        value: item[metric],
      }))}
      format={METRIC_FORMATS[metric]}
    />
  );
}

const METRIC_NAMES: Readonly<Record<StatsMetric, string>> = {
  plays: "Plays",
  watch_seconds: "Watch time",
};

const METRIC_FORMATS: Readonly<Record<StatsMetric, ChartFormat>> = {
  plays: formatCount,
  watch_seconds: formatDuration,
};

export function PatternCharts({
  patterns,
  metric,
}: Readonly<{ patterns: StatsPatterns; metric: StatsMetric }>): ReactNode {
  return (
    <div className="chart-grid">
      <BarChart
        title={`${METRIC_NAMES[metric]} by weekday`}
        labelHeading="Weekday"
        valueHeading={METRIC_NAMES[metric]}
        orientation="vertical"
        points={patterns.weekdays.map((b) => ({
          label: WEEKDAYS[b.weekday] ?? String(b.weekday),
          value: b[metric],
        }))}
        format={METRIC_FORMATS[metric]}
      />
      <BarChart
        title={`${METRIC_NAMES[metric]} by hour`}
        labelHeading="Hour"
        valueHeading={METRIC_NAMES[metric]}
        orientation="vertical"
        points={patterns.hours.map((b) => ({
          label: `${String(b.hour).padStart(2, "0")}:00`,
          value: b[metric],
        }))}
        format={METRIC_FORMATS[metric]}
      />
    </div>
  );
}

// Ranked artwork rows, one per kind.
export function TitleTileRows({
  titles,
  metric,
  heading,
}: Readonly<{
  titles: readonly StatsTitle[];
  metric: TitleMetric;
  heading: (kind: "movie" | "series") => string;
}>): ReactNode {
  const byKind = (kind: StatsTitle["kind"]): StatsTitle[] =>
    titles.filter((t) => t.kind === kind);
  return (
    <>
      <TitleTiles
        title={heading("movie")}
        titles={byKind("movie")}
        metric={metric}
      />
      <TitleTiles
        title={heading("series")}
        titles={byKind("series")}
        metric={metric}
      />
    </>
  );
}

export function TitleCharts({
  titles,
}: Readonly<{ titles: readonly StatsTitle[] }>): ReactNode {
  return (
    <TitleTileRows
      titles={titles}
      metric="plays"
      heading={(kind) =>
        kind === "movie" ? "Most watched movies" : "Most watched series"
      }
    />
  );
}

// People ranked by watch time, each card linking to that person's page;
// the server id is part of the address because a media user exists per
// server.
export function UsersChart({
  users,
}: Readonly<{ users: readonly StatsUser[] }>): ReactNode {
  const id = useId();
  return (
    <figure className="tile-figure" aria-labelledby={id}>
      <figcaption id={id}>Most active people</figcaption>
      {users.length === 0 ? (
        <p className="chart-empty">Nothing recorded in this window.</p>
      ) : (
        <ol className="people-grid" aria-label="People with statistics">
          {users.map((u, index) => {
            const name = u.username || u.media_user_id;
            return (
              <li
                key={`${u.media_server_id}/${u.media_user_id}`}
                className="person-card"
              >
                <span className="avatar" aria-hidden="true">
                  {name.slice(0, 1).toUpperCase()}
                </span>
                <span className="person-card-body">
                  <Link
                    to={userStatsPath(u.media_server_id, u.media_user_id)}
                    className="person-card-name"
                  >
                    {name}
                  </Link>
                  <span className="person-card-metric">
                    {formatDuration(u.watch_seconds)} · {formatCount(u.plays)}{" "}
                    {u.plays === 1 ? "play" : "plays"}
                  </span>
                </span>
                <span className="tile-rank" aria-hidden="true">
                  {index + 1}
                </span>
              </li>
            );
          })}
        </ol>
      )}
      <p className="section-intro">
        <Link to={EVERYONE_PATH}>See everyone</Link>
      </p>
    </figure>
  );
}

export const EVERYONE_PATH = "/admin/statistics/people";

export const UNKNOWN_LIBRARY = "Unknown library";

// Libraries ranked by plays. Watches recorded before their library was
// known are grouped under one unknown row.
export function LibrariesChart({
  libraries,
}: Readonly<{ libraries: readonly StatsLibrary[] }>): ReactNode {
  const id = useId();
  return (
    <figure className="tile-figure" aria-labelledby={id}>
      <figcaption id={id}>Most watched libraries</figcaption>
      {libraries.length === 0 ? (
        <p className="chart-empty">Nothing recorded in this window.</p>
      ) : (
        <ol className="library-grid">
          {libraries.map((library) => (
            <li
              key={`${library.media_server_id}/${library.library_id}`}
              className="library-card"
            >
              <span className="library-card-name">
                {library.library_id === "" ? (
                  UNKNOWN_LIBRARY
                ) : (
                  <Link
                    to={libraryPath(
                      library.media_server_id,
                      library.library_id,
                    )}
                  >
                    {library.library_name}
                  </Link>
                )}
              </span>
              <dl className="library-card-stats">
                <div>
                  <dt>Plays</dt>
                  <dd>{formatCount(library.plays)}</dd>
                </div>
                <div>
                  <dt>Watch time</dt>
                  <dd>{formatDuration(library.watch_seconds)}</dd>
                </div>
                <div>
                  <dt>People</dt>
                  <dd>{formatCount(library.unique_users)}</dd>
                </div>
                <div>
                  <dt>Titles</dt>
                  <dd>{formatCount(library.unique_titles)}</dd>
                </div>
              </dl>
              {library.library_id === "" ? null : (
                <Link
                  to={activityHref({
                    mediaServerId: library.media_server_id,
                    libraryId: library.library_id,
                  })}
                >
                  Full history
                  <span className="visually-hidden">
                    {" "}
                    of {library.library_name}
                  </span>
                </Link>
              )}
            </li>
          ))}
        </ol>
      )}
    </figure>
  );
}

export function userStatsPath(
  mediaServerId: string,
  mediaUserId: string,
): string {
  return `/admin/statistics/users/${encodeURIComponent(mediaServerId)}/${encodeURIComponent(mediaUserId)}`;
}

export function BreakdownCharts({
  clients,
  devices,
  playMethods,
}: Readonly<{
  clients: readonly StatsBreakdown[];
  devices: readonly StatsBreakdown[];
  playMethods: readonly StatsBreakdown[];
}>): ReactNode {
  const points = (
    rows: readonly StatsBreakdown[],
    label = (n: string) => n,
  ): ChartPoint[] =>
    rows.map((r) => ({ label: label(r.name), value: r.plays }));
  return (
    <div className="chart-grid chart-grid-3">
      <BarChart
        title="Clients"
        labelHeading="Client"
        valueHeading="Plays"
        points={points(clients)}
      />
      <BarChart
        title="Devices"
        labelHeading="Device"
        valueHeading="Plays"
        points={points(devices)}
      />
      <BarChart
        title="Play methods"
        labelHeading="Method"
        valueHeading="Plays"
        points={points(playMethods, (name) => methodLabel(name))}
      />
    </div>
  );
}

function methodLabel(name: string): string {
  switch (name) {
    case "direct_play":
    case "direct_stream":
    case "transcode":
    case "unknown":
      return playMethodLabel(name);
    default:
      return name;
  }
}

export function ReportFailed({
  what,
  onRetry,
}: Readonly<{ what: string; onRetry: () => Promise<unknown> }>): ReactNode {
  return (
    <>
      <AsyncStatus kind="alert">{what} could not be loaded.</AsyncStatus>
      <button
        type="button"
        onClick={() => {
          void onRetry();
        }}
      >
        Retry
      </button>
    </>
  );
}
