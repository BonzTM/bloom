import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { PageHead } from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { OpenAlerts } from "../features/system/components/open-alerts.js";
import { useAlerts } from "../features/system/hooks/system-queries.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function AlertsRoute(): ReactNode {
  usePageTitle(pageTitle("Alerts"));
  const accountId = useSession().data?.account.id;
  if (accountId === undefined) {
    return null;
  }
  return <AlertsPage key={accountId} accountId={accountId} />;
}

function AlertsPage({ accountId }: Readonly<{ accountId: string }>): ReactNode {
  const query = useAlerts(accountId);
  const denial = accessDenial(query.error);
  useSessionRecheck(denial !== undefined, query.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <PageHead
        title="Alerts"
        intro={
          <>
            Media servers, download managers, download clients, and indexers
            that have failed for some time, downloads that are stuck at a
            client, and the daily backup. An alert ends after 15 minutes without
            the failure. A{" "}
            <Link to="/admin/notifications">notification channel</Link> can get
            a message about both.
          </>
        }
      />
      <OpenAlerts query={query} />
    </>
  );
}
