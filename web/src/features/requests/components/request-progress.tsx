import { useState, type ReactNode } from "react";
import { formatExact } from "../../../lib/when.js";
import { AsyncStatus } from "../../../components/async-status.js";
import { ApiError } from "../../../lib/api/errors.js";
import type { RequestProgress as Progress } from "../api/download-manager-schemas.js";
import type { MediaRequest } from "../api/requests-schemas.js";
import { useRequestProgress } from "../hooks/requests-queries.js";

type RequestProgressProps = Readonly<{
  accountId: string;
  requestId: string;
  title: string;
  // Whether the row follows its download by itself. A row beyond the live
  // limit is read when asked for instead.
  live: boolean;
}>;

// Each live row asks a download manager every few seconds, so only the first
// few downloads of a list follow along.
const MAX_LIVE_ROWS = 10;

export function liveRequestIds(
  requests: readonly MediaRequest[],
): ReadonlySet<string> {
  return new Set(
    requests
      .filter((request) => request.status === "processing")
      .slice(0, MAX_LIVE_ROWS)
      .map((request) => request.id),
  );
}

export function RequestProgress(props: RequestProgressProps): ReactNode {
  const [open, setOpen] = useState(false);
  if (props.live || open) {
    return <ProgressDetail {...props} />;
  }
  return (
    <button
      type="button"
      onClick={() => {
        setOpen(true);
      }}
    >
      Progress <span className="visually-hidden">of {props.title}</span>
    </button>
  );
}

function ProgressDetail({
  accountId,
  requestId,
  title,
  live,
}: RequestProgressProps): ReactNode {
  const progress = useRequestProgress(accountId, requestId, live);
  if (progress.status === "pending") {
    return <AsyncStatus>Reading the queue…</AsyncStatus>;
  }
  // A failed refresh keeps the last answer; the next one replaces it.
  if (progress.data === undefined) {
    return (
      <span className="row-detail">
        {describeProgressError(progress.error)}
      </span>
    );
  }
  const done = percentDone(progress.data);
  return (
    <span
      className="request-progress"
      role="group"
      aria-label={`Progress of ${title}`}
    >
      {progress.data.size === 0 ? null : (
        <progress max={100} value={done} aria-hidden="true" />
      )}
      <span className="row-detail">{describeProgress(progress.data)}</span>
    </span>
  );
}

function percentDone(progress: Progress): number {
  return progress.size === 0
    ? 0
    : Math.round(((progress.size - progress.size_left) / progress.size) * 100);
}

export function describeProgress(progress: Progress): string {
  if (progress.status === "not_queued") {
    return "Waiting for a download.";
  }
  const parts = [`${progress.status}, ${String(percentDone(progress))}% done`];
  if (progress.estimated_completion !== undefined) {
    parts.push(`expected ${formatExact(progress.estimated_completion)}`);
  }
  return parts.join(", ");
}

function describeProgressError(error: unknown): string {
  if (error instanceof ApiError && error.status === 404) {
    return "Not in a download queue yet.";
  }
  if (
    error instanceof ApiError &&
    (error.status === 502 || error.status === 503)
  ) {
    return "The download manager did not answer.";
  }
  return "Progress could not be read.";
}
