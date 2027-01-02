import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { When } from "../../../components/when.js";
import { AsyncStatus } from "../../../components/async-status.js";
import type { MediaRequest } from "../api/requests-schemas.js";
import type {
  useCloseRequest,
  useRequests,
} from "../hooks/requests-queries.js";
import { CancelRequest, ClosingFailed } from "./closing-actions.js";
import { LoadFailed, Pager, RefreshFailed } from "./list-states.js";
import { Poster } from "./poster.js";
import { liveRequestIds, RequestProgress } from "./request-progress.js";
import {
  seasonsLabel,
  statusBadgeClass,
  statusLabel,
  titleWithYear,
} from "./request-format.js";
import { stepsPath, titlePath } from "./title-grid.js";

type MyRequestsProps = Readonly<{
  query: ReturnType<typeof useRequests>;
  close: ReturnType<typeof useCloseRequest>;
  accountId: string;
  // Title pages need requests.create; without it the rows carry no links.
  linkTitles?: boolean;
  oldestFirst?: boolean;
  // Whether a filter hides some of them, which an empty list should say.
  filtered?: boolean;
}>;

// The signed-in account's own requests as a list of cards.
export function MyRequests({
  query,
  close,
  accountId,
  linkTitles = true,
  oldestFirst = false,
  filtered = false,
}: MyRequestsProps): ReactNode {
  if (query.status === "pending") {
    return <AsyncStatus>Loading your requests…</AsyncStatus>;
  }
  if (query.status === "error" && query.data === undefined) {
    return <LoadFailed noun="requests" onRetry={query.refetch} />;
  }
  const items = query.data.pages.flatMap((page) => page.items);
  const live = liveRequestIds(items);
  const refreshFailed = query.isError && !query.isFetchNextPageError;
  return (
    <>
      {refreshFailed ? (
        <RefreshFailed
          noun="requests"
          retrying={query.isRefetching}
          onRetry={query.refetch}
        />
      ) : null}
      <ClosingFailed close={close} />
      {items.length === 0 ? (
        <p>
          {filtered
            ? "None of your requests match."
            : "You have not requested anything yet."}
        </p>
      ) : (
        <ul
          className="request-list"
          aria-label={`Your requests, ${oldestFirst ? "oldest" : "newest"} first`}
        >
          {items.map((request) => (
            <RequestCard
              key={request.id}
              request={request}
              close={close}
              live={live.has(request.id)}
              accountId={accountId}
              linkTitle={linkTitles}
            />
          ))}
        </ul>
      )}
      <Pager
        noun="requests"
        hasMore={query.hasNextPage}
        loading={query.isFetchingNextPage}
        failed={query.isFetchNextPageError}
        onMore={query.fetchNextPage}
      />
    </>
  );
}

function RequestCard({
  request,
  close,
  live,
  accountId,
  linkTitle,
}: Readonly<{
  request: MediaRequest;
  close: ReturnType<typeof useCloseRequest>;
  live: boolean;
  accountId: string;
  linkTitle: boolean;
}>): ReactNode {
  const seasons = seasonsLabel(request);
  const poster = (
    <Poster
      posterPath={request.poster_path}
      title={request.title}
      size="w342"
    />
  );
  return (
    <li className="request-card">
      {linkTitle ? (
        <Link to={titlePath(request)} className="request-card-poster">
          {poster}
        </Link>
      ) : (
        <span className="request-card-poster">{poster}</span>
      )}
      <div className="request-card-body">
        <h3>
          {linkTitle ? (
            <Link to={titlePath(request)}>{titleWithYear(request)}</Link>
          ) : (
            titleWithYear(request)
          )}
        </h3>
        {seasons === "" ? null : <p className="row-detail">{seasons}</p>}
        <p>
          <span className={statusBadgeClass(request.status)}>
            {statusLabel(request.status)}
          </span>{" "}
          <When at={request.created_at} />{" "}
          <Link to={stepsPath(request)}>
            Steps
            <span className="visually-hidden">
              {" "}
              of {titleWithYear(request)}
            </span>
          </Link>
        </p>
        {request.decision_reason === "" ? null : (
          <p className="row-detail">{request.decision_reason}</p>
        )}
        {request.failure_reason === "" ? null : (
          <p className="row-detail failure-reason">{request.failure_reason}</p>
        )}
        {request.status === "processing" ? (
          <div>
            <RequestProgress
              accountId={accountId}
              requestId={request.id}
              title={titleWithYear(request)}
              live={live}
            />
          </div>
        ) : null}
        {request.status === "pending" ? (
          <div>
            <CancelRequest request={request} close={close} />
          </div>
        ) : null}
      </div>
    </li>
  );
}
