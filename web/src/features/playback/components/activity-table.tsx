import type { ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import {
  LoadFailed,
  Pager,
  RefreshFailed,
} from "../../requests/components/list-states.js";
import type { ActivityFilter } from "../api/playback-schemas.js";
import type { useActivity } from "../hooks/playback-queries.js";
import { WatchTable, type WatchSelection } from "./watch-table.js";

type ActivityQuery = ReturnType<typeof useActivity>;

// Every watch that matches the page's filter, newest first. The route owns
// the query and decides what a 401 or 403 means; this renders every other
// state.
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
        <WatchTable
          label="Activity table"
          caption="Watches matching the filters, newest first"
          watches={items}
          filter={filter}
          selection={selection}
        />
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
