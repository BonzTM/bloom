import type { ReactNode } from "react";
import { ConfirmControls } from "../../requests/components/confirm-controls.js";
import {
  ActionFailed,
  LoadFailed,
  Pager,
} from "../../requests/components/list-states.js";
import type { ProvisioningFailure } from "../api/invites-schemas.js";
import type { useProvisioningFailures } from "../hooks/invites-queries.js";
import { describeDismissError } from "./invite-errors.js";

type ProvisioningFailuresProps = Readonly<{
  query: ReturnType<typeof useProvisioningFailures>;
  // The id of the failure whose dismissal is in flight, if any.
  dismissing: string | undefined;
  dismissError: unknown;
  onDismiss: (id: string) => void;
}>;

// Signups that stopped halfway and may have left a user on the media server.
// Shown only when there are any, or when Bloom cannot tell.
export function ProvisioningFailures({
  query,
  dismissing,
  dismissError,
  onDismiss,
}: ProvisioningFailuresProps): ReactNode {
  if (query.data === undefined) {
    return query.isError ? (
      <LoadFailed noun="unfinished signups" onRetry={query.refetch} />
    ) : null;
  }
  const failures = query.data.pages.flatMap((page) => page.items);
  if (failures.length === 0) {
    return null;
  }
  return (
    <section aria-labelledby="failures-heading" className="card">
      <h2 id="failures-heading">Unfinished signups</h2>
      <p>
        These signups stopped halfway and may have left a user on the media
        server. Their invites accept no one until each is settled or dismissed.
      </p>
      <ActionFailed summary={describeDismissError(dismissError)} />
      <ul className="failure-list">
        {failures.map((failure) => (
          <li key={failure.id} className="panel">
            <h3>
              {failure.username} on {failure.media_server_name}
            </h3>
            <p>{nextStep(failure)}</p>
            <p className="row-detail">
              <time dateTime={failure.created_at}>
                {failure.created_at.slice(0, 10)}
              </time>
              , {attemptsLabel(failure.attempts)}
              {failure.last_error === "" ? "" : `, ${failure.last_error}`}
            </p>
            <ConfirmControls
              action="Dismiss"
              confirming="dismissing"
              subject={failure.username}
              busy={dismissing === failure.id}
              busyLabel="Dismissing…"
              onConfirm={() => {
                onDismiss(failure.id);
              }}
            />
          </li>
        ))}
      </ul>
      <Pager
        noun="unfinished signups"
        hasMore={query.hasNextPage}
        loading={query.isFetchingNextPage}
        failed={query.isFetchNextPageError}
        onMore={query.fetchNextPage}
      />
    </section>
  );
}

const MAX_ATTEMPTS = 8;

function nextStep(failure: ProvisioningFailure): string {
  const { media_server_name: server, username } = failure;
  if (!failure.media_user_owned) {
    return `Bloom cannot prove it created this user. Check ${server} for ${username}, delete them there if they do not belong, then dismiss this.`;
  }
  if (failure.attempts >= MAX_ATTEMPTS) {
    return `Bloom gave up. Delete ${username} on ${server} if they are still there, then dismiss this.`;
  }
  return failure.reason === "cleanup_failed"
    ? `Bloom keeps trying to remove ${username}. Dismissing stops that and leaves the user as they are.`
    : `Bloom keeps trying to finish this signup. Dismissing stops that and leaves the user as they are.`;
}

function attemptsLabel(attempts: number): string {
  if (attempts === 0) {
    return "not retried yet";
  }
  return attempts === 1 ? "tried once" : `tried ${String(attempts)} times`;
}
