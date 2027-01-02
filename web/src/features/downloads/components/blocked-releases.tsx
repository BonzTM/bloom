import { useEffect, useRef, useState, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { When } from "../../../components/when.js";
import { accessDenial } from "../../../lib/api/errors.js";
import { useSessionRecheck } from "../../auth/hooks/auth-queries.js";
import { releaseKind } from "../../indexers/components/release-format.js";
import {
  ActionFailed,
  LoadFailed,
  Pager,
  RefreshFailed,
} from "../../requests/components/list-states.js";
import type { BlockedRelease } from "../api/download-schemas.js";
import { useBlockedReleases, useUnblock } from "../hooks/blocked-queries.js";
import { describeUnblockError } from "./download-format.js";

// What nobody can send, until somebody unblocks it.
export function BlockedReleases({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const blocked = useBlockedReleases(accountId);
  const unblock = useUnblock(accountId);
  const heading = useRef<HTMLHeadingElement>(null);
  const [note, setNote] = useState("");
  useSessionRecheck(
    accessDenial(unblock.error) !== undefined,
    unblock.submittedAt,
  );
  // The button goes away with its row, so the heading gets the focus.
  useEffect(() => {
    if (note !== "") {
      heading.current?.focus();
    }
  }, [note]);
  const items = blocked.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <>
      <h2 id="downloads-view" tabIndex={-1} ref={heading}>
        Blocked
      </h2>
      <p>
        Bloom sends none of these releases. Everybody who can see this list can
        unblock them.
      </p>
      <p role="status" className="create-note download-look">
        {note}
      </p>
      {unblock.isError ? (
        <ActionFailed summary={describeUnblockError(unblock.error)} />
      ) : null}
      {blocked.data === undefined ? (
        blocked.isError ? (
          <LoadFailed noun="blocked releases" onRetry={blocked.refetch} />
        ) : (
          <AsyncStatus>Loading the blocked releases…</AsyncStatus>
        )
      ) : (
        <>
          {blocked.isError && !blocked.isFetchNextPageError ? (
            <RefreshFailed
              noun="blocked releases"
              retrying={blocked.isRefetching}
              onRetry={blocked.refetch}
            />
          ) : null}
          {items.length === 0 ? (
            <p>
              Nothing is blocked. To block a release, choose Block… beside a
              download or a result of a search.
            </p>
          ) : (
            <BlockedTable
              blocked={items}
              busy={unblock.isPending}
              onUnblock={(one) => {
                setNote("");
                unblock.mutate(one, {
                  onSuccess: () => {
                    setNote(
                      `${one.name} is not blocked any more. It can be sent again.`,
                    );
                  },
                });
              }}
            />
          )}
          <Pager
            noun="blocked releases"
            hasMore={blocked.hasNextPage}
            loading={blocked.isFetchingNextPage}
            failed={blocked.isFetchNextPageError}
            refreshing={unblock.isPending}
            onMore={blocked.fetchNextPage}
          />
        </>
      )}
    </>
  );
}

function BlockedTable({
  blocked,
  busy,
  onUnblock,
}: Readonly<{
  blocked: readonly BlockedRelease[];
  busy: boolean;
  onUnblock: (one: BlockedRelease) => void;
}>): ReactNode {
  return (
    <div
      className="table-scroll releases-box"
      role="region"
      aria-label="Blocked releases table"
      tabIndex={0}
    >
      <table className="releases">
        <caption>Blocked releases, the newest first</caption>
        <thead>
          <tr>
            <th scope="col">Release</th>
            <th scope="col">Site</th>
            <th scope="col">Blocked</th>
            <th scope="col">Actions</th>
          </tr>
        </thead>
        <tbody>
          {blocked.map((one) => (
            <tr key={one.id}>
              <th scope="row" className="release-title">
                {one.name}
              </th>
              <td data-label="Site">
                {one.site_name}
                <span className="row-detail">{releaseKind(one.protocol)}</span>
              </td>
              <td data-label="Blocked">
                <When at={one.blocked_at} past />
                {one.blocked_by === undefined ? null : (
                  <span className="row-detail">by {one.blocked_by}</span>
                )}
              </td>
              <td data-label="Actions">
                <button
                  type="button"
                  aria-disabled={busy}
                  onClick={() => {
                    if (!busy) {
                      onUnblock(one);
                    }
                  }}
                >
                  Unblock<span className="visually-hidden"> {one.name}</span>
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
