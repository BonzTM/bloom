import type { ReactNode } from "react";
import { Link, useParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { PROVIDER_ID_PATTERN } from "../features/requests/api/metadata-schemas.js";
import type { MediaKind } from "../features/requests/api/requests-schemas.js";
import {
  LoadFailed,
  RefreshFailed,
  SignInNotConfirmed,
} from "../features/requests/components/list-states.js";
import { titleWithYear } from "../features/requests/components/request-format.js";
import { titlePath } from "../features/requests/components/title-grid.js";
import { TrailDownloads } from "../features/requests/components/trail-downloads.js";
import { TrailRequest } from "../features/requests/components/trail-steps.js";
import { useTitleTrail } from "../features/requests/hooks/browse-queries.js";
import { accessDenial, ApiError } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { NotFoundRoute } from "./not-found-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

const KINDS: Readonly<Record<string, MediaKind>> = {
  movies: "movie",
  series: "series",
};

// Where the requests for one title are, and where they stopped.
export default function TitleStepsRoute(): ReactNode {
  const { kind: segment = "", id = "" } = useParams();
  const session = useSession();
  const accountId = session.data?.account.id;
  const kind = KINDS[segment];
  if (kind === undefined || !PROVIDER_ID_PATTERN.test(id)) {
    return <NotFoundRoute />;
  }
  if (accountId === undefined) {
    return null;
  }
  return (
    <StepsPage
      key={`${accountId}/${kind}/${id}`}
      accountId={accountId}
      kind={kind}
      providerId={id}
      linkTitle={hasPermission(
        session.data?.permissions ?? [],
        permissions.requestsCreate,
      )}
    />
  );
}

type PageProps = Readonly<{
  accountId: string;
  kind: MediaKind;
  providerId: string;
  // Title pages need requests.create.
  linkTitle: boolean;
}>;

function StepsPage({
  accountId,
  kind,
  providerId,
  linkTitle,
}: PageProps): ReactNode {
  const query = useTitleTrail(accountId, kind, providerId);
  const newest = query.data?.items[0] ?? query.data?.downloads[0];
  const title = newest === undefined ? "Requests" : titleWithYear(newest);
  usePageTitle(pageTitle(`Steps of ${title}`));
  const denial = accessDenial(query.error);
  useSessionRecheck(denial !== undefined, query.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (denial === "unauthenticated") {
    return <SignInNotConfirmed noun="steps" onRetry={query.refetch} />;
  }
  if (query.status === "pending") {
    return <AsyncStatus>Loading the steps…</AsyncStatus>;
  }
  if (query.error instanceof ApiError && query.error.status === 404) {
    return (
      <>
        <h1>Steps of a request</h1>
        <p>There is no request for this title that you can see.</p>
      </>
    );
  }
  if (query.data === undefined) {
    return <LoadFailed noun="steps" onRetry={query.refetch} />;
  }
  return (
    <>
      <h1>
        Steps of{" "}
        {linkTitle ? (
          <Link to={titlePath({ kind, provider_id: providerId })}>{title}</Link>
        ) : (
          title
        )}
      </h1>
      {query.isError ? (
        <RefreshFailed
          noun="steps"
          retrying={query.isRefetching}
          onRetry={query.refetch}
        />
      ) : null}
      {query.data.items.map((item) => (
        <TrailRequest
          key={item.request_id}
          item={item}
          kind={kind}
          accountId={accountId}
        />
      ))}
      {query.data.truncated ? <p>Older requests are not shown.</p> : null}
      <TrailDownloads downloads={query.data.downloads} />
      {query.data.downloads_truncated ? (
        <p>Older downloads are not shown.</p>
      ) : null}
    </>
  );
}
