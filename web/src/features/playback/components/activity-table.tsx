import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../../../components/async-status.js";
import {
  LoadFailed,
  Pager,
  RefreshFailed,
} from "../../requests/components/list-states.js";
import type { ActivityFilter, Watch } from "../api/playback-schemas.js";
import type { useActivity } from "../hooks/playback-queries.js";
import { itemPath } from "../../catalog/components/catalog-format.js";
import { sourceLabel } from "./activity-facts.js";
import { activityHref } from "./activity-filter-url.js";
import { transcodeReasonText } from "./transcode-reasons.js";
import {
  formatActiveTime,
  itemTitle,
  playMethodLabel,
  watchPath,
} from "./watch-format.js";

// The rows marked for an action; given only to someone who may act on them.
export type WatchSelection = Readonly<{
  ids: ReadonlySet<string>;
  toggle: (watchId: string) => void;
}>;

type ActivityQuery = ReturnType<typeof useActivity>;

// Every watch that matches the page's filter, newest first. The route owns
// the query and decides what a 401 or 403 means; this renders every other
// state. A person, library, client, or reason links to the same list narrowed
// to it, on top of the filter in force; each watch links to its details.
export function ActivityTable({
  query,
  filter,
  selection,
}: Readonly<{
  query: ActivityQuery;
  filter: ActivityFilter;
  selection?: WatchSelection | undefined;
}>): ReactNode {
  if (query.status === "pending") {
    return <AsyncStatus>Loading activity…</AsyncStatus>;
  }
  if (query.status === "error" && query.data === undefined) {
    return <LoadFailed noun="activity" onRetry={query.refetch} />;
  }
  const items = query.data.pages.flatMap((page) => page.items);
  const refreshFailed = query.isError && !query.isFetchNextPageError;
  return (
    <>
      {refreshFailed ? (
        <RefreshFailed
          noun="activity"
          retrying={query.isRefetching}
          onRetry={query.refetch}
        />
      ) : null}
      {items.length === 0 ? (
        <p role="status">Nothing matches these filters.</p>
      ) : (
        <Table watches={items} filter={filter} selection={selection} />
      )}
      <Pager
        noun="activity"
        hasMore={query.hasNextPage}
        loading={query.isFetchingNextPage}
        failed={query.isFetchNextPageError}
        onMore={query.fetchNextPage}
      />
    </>
  );
}

function Table({
  watches,
  filter,
  selection,
}: Readonly<{
  watches: readonly Watch[];
  filter: ActivityFilter;
  selection: WatchSelection | undefined;
}>): ReactNode {
  return (
    <div
      className="table-scroll"
      role="region"
      aria-label="Activity table"
      tabIndex={0}
    >
      <table className="activity-table">
        <caption>Watches matching the filters, newest first</caption>
        <thead>
          <tr>
            {selection === undefined ? null : (
              <th scope="col">
                <span className="visually-hidden">Select</span>
              </th>
            )}
            <th scope="col">Started</th>
            <th scope="col">Person</th>
            <th scope="col">Item</th>
            <th scope="col">Library</th>
            <th scope="col">Server</th>
            <th scope="col">Where</th>
            <th scope="col">Watched</th>
            <th scope="col">Method</th>
            <th scope="col">Source</th>
            <th scope="col">Details</th>
          </tr>
        </thead>
        <tbody>
          {watches.map((watch) => (
            <tr key={watch.id}>
              {selection === undefined ? null : (
                <td>
                  <input
                    type="checkbox"
                    aria-label={`Select ${itemTitle(watch)} by ${watch.username || watch.media_user_id}, ${watch.started_at.slice(0, 16).replace("T", " ")}`}
                    checked={selection.ids.has(watch.id)}
                    onChange={() => {
                      selection.toggle(watch.id);
                    }}
                  />
                </td>
              )}
              <td>
                <time dateTime={watch.started_at}>
                  {watch.started_at.slice(0, 16).replace("T", " ")}
                </time>
              </td>
              <th scope="row">
                <Link
                  to={activityHref({
                    ...filter,
                    mediaServerId: watch.media_server_id,
                    mediaUserId: watch.media_user_id,
                  })}
                >
                  {watch.username || watch.media_user_id}
                </Link>
              </th>
              <td>
                <Link to={itemPath(watch.media_server_id, watch.item_id)}>
                  {itemTitle(watch)}
                </Link>
              </td>
              <td>
                <LibraryLink watch={watch} filter={filter} />
              </td>
              <td>{watch.media_server_name}</td>
              <td>
                <WhereLinks watch={watch} filter={filter} />
              </td>
              <td>{formatActiveTime(watch.active_seconds)}</td>
              <td>
                {playMethodLabel(watch.play_method)}
                <ReasonLinks watch={watch} filter={filter} />
              </td>
              <td>{sourceLabel(watch.source)}</td>
              <td>
                <Link to={watchPath(watch.id)}>
                  Details
                  <span className="visually-hidden">
                    {" "}
                    of {itemTitle(watch)} by{" "}
                    {watch.username || watch.media_user_id}
                  </span>
                </Link>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

type CellProps = Readonly<{ watch: Watch; filter: ActivityFilter }>;

export function LibraryLink({ watch, filter }: CellProps): ReactNode {
  if (watch.library_id === "") {
    return watch.library_name;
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

export function WhereLinks({ watch, filter }: CellProps): ReactNode {
  const device = watch.device_name || watch.device_id;
  if (watch.client === "") {
    return device;
  }
  return (
    <>
      {device} (
      <Link to={activityHref({ ...filter, client: watch.client })}>
        {watch.client}
      </Link>
      )
    </>
  );
}

// Why a watch was transcoded, one link per reason under the method.
export function ReasonLinks({ watch, filter }: CellProps): ReactNode {
  const reasons = watch.stream?.transcode_reasons ?? [];
  if (watch.play_method !== "transcode" || reasons.length === 0) {
    return null;
  }
  return (
    <ul className="cell-reasons" aria-label="Transcode reasons">
      {reasons.map((reason) => (
        <li key={reason}>
          <Link to={activityHref({ ...filter, transcodeReason: reason })}>
            {transcodeReasonText(reason)}
          </Link>
        </li>
      ))}
    </ul>
  );
}
