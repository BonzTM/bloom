import type { ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { EmptyState } from "../../../components/create-flow.js";
import { formatExact } from "../../../lib/when.js";
import type { Alert } from "../api/system-schemas.js";
import type { useAlerts } from "../hooks/system-queries.js";
import { describeCheck } from "../../indexers/components/indexer-errors.js";
import { backupFailureText } from "./backup-schedule.js";
import { failureText } from "./connection-status.js";

export function OpenAlerts({
  query,
}: Readonly<{ query: ReturnType<typeof useAlerts> }>): ReactNode {
  const { data } = query;
  if (data === undefined && !query.isError) {
    return <AsyncStatus>Loading alerts…</AsyncStatus>;
  }
  return (
    <>
      {query.isError ? (
        <div className="stale-warning">
          <AsyncStatus kind="alert">
            {data === undefined
              ? "The alerts could not be loaded."
              : `The alerts could not be refreshed. What is shown is from ${formatExact(new Date(query.dataUpdatedAt))}.`}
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
      {data === undefined ? null : data.items.length === 0 ? (
        <EmptyState>No alert is open.</EmptyState>
      ) : (
        <AlertsTable alerts={data.items} />
      )}
    </>
  );
}

const stuckSends: ReadonlyMap<string, string> = new Map([
  ["refused", "The client refused the last 3 releases."],
  [
    "takes_nothing",
    "The client works and takes nothing, because of a setting there. The download names it.",
  ],
  [
    "uncertain",
    "Bloom does not know whether the client took a release. Send it again, or give it up.",
  ],
]);

function stuckSendsText(reason: string): string {
  return (
    stuckSends.get(reason) ?? "Downloads do not get through to the client."
  );
}

function lastFailure({ kind, reason }: Alert): string {
  if (kind === "no_indexer_answers") {
    return "No indexer that is on works. Settings → Indexers has the reason of each one.";
  }
  if (kind === "backup_fails") {
    return backupFailureText(reason);
  }
  if (kind === "sends_stuck") {
    return stuckSendsText(reason);
  }
  return kind === "indexer_fails"
    ? describeCheck({ reason })
    : failureText(reason);
}

function AlertsTable({
  alerts,
}: Readonly<{ alerts: readonly Alert[] }>): ReactNode {
  return (
    <div
      className="table-scroll"
      role="region"
      aria-label="Alerts table"
      tabIndex={0}
    >
      <table>
        <caption>Open alerts, newest first</caption>
        <thead>
          <tr>
            <th scope="col">What</th>
            <th scope="col">State</th>
            <th scope="col">Since</th>
            <th scope="col">Last failure</th>
          </tr>
        </thead>
        <tbody>
          {alerts.map((alert) => (
            <tr key={alert.id}>
              <th scope="row">{alert.name}</th>
              <td>
                {alert.quiet ? (
                  <span className="badge badge-warning">Works again</span>
                ) : (
                  <span className="badge badge-danger">Does not work</span>
                )}
              </td>
              <td>
                <time dateTime={alert.since}>{formatExact(alert.since)}</time>
              </td>
              <td>{lastFailure(alert)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
