import type { ReactNode } from "react";
import type { MediaRequest, RequestStatus } from "../api/requests-schemas.js";
import type { useCloseRequest } from "../hooks/requests-queries.js";
import { ConfirmAction } from "./confirm-action.js";
import { ActionFailed } from "./list-states.js";
import { describeClosingError } from "./request-errors.js";
import { titleWithYear } from "./request-format.js";

type CloseRequest = ReturnType<typeof useCloseRequest>;

type ClosingProps = Readonly<{ request: MediaRequest; close: CloseRequest }>;

const FINISHED: readonly RequestStatus[] = [
  "available",
  "declined",
  "cancelled",
  "failed",
];

export function isFinished(status: RequestStatus): boolean {
  return FINISHED.includes(status);
}

function isBusy(close: CloseRequest, request: MediaRequest): boolean {
  return close.isPending && close.variables.id === request.id;
}

// Takes back a pending request. Nothing has reached a download manager yet.
export function CancelRequest({ request, close }: ClosingProps): ReactNode {
  return (
    <ConfirmAction
      action="Cancel request"
      confirm="Confirm cancellation"
      dismiss="Keep request"
      consequence="The request is closed and does not count against the limit. Nothing was sent to a download manager."
      subject={titleWithYear(request)}
      busy={isBusy(close, request)}
      busyLabel="Cancelling…"
      onConfirm={() => {
        close.mutate({ id: request.id, verb: "cancel" });
      }}
    />
  );
}

// Removes the record of a finished request, and only the record.
export function DeleteRequest({ request, close }: ClosingProps): ReactNode {
  return (
    <ConfirmAction
      action="Delete"
      confirm="Confirm deletion"
      dismiss="Keep record"
      consequence="Only this record is removed. Files and the download manager stay as they are."
      subject={titleWithYear(request)}
      busy={isBusy(close, request)}
      busyLabel="Deleting…"
      onConfirm={() => {
        close.mutate({ id: request.id, verb: "delete" });
      }}
    />
  );
}

export function ClosingFailed({
  close,
}: Readonly<{ close: CloseRequest }>): ReactNode {
  return (
    <ActionFailed
      summary={
        close.isError
          ? describeClosingError(close.error, close.variables.verb)
          : undefined
      }
    />
  );
}
