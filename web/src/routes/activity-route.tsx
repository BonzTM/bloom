import type { ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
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
  return <ActivityPage key={accountId} accountId={accountId} />;
}

function ActivityPage({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const [params, setParams] = useSearchParams();
  const filter = readFilter(params);
  const activity = useActivity(accountId, filter);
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
        <h2 id="activity-heading">Watches</h2>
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
            <ActivityTable query={activity} filter={filter} />
          </>
        )}
      </section>
    </>
  );
}
