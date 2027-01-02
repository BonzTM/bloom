import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../../../components/async-status.js";
import { formatExact } from "../../../lib/when.js";
import type { Connection, Connections } from "../api/system-schemas.js";
import { useConnections } from "../hooks/system-queries.js";

// What Bloom knows about a failure is only its code, so the text says what to
// look at. A code from a newer server gets the general sentence.
const FAILURES: Readonly<Record<string, string>> = {
  unreachable:
    "It does not answer. Check that it runs and that Bloom can reach its address.",
  unauthorized: "It rejects the stored API key.",
  not_found:
    "The address answers, but without the expected API. Check the address and its base path.",
  malformed:
    "The address answers, but not like this kind of service. A login page or a proxy can be in the way.",
  misconfigured:
    "It answers, but a setting does not fit. Check its version, and the category and the key that Bloom has for it.",
};

export function failureText(failure: string | undefined): string {
  return FAILURES[failure ?? ""] ?? "Its last checks failed.";
}

// What a page that shows connections says about all of them: whether the state
// is an old one, and for a screen reader what changed while the page is open.
export function ConnectionsNotice({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const query = useConnections(accountId);
  const change = useChange(query.data);
  // Without the permission or the session there is no data. The page around it
  // says what that means.
  const outdated = query.data !== undefined && query.isError;
  return (
    <>
      <p role="status" className="visually-hidden">
        {change}
      </p>
      {outdated ? (
        <div className="stale-warning">
          <AsyncStatus kind="alert">
            The state of the connections could not be refreshed. What is shown
            is from {formatExact(new Date(query.dataUpdatedAt))}.
          </AsyncStatus>
          <button
            type="button"
            disabled={query.isFetching}
            onClick={() => {
              void query.refetch();
            }}
          >
            {query.isFetching ? "Retrying…" : "Retry"}
          </button>
        </div>
      ) : null}
    </>
  );
}

// The last change between two answers. The same text stays until the next one,
// so a refresh without a change is not read out. It goes away with the data.
function useChange(data: Connections | undefined): string {
  const [seen, setSeen] = useState(data);
  const [change, setChange] = useState("");
  if (data !== seen) {
    setSeen(data);
    const next = describeChange(seen, data);
    if (next !== "" || data === undefined) {
      setChange(next);
    }
  }
  return change;
}

function describeChange(
  before: Connections | undefined,
  now: Connections | undefined,
): string {
  const earlier = new Map(
    before?.items.map((item) => [item.id, item.status] as const),
  );
  return (now?.items ?? [])
    .flatMap(({ id, name, status }) => {
      const was = earlier.get(id);
      if (was === undefined || was === status) {
        return [];
      }
      if (status === "failed") {
        return [`${name} does not work.`];
      }
      return was === "failed" && status === "ok"
        ? [`${name} works again.`]
        : [];
    })
    .join(" ");
}

// The state of one connection, for its row in a settings table.
export function ConnectionStatus({
  accountId,
  id,
}: Readonly<{ accountId: string; id: string }>): ReactNode {
  const query = useConnections(accountId);
  const known = query.data?.items;
  if (known === undefined) {
    return (
      <span className="row-detail">
        {query.isError ? "State could not be loaded" : "Loading state…"}
      </span>
    );
  }
  const connection = known.find((item) => item.id === id);
  // A connection that was just added is not in the last answer yet.
  if (connection === undefined || connection.status === "unchecked") {
    return <span className="badge badge-neutral">Not checked</span>;
  }
  if (connection.status === "ok") {
    return <span className="badge badge-success">Works</span>;
  }
  return (
    <div className="connection-failure">
      <span className="badge badge-danger">Does not work</span>
      <FailureDetail connection={connection} />
    </div>
  );
}

// The exact time: an administrator compares it with other logs, and the clock
// for "3 min ago" can lag behind a failure that has just begun.
function FailureDetail({
  connection,
}: Readonly<{ connection: Connection }>): ReactNode {
  return (
    <>
      {connection.failed_since === undefined ? null : (
        <span className="row-detail">
          Since{" "}
          <time dateTime={connection.failed_since}>
            {formatExact(connection.failed_since)}
          </time>
        </span>
      )}
      <span className="row-detail">{failureText(connection.failure)}</span>
    </>
  );
}

// A kind without a page here is only named.
const PAGES: Readonly<Partial<Record<string, string>>> = {
  download_client: "/admin/download-clients",
  download_manager: "/admin/download-managers",
  media_server: "/admin/media-servers",
  indexer_helper: "/admin/indexers",
};

function ConnectionName({
  connection,
}: Readonly<{ connection: Connection }>): ReactNode {
  const page = PAGES[connection.kind];
  return page === undefined ? (
    <span>{connection.name}</span>
  ) : (
    <Link to={page}>{connection.name}</Link>
  );
}

// The connections that fail, for the home page. It is not there while all of
// them work. The settings pages say when the state itself could not be loaded.
export function FailedConnections({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const query = useConnections(accountId);
  const failed =
    query.data?.items.filter((item) => item.status === "failed") ?? [];
  if (failed.length === 0) {
    return null;
  }
  return (
    <section
      aria-labelledby="failed-connections-heading"
      className="card panel failed-connections"
    >
      <h2 id="failed-connections-heading">Connections that do not work</h2>
      <ul>
        {failed.map((connection) => (
          <li key={connection.id}>
            <ConnectionName connection={connection} />
            <FailureDetail connection={connection} />
          </li>
        ))}
      </ul>
    </section>
  );
}
