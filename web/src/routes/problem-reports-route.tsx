import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import { PageHead } from "../components/create-flow.js";
import { When } from "../components/when.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import type { ProblemReport } from "../features/reports/api/reports-schemas.js";
import {
  PROBLEM_LABELS,
  subjectLabel,
} from "../features/reports/components/report-format.js";
import { useReports } from "../features/reports/hooks/reports-queries.js";
import { LoadFailed } from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// Every report for the people who handle them, and the own ones for anyone else.
export default function ProblemReportsRoute(): ReactNode {
  usePageTitle(pageTitle("Problem reports"));
  const session = useSession().data;
  return session == null ? null : (
    <ReportsPage
      key={session.account.id}
      accountId={session.account.id}
      handles={hasPermission(session.permissions, permissions.reportsManage)}
    />
  );
}

function ReportsPage({
  accountId,
  handles,
}: Readonly<{ accountId: string; handles: boolean }>): ReactNode {
  const [state, setState] = useState<"open" | "all">("open");
  const query = useReports({ accountId, handles }, state);
  const denial = accessDenial(query.error);
  useSessionRecheck(denial !== undefined, query.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  const items = query.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <>
      <PageHead
        title="Problem reports"
        intro={
          handles
            ? "What people reported about titles in the library."
            : "What you reported. Open the page of a title to report a problem."
        }
      />
      <label className="choice">
        <input
          type="checkbox"
          checked={state === "all"}
          onChange={(event) => {
            setState(event.target.checked ? "all" : "open");
          }}
        />
        Show resolved reports
      </label>
      {query.status === "pending" ? (
        <AsyncStatus>Loading the reports…</AsyncStatus>
      ) : query.data === undefined ? (
        <LoadFailed noun="reports" onRetry={query.refetch} />
      ) : items.length === 0 ? (
        <p>{state === "open" ? "No open reports." : "No reports."}</p>
      ) : (
        <ReportTable items={items} handles={handles} />
      )}
      {query.hasNextPage ? (
        <button
          type="button"
          disabled={query.isFetchingNextPage}
          onClick={() => {
            void query.fetchNextPage();
          }}
        >
          Show more
        </button>
      ) : null}
    </>
  );
}

function ReportTable({
  items,
  handles,
}: Readonly<{
  items: readonly ProblemReport[];
  handles: boolean;
}>): ReactNode {
  return (
    <div
      className="table-scroll"
      role="region"
      aria-label="Problem reports"
      tabIndex={0}
    >
      <table>
        <caption className="visually-hidden">Problem reports</caption>
        <thead>
          <tr>
            <th scope="col">Title</th>
            <th scope="col">Problem</th>
            {handles ? <th scope="col">Reported by</th> : null}
            <th scope="col">Reported</th>
            <th scope="col">State</th>
          </tr>
        </thead>
        <tbody>
          {items.map((item) => (
            <tr key={item.id}>
              <th scope="row">
                <Link to={`/problem-reports/${item.id}`}>
                  {subjectLabel(item)}
                </Link>
              </th>
              <td>{PROBLEM_LABELS[item.problem]}</td>
              {handles ? <td>{item.reporter_username}</td> : null}
              <td>
                <When at={item.created_at} />
              </td>
              <td>{item.resolved_at === undefined ? "Open" : "Resolved"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
