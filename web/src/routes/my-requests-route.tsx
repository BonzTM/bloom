import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { SignInNotConfirmed } from "../features/requests/components/list-states.js";
import { MyRequests } from "../features/requests/components/my-requests.js";
import {
  RequestFilters,
  toRequestsFilter,
  type FilterChoice,
} from "../features/requests/components/request-filters.js";
import {
  useCloseRequest,
  useRequests,
} from "../features/requests/hooks/requests-queries.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// Everything the signed-in account has asked for, with its state, its
// download, and a way to take a pending request back.
export default function MyRequestsRoute(): ReactNode {
  usePageTitle(pageTitle("My requests"));
  const session = useSession();
  const accountId = session.data?.account.id;
  if (accountId === undefined) {
    return null;
  }
  return (
    <MyRequestsPage
      key={accountId}
      accountId={accountId}
      canRequest={hasPermission(
        session.data?.permissions ?? [],
        permissions.requestsCreate,
      )}
    />
  );
}

function MyRequestsPage({
  accountId,
  canRequest,
}: Readonly<{ accountId: string; canRequest: boolean }>): ReactNode {
  const [filter, setFilter] = useState<FilterChoice>({
    status: "all",
    kind: "all",
    requesterId: accountId,
    sort: "newest",
  });
  const query = useRequests(accountId, toRequestsFilter(filter));
  const close = useCloseRequest(accountId);
  const denial = accessDenial(query.error) ?? accessDenial(close.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(query.errorUpdatedAt, close.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <div className="section-head">
        <h1>My requests</h1>
        {canRequest ? <Link to="/search">Search for a title</Link> : null}
      </div>
      <RequestFilters value={filter} onChange={setFilter} />
      {denial === "unauthenticated" ? (
        <SignInNotConfirmed noun="requests" onRetry={query.refetch} />
      ) : (
        <MyRequests
          query={query}
          close={close}
          accountId={accountId}
          linkTitles={canRequest}
          oldestFirst={filter.sort === "oldest"}
          filtered={filter.status !== "all" || filter.kind !== "all"}
        />
      )}
    </>
  );
}
