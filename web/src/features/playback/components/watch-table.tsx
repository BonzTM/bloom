import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { When } from "../../../components/when.js";
import { formatExact } from "../../../lib/when.js";
import type { ActivityFilter, Watch } from "../api/playback-schemas.js";
import { activityHref } from "./activity-filter-url.js";
import { transcodeReasonText } from "./transcode-reasons.js";
import {
  formatActiveTime,
  itemTitle,
  itemTitleParts,
  playMethodLabel,
  watchPath,
} from "./watch-format.js";

// The rows marked for an action; given only to someone who may act on them.
export type WatchSelection = Readonly<{
  ids: ReadonlySet<string>;
  toggle: (watchId: string) => void;
}>;

type WatchTableProps = Readonly<{
  // Names the scroll region and the table for a screen reader.
  label: string;
  caption: string;
  watches: readonly Watch[];
  // The filter in force: a person, library, client, or reason narrows it
  // further.
  filter: ActivityFilter;
  selection?: WatchSelection | undefined;
}>;

// Watches, two lines a row at most: what belongs together shares a cell, and
// everything else is one press away on the watch's own page, which the title
// opens.
export function WatchTable({
  label,
  caption,
  watches,
  filter,
  selection,
}: WatchTableProps): ReactNode {
  return (
    <div className="table-scroll" role="region" aria-label={label} tabIndex={0}>
      <table className="watch-table">
        <caption>{caption}</caption>
        <thead>
          <tr>
            {selection === undefined ? null : (
              <th scope="col" className="watch-table-select">
                <span className="visually-hidden">Select</span>
              </th>
            )}
            <th scope="col" className="watch-table-person">
              Person
            </th>
            <th scope="col" className="watch-table-title">
              Title
            </th>
            <th scope="col">Library</th>
            <th scope="col">Device</th>
            <th scope="col" className="watch-table-delivery">
              Delivery
            </th>
            <th scope="col" className="watch-table-short">
              Watched
            </th>
            <th scope="col" className="watch-table-short">
              Started
            </th>
          </tr>
        </thead>
        <tbody>
          {watches.map((watch) => (
            <WatchRow
              key={watch.id}
              watch={watch}
              filter={filter}
              selection={selection}
            />
          ))}
        </tbody>
      </table>
    </div>
  );
}

type RowProps = Readonly<{
  watch: Watch;
  filter: ActivityFilter;
  selection: WatchSelection | undefined;
}>;

function WatchRow({ watch, filter, selection }: RowProps): ReactNode {
  const person = watch.username || watch.media_user_id;
  return (
    <tr>
      {selection === undefined ? null : (
        <td className="watch-table-select">
          <input
            type="checkbox"
            aria-label={`Select ${itemTitle(watch)} by ${person}, ${formatExact(watch.started_at)}`}
            checked={selection.ids.has(watch.id)}
            onChange={() => {
              selection.toggle(watch.id);
            }}
          />
        </td>
      )}
      <th scope="row">
        <Link
          to={activityHref({
            ...filter,
            mediaServerId: watch.media_server_id,
            mediaUserId: watch.media_user_id,
          })}
        >
          {person}
        </Link>
      </th>
      <td className="watch-table-title">
        <TitleLink watch={watch} />
      </td>
      <td>
        <TwoLines
          first={<LibraryLink watch={watch} filter={filter} />}
          second={watch.media_server_name}
        />
      </td>
      <td>
        <TwoLines
          first={watch.device_name || watch.device_id}
          second={
            watch.client === "" ? null : (
              <Link to={activityHref({ ...filter, client: watch.client })}>
                {watch.client}
              </Link>
            )
          }
        />
      </td>
      <td>
        <TwoLines
          first={playMethodLabel(watch.play_method)}
          second={reasonLinks(watch, filter)}
        />
      </td>
      <td className="watch-table-short">
        {formatActiveTime(watch.active_seconds)}
      </td>
      <td className="watch-table-short">
        <When at={watch.started_at} />
      </td>
    </tr>
  );
}

function TwoLines({
  first,
  second,
}: Readonly<{ first: ReactNode; second: ReactNode }>): ReactNode {
  return (
    <>
      <span className="cell-line">{first}</span>
      {second === null || second === "" ? null : (
        <>
          {" "}
          <span className="cell-line cell-line-second">{second}</span>
        </>
      )}
    </>
  );
}

function TitleLink({ watch }: Readonly<{ watch: Watch }>): ReactNode {
  const { first, second } = itemTitleParts(watch);
  return (
    <Link to={watchPath(watch.id)} title={itemTitle(watch)}>
      <TwoLines first={first} second={second} />
    </Link>
  );
}

type CellProps = Readonly<{ watch: Watch; filter: ActivityFilter }>;

function LibraryLink({ watch, filter }: CellProps): ReactNode {
  if (watch.library_id === "") {
    return watch.library_name || "Unknown library";
  }
  return (
    <Link
      to={activityHref({
        ...filter,
        mediaServerId: watch.media_server_id,
        libraryId: watch.library_id,
      })}
    >
      {watch.library_name || watch.library_id}
    </Link>
  );
}

// The first reason, and how many more the watch's page lists.
function reasonLinks(watch: Watch, filter: ActivityFilter): ReactNode {
  const [first, ...more] = watch.stream?.transcode_reasons ?? [];
  if (watch.play_method !== "transcode" || first === undefined) {
    return null;
  }
  return (
    <span className="cell-reason">
      <Link to={activityHref({ ...filter, transcodeReason: first })}>
        {transcodeReasonText(first)}
      </Link>
      {more.length === 0 ? null : (
        <span title={more.map(transcodeReasonText).join(", ")}>
          {` +${String(more.length)}`}
          <span className="visually-hidden">
            {more.length === 1 ? " more reason" : " more reasons"}
          </span>
        </span>
      )}
    </span>
  );
}
