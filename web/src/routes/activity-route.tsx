import { useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { DeleteSelected } from "../features/playback/components/delete-watches.js";
import { activityCsvPath } from "../features/playback/api/playback-api.js";
import type { StatsParams } from "../features/playback/api/stats-schemas.js";
import { filterOptions } from "../features/playback/components/activity-filter-options.js";
import {
  readFilter,
  writeFilter,
} from "../features/playback/components/activity-filter-url.js";
import { ActivityFilters } from "../features/playback/components/activity-filters.js";
import { ActivityTable } from "../features/playback/components/activity-table.js";
import { browserTimeZone } from "../features/playback/components/stats-controls.js";
import { userStatsPath } from "../features/playback/components/stats-panels.js";
import { useActivity } from "../features/playback/hooks/playback-queries.js";
import {
  useStatsLibraries,
  useStatsUsers,
} from "../features/playback/hooks/stats-queries.js";
import { SignInNotConfirmed } from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// The people and libraries offered as filters are those with a watch in the
// last year; a link from an older row still works.
const OPTIONS_WINDOW: StatsParams = { days: 365, timeZone: browserTimeZone() };

// Every watch across servers and people, filtered. The filter lives in the
// URL so a view can be shared and the back button returns to it.
export default function ActivityRoute(): ReactNode {
  usePageTitle(pageTitle("Activity"));
  const session = useSession();
  const accountId = session.data?.account.id;
  if (accountId === undefined) {
    return null;
  }
  return (
    <ActivityPage
      key={accountId}
      accountId={accountId}
      canDelete={
        session.data !== undefined &&
        session.data !== null &&
        hasPermission(session.data.permissions, permissions.adminSettings)
      }
    />
  );
}

function ActivityPage({
  accountId,
  canDelete,
}: Readonly<{ accountId: string; canDelete: boolean }>): ReactNode {
  const [params, setParams] = useSearchParams();
  const filter = readFilter(params);
  const activity = useActivity(accountId, filter);
  const [marked, setMarked] = useState<ReadonlySet<string>>(new Set());
  // Only rows still in view count, so a changed filter never deletes a row
  // that cannot be seen.
  const selected = (activity.data?.pages ?? [])
    .flatMap((page) => page.items)
    .filter((watch) => marked.has(watch.id))
    .map((watch) => watch.id);
  function toggleMarked(watchId: string): void {
    setMarked((now) => {
      const next = new Set(now);
      if (!next.delete(watchId)) {
        next.add(watchId);
      }
      return next;
    });
  }
  const users = useStatsUsers(accountId, OPTIONS_WINDOW);
  const libraries = useStatsLibraries(accountId, OPTIONS_WINDOW);
  const options = filterOptions(
    (activity.data?.pages ?? []).flatMap((page) => page.items),
    users.data?.items ?? [],
    libraries.data?.items ?? [],
    filter,
  );
  const denial = accessDenial(activity.error);
  useSessionRecheck(denial !== undefined, activity.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <h1>Activity</h1>
      <p className="page-intro">
        Every watch Bloom has recorded, across servers and people, newest first.
        Press a person, library, client, or transcode reason to see only that.
      </p>
      <section aria-labelledby="activity-heading" className="card">
        <div className="section-head">
          <h2 id="activity-heading">Watches</h2>
          <a href={activityCsvPath(filter)} download>
            Download as CSV
          </a>
        </div>
        <ActivityFilters
          filter={filter}
          options={options}
          onChange={(next) => {
            setParams(writeFilter(next));
          }}
        />
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed noun="activity" onRetry={activity.refetch} />
        ) : (
          <>
            {filter.mediaServerId === undefined ||
            filter.mediaUserId === undefined ? null : (
              <p className="section-intro">
                <Link
                  to={userStatsPath(filter.mediaServerId, filter.mediaUserId)}
                >
                  See this person's statistics
                </Link>
              </p>
            )}
            {canDelete ? (
              <DeleteSelected
                watchIds={selected}
                onDeleted={() => {
                  setMarked(new Set());
                }}
              />
            ) : null}
            <ActivityTable
              query={activity}
              filter={filter}
              selection={
                canDelete ? { ids: marked, toggle: toggleMarked } : undefined
              }
            />
          </>
        )}
      </section>
    </>
  );
}
