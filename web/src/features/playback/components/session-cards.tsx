import { useId, type ReactNode } from "react";
import { Link } from "react-router-dom";
import type { Watch } from "../api/playback-schemas.js";
import { ItemImage } from "./item-image.js";
import { SessionControls } from "./session-controls.js";
import {
  deliveryLabel,
  endsAt,
  percentWatched,
  streamFacts,
} from "./session-format.js";
import { userStatsPath } from "./stats-panels.js";
import {
  formatPosition,
  itemTitle,
  watchPath,
  whereLabel,
} from "./watch-format.js";

// One card per active session, all the same size: a poster, who, what, how
// far along, and where and how. Each card is an article named by the person, so
// the list reads as "alice, bob" and each card's details follow. One line says
// where and how; the stream itself is folded away under it. `asOf` is when the
// positions were read, which the expected end is counted from.
export function SessionCards({
  watches,
  label,
  asOf,
}: Readonly<{
  watches: readonly Watch[];
  label: string;
  asOf: number;
}>): ReactNode {
  return (
    <ul className="session-cards" aria-label={label}>
      {watches.map((watch) => (
        <li key={watch.id}>
          <SessionCard watch={watch} asOf={asOf} />
        </li>
      ))}
    </ul>
  );
}

type SessionCardProps = Readonly<{ watch: Watch; asOf: number }>;

function SessionCard({ watch, asOf }: SessionCardProps): ReactNode {
  const id = useId();
  const title = itemTitle(watch);
  const person = watch.username || watch.media_user_id;
  return (
    <article className="session-card" aria-labelledby={id}>
      <Link
        to={watchPath(watch.id)}
        className="session-card-art"
        aria-hidden="true"
        tabIndex={-1}
      >
        <ItemImage
          mediaServerId={watch.media_server_id}
          itemId={posterItemId(watch)}
          title={watch.series_name === "" ? watch.item_name : watch.series_name}
          shape="poster"
        />
      </Link>
      <div className="session-card-body">
        <h3 id={id} className="session-card-user">
          <span className="avatar avatar-small" aria-hidden="true">
            {person.slice(0, 1).toUpperCase()}
          </span>
          <Link to={userStatsPath(watch.media_server_id, watch.media_user_id)}>
            {person}
          </Link>
        </h3>
        <p className="session-card-title">
          <Link to={watchPath(watch.id)}>{title}</Link>
        </p>
        <Progress watch={watch} asOf={asOf} />
        <p className="session-card-meta">
          {whereLabel(watch)} · {watch.media_server_name} ·{" "}
          {deliveryLabel(watch)}
        </p>
        <StreamDetailsList watch={watch} />
        <SessionControls watch={watch} />
        <Link to={watchPath(watch.id)} className="session-card-link">
          Details
          <span className="visually-hidden">
            {" "}
            of {title} by {person}
          </span>
        </Link>
      </div>
    </article>
  );
}

// Closed until asked for, so a page of streams stays calm.
function StreamDetailsList({ watch }: Readonly<{ watch: Watch }>): ReactNode {
  return (
    <details className="session-card-more">
      <summary>Stream</summary>
      <dl className="facts">
        {streamFacts(watch).map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
    </details>
  );
}

// Every card carries a poster so every card is the same size: an episode
// shows its series' poster, which Jellyfin keeps as the series' primary
// image, and falls back to its own artwork without a series.
function posterItemId(watch: Watch): string {
  return watch.item_type === "Episode" && watch.series_id !== ""
    ? watch.series_id
    : watch.item_id;
}

// The position against the item's length when the server reported one;
// the bare position otherwise.
function Progress({ watch, asOf }: SessionCardProps): ReactNode {
  const position = formatPosition(watch.position_ms);
  const paused = watch.paused ? (
    <span className="badge badge-neutral">Paused</span>
  ) : (
    <span className="badge badge-success">Playing</span>
  );
  if (watch.runtime_ms === null || watch.runtime_ms <= 0) {
    return (
      <p className="session-card-position">
        <span>
          <time>{position}</time> {paused}
        </span>
      </p>
    );
  }
  const runtime = formatPosition(watch.runtime_ms);
  const clamped = Math.min(watch.position_ms, watch.runtime_ms);
  return (
    <p className="session-card-position">
      <progress
        max={watch.runtime_ms}
        value={clamped}
        aria-label={`Progress through ${itemTitle(watch)}`}
        aria-valuetext={`${position} of ${runtime}`}
      />
      <span>
        <time>{position}</time> of <time>{runtime}</time> {paused}{" "}
        <span>
          {percentWatched(watch)}%{endsAt(watch, asOf)}
        </span>
      </span>
    </p>
  );
}
