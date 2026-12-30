import { useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import type { StatsParams } from "../features/playback/api/stats-schemas.js";
import { PeopleTable } from "../features/playback/components/people-table.js";
import {
  browserTimeZone,
  StatsControls,
} from "../features/playback/components/stats-controls.js";
import {
  DEFAULT_WINDOW,
  windowParams,
} from "../features/playback/components/stats-window.js";
import { useStatsUsers } from "../features/playback/hooks/stats-queries.js";
import {
  LoadFailed,
  SignInNotConfirmed,
} from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// Everyone who watched something, in one sortable table.
export default function StatisticsPeopleRoute(): ReactNode {
  usePageTitle(pageTitle("Everyone's statistics"));
  const session = useSession();
  const accountId = session.data?.account.id;
  if (accountId === undefined) {
    return null;
  }
  return (
    <PeoplePage
      key={accountId}
      accountId={accountId}
      manage={hasPermission(
        session.data?.permissions ?? [],
        permissions.usersManage,
      )}
    />
  );
}

function PeoplePage({
  accountId,
  manage,
}: Readonly<{ accountId: string; manage: boolean }>): ReactNode {
  const [window, setWindow] = useState(DEFAULT_WINDOW);
  const timeZone = useMemo(() => browserTimeZone(), []);
  const params: StatsParams = useMemo(
    () => ({ ...windowParams(window), timeZone }),
    [window, timeZone],
  );
  const people = useStatsUsers(accountId, params);
  const denial = accessDenial(people.error);
  useSessionRecheck(denial !== undefined, people.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <p>
        <Link to="/admin/statistics">Back to statistics</Link>
      </p>
      <h1>Everyone's statistics</h1>
      <p className="page-intro">
        What each person watched in this window.
        {manage ? (
          <>
            {" "}
            <Link to="/admin/people">Manage people</Link> to change what they
            can do.
          </>
        ) : null}
      </p>
      <StatsControls
        window={window}
        onWindowChange={setWindow}
        servers={[]}
        serverId={undefined}
        onServerChange={() => undefined}
        libraries={[]}
        library={undefined}
        onLibraryChange={() => undefined}
        timeZone={timeZone}
      />
      {denial === "unauthenticated" ? (
        <SignInNotConfirmed noun="people" onRetry={people.refetch} />
      ) : people.status === "pending" ? (
        <AsyncStatus>Loading people…</AsyncStatus>
      ) : people.status === "error" ? (
        <LoadFailed noun="people" onRetry={people.refetch} />
      ) : (
        <PeopleTable people={people.data.items} manage={manage} />
      )}
    </>
  );
}
