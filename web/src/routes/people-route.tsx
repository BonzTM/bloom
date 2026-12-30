import { useId, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import type { PeopleServer } from "../features/people/api/people-schemas.js";
import { describeServerFailure } from "../features/people/components/people-format.js";
import {
  PeopleTable,
  type PersonRow,
} from "../features/people/components/people-table.js";
import {
  useEveryonesQueries,
  usePeopleServers,
} from "../features/people/hooks/people-queries.js";
import { EVERYONE_PATH } from "../features/playback/components/stats-panels.js";
import {
  LoadFailed,
  RetryButton,
} from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// Everyone on every media server, with a search and a server filter that a
// link may preset.
export default function PeopleRoute(): ReactNode {
  usePageTitle(pageTitle("People"));
  const session = useSession();
  if (session.data == null) {
    return null;
  }
  const viewerId = session.data.account.id;
  return (
    <PeoplePage
      key={viewerId}
      viewerId={viewerId}
      showStats={hasPermission(
        session.data.permissions,
        permissions.statsReadAll,
      )}
    />
  );
}

type PeoplePageProps = Readonly<{ viewerId: string; showStats: boolean }>;

function PeoplePage({ viewerId, showStats }: PeoplePageProps): ReactNode {
  const servers = usePeopleServers(viewerId);
  const denial = accessDenial(servers.error);
  useSessionRecheck(denial !== undefined, servers.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <h1>People</h1>
      <p className="page-intro">
        Everyone with a user on your media servers, what they can watch, and
        when they were last there.
        {showStats ? (
          <>
            {" "}
            What they watched is under{" "}
            <Link to={EVERYONE_PATH}>Everyone's statistics</Link>.
          </>
        ) : null}
      </p>
      {servers.status === "pending" ? (
        <AsyncStatus>Loading media servers…</AsyncStatus>
      ) : servers.data === undefined ? (
        <LoadFailed noun="media servers" onRetry={servers.refetch} />
      ) : servers.data.length === 0 ? (
        <p>
          No media server is registered yet.{" "}
          <Link to="/admin/media-servers">Register one first.</Link>
        </p>
      ) : (
        <Everyone
          viewerId={viewerId}
          servers={servers.data}
          showStats={showStats}
        />
      )}
    </>
  );
}

function Everyone({
  viewerId,
  servers,
  showStats,
}: PeoplePageProps &
  Readonly<{ servers: readonly PeopleServer[] }>): ReactNode {
  const [params] = useSearchParams();
  // The filters start from the URL but do not write to it: every navigation
  // moves focus to the page, which would take it from the box mid-word.
  const [search, setSearch] = useState(() => params.get("q") ?? "");
  const [serverId, setServerId] = useState(() => params.get("server") ?? "");
  const known = servers.some((server) => server.id === serverId);
  const shown = known
    ? servers.filter((server) => server.id === serverId)
    : servers;
  const queries = useEveryonesQueries(viewerId, shown);
  const denied = queries.find((query) => accessDenial(query.error));
  useSessionRecheck(denied !== undefined, denied?.errorUpdatedAt ?? 0);
  const rows = matchingRows(
    shown.flatMap((server, index) =>
      (queries[index]?.data?.items ?? []).map((person) => ({ server, person })),
    ),
    search,
  );
  const loading = queries.some((query) => query.isPending);
  const answered = queries.some((query) => query.data !== undefined);

  return (
    <>
      <Filters
        search={search}
        serverId={known ? serverId : ""}
        servers={servers}
        onSearch={setSearch}
        onServer={setServerId}
      />
      {shown.map((server, index) => {
        const query = queries[index];
        return query === undefined ? null : (
          <ServerNotice key={server.id} server={server} query={query} />
        );
      })}
      {rows.length > 0 ? (
        <PeopleTable
          rows={rows}
          showServer={servers.length > 1}
          showStats={showStats}
        />
      ) : null}
      {loading ? (
        <AsyncStatus>Loading people…</AsyncStatus>
      ) : rows.length === 0 && answered ? (
        <p>
          {search.trim() === ""
            ? "No one has a user here yet."
            : `No one matches "${search.trim()}".`}
        </p>
      ) : null}
    </>
  );
}

const collator = new Intl.Collator(undefined, { sensitivity: "base" });

function matchingRows(
  rows: readonly PersonRow[],
  search: string,
): readonly PersonRow[] {
  const wanted = search.trim().toLocaleLowerCase();
  return rows
    .filter(
      ({ person }) =>
        person.name.toLocaleLowerCase().includes(wanted) ||
        person.account?.username.toLocaleLowerCase().includes(wanted) === true,
    )
    .sort((a, b) => collator.compare(a.person.name, b.person.name));
}

type ServerNoticeProps = Readonly<{
  server: PeopleServer;
  query: ReturnType<typeof useEveryonesQueries>[number];
}>;

// A server that failed says so in place; the others keep their people.
function ServerNotice({ server, query }: ServerNoticeProps): ReactNode {
  if (query.isError) {
    return (
      <div className="stale-warning">
        <AsyncStatus kind="alert">
          {describeServerFailure(server.name, query.error)}
        </AsyncStatus>
        <RetryButton retrying={query.isFetching} onRetry={query.refetch} />
      </div>
    );
  }
  const skipped = query.data?.skipped ?? 0;
  if (skipped === 0) {
    return null;
  }
  return (
    <p>
      {skipped === 1
        ? `1 user on ${server.name} could not be read and is not shown.`
        : `${String(skipped)} users on ${server.name} could not be read and are not shown.`}
    </p>
  );
}

type FiltersProps = Readonly<{
  search: string;
  serverId: string;
  servers: readonly PeopleServer[];
  onSearch: (value: string) => void;
  onServer: (value: string) => void;
}>;

function Filters({
  search,
  serverId,
  servers,
  onSearch,
  onServer,
}: FiltersProps): ReactNode {
  const id = useId();
  return (
    <form
      role="search"
      aria-label="Search people"
      className="people-filters"
      onSubmit={(event) => {
        event.preventDefault();
      }}
    >
      <div>
        <label htmlFor={`${id}-q`}>Name</label>
        <input
          id={`${id}-q`}
          type="search"
          value={search}
          autoComplete="off"
          onChange={(event) => {
            onSearch(event.currentTarget.value);
          }}
        />
      </div>
      {servers.length > 1 ? (
        <div>
          <label htmlFor={`${id}-server`}>Server</label>
          <select
            id={`${id}-server`}
            value={serverId}
            onChange={(event) => {
              onServer(event.currentTarget.value);
            }}
          >
            <option value="">All servers</option>
            {servers.map((server) => (
              <option key={server.id} value={server.id}>
                {server.name}
              </option>
            ))}
          </select>
        </div>
      ) : null}
    </form>
  );
}
