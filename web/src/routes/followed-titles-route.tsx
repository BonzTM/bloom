import { useEffect, useRef, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { FollowedList } from "../features/notifications/components/followed-list.js";
import {
  useChangeFollow,
  useFollowedTitles,
} from "../features/notifications/hooks/followed-queries.js";
import {
  ActionFailed,
  LoadFailed,
  Pager,
  RefreshFailed,
  SignInNotConfirmed,
} from "../features/requests/components/list-states.js";
import { accessDenial, ApiError } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// What the signed-in account wants to hear about, with the state of each
// title and a way to ask for it or to stop following.
export default function FollowedTitlesRoute(): ReactNode {
  usePageTitle(pageTitle("Followed titles"));
  const session = useSession();
  const accountId = session.data?.account.id;
  if (accountId === undefined) {
    return null;
  }
  return (
    <FollowedTitlesPage
      key={accountId}
      accountId={accountId}
      canRequest={hasPermission(
        session.data?.permissions ?? [],
        permissions.requestsCreate,
      )}
    />
  );
}

type PageProps = Readonly<{ accountId: string; canRequest: boolean }>;

function FollowedTitlesPage({ accountId, canRequest }: PageProps): ReactNode {
  const query = useFollowedTitles(accountId);
  const change = useChangeFollow(accountId);
  const denial = accessDenial(query.error) ?? accessDenial(change.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(query.errorUpdatedAt, change.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <div className="section-head">
        <h1>Followed titles</h1>
        {canRequest ? <Link to="/search">Search for a title</Link> : null}
      </div>
      <p>You get a message when one of these titles becomes available.</p>
      {denial === "unauthenticated" ? (
        <SignInNotConfirmed noun="followed titles" onRetry={query.refetch} />
      ) : (
        <FollowedTitles query={query} change={change} canRequest={canRequest} />
      )}
    </>
  );
}

function FollowedTitles({
  query,
  change,
  canRequest,
}: Readonly<{
  query: ReturnType<typeof useFollowedTitles>;
  change: ReturnType<typeof useChangeFollow>;
  canRequest: boolean;
}>): ReactNode {
  if (query.status === "pending") {
    return <AsyncStatus>Loading followed titles…</AsyncStatus>;
  }
  if (query.data === undefined) {
    return <LoadFailed noun="followed titles" onRetry={query.refetch} />;
  }
  const items = query.data.pages.flatMap((page) => page.items);
  return (
    <>
      {query.isError && !query.isFetchNextPageError ? (
        <RefreshFailed
          noun="followed titles"
          retrying={query.isRefetching}
          onRetry={query.refetch}
        />
      ) : null}
      <ChangeResult change={change} />
      {items.length === 0 ? (
        <p>
          You do not follow any title. Use “Notify me when available” on the
          page of a title.
        </p>
      ) : (
        <FollowedList
          items={items}
          canRequest={canRequest}
          busy={change.isPending}
          onChange={(input) => {
            change.mutate(input);
          }}
        />
      )}
      <Pager
        noun="followed titles"
        hasMore={query.hasNextPage}
        loading={query.isFetchingNextPage}
        failed={query.isFetchNextPageError}
        refreshing={change.isPending || query.isRefetching}
        onMore={query.fetchNextPage}
      />
    </>
  );
}

// What the last change did. The control that made it is gone with its card,
// so the sentence takes the focus.
function ChangeResult({
  change,
}: Readonly<{ change: ReturnType<typeof useChangeFollow> }>): ReactNode {
  const ref = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (change.isSuccess) {
      ref.current?.focus();
    }
  }, [change.isSuccess, change.submittedAt]);
  if (change.isError) {
    return <ActionFailed summary={describeChangeError(change.error)} />;
  }
  if (!change.isSuccess) {
    return null;
  }
  return (
    <p role="status" tabIndex={-1} ref={ref}>
      {"keep" in change.variables
        ? `You follow ${change.variables.title}.`
        : `You no longer follow ${change.variables.title}.`}
    </p>
  );
}

function describeChangeError(error: unknown): string {
  if (
    error instanceof ApiError &&
    error.code === "title_subscription_limit_exceeded"
  ) {
    return "You already follow 500 titles. Stop following one first.";
  }
  if (error instanceof ApiError && error.status === 404) {
    return "You no longer follow this title. The list is up to date now.";
  }
  return "That could not be saved. Please try again.";
}
