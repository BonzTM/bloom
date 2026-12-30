import { useId, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { ConfirmPanel } from "../../../components/confirm-panel.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";
import { useMediaServers } from "../../media-servers/hooks/media-servers-queries.js";
import { usePlaybackApi } from "../../playback/playback-context.js";
import type {
  AccountLinkedMediaUser,
  AdminAccount,
} from "../api/accounts-schemas.js";
import { useAccountChange } from "../hooks/accounts-queries.js";

// The media users of one account: at most one on each server. A linked media
// user sees its statistics in Bloom and may sign in as the account.
export function AccountLinks({
  viewerId,
  account,
}: Readonly<{ viewerId: string; account: AdminAccount }>): ReactNode {
  const id = useId();
  const change = useAccountChange();
  const [unlinking, setUnlinking] = useState<AccountLinkedMediaUser | null>(
    null,
  );
  const links = account.media_users.filter((link) => !link.suppressed);
  const error = describeLinkError(change.error);
  return (
    <section aria-labelledby={`${id}-heading`} className="card">
      <h2 id={`${id}-heading`}>Media users</h2>
      <p className="section-intro">
        {account.username} sees the statistics of a linked media user. A media
        user that is allowed to can also sign in as {account.username}.
      </p>
      {error !== undefined && unlinking === null ? (
        <p role="alert">{error}</p>
      ) : null}
      {links.length === 0 ? (
        <p>No media users are linked.</p>
      ) : (
        <ul className="entry-list">
          {links.map((link) => (
            <li key={link.media_server_id}>
              <span>
                {link.username}
                <span className="row-detail">
                  {link.media_server_name}
                  {linkState(link)}
                </span>
              </span>
              {link.sign_in_authorized ? null : (
                <button
                  type="button"
                  disabled={change.isPending}
                  onClick={() => {
                    change.mutate((api) =>
                      api.linkMediaUser(
                        account.id,
                        link.media_server_id,
                        link.media_user_id,
                      ),
                    );
                  }}
                >
                  Allow sign-in
                  <span className="visually-hidden"> for {link.username}</span>
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  change.reset();
                  setUnlinking(link);
                }}
              >
                Unlink<span className="visually-hidden"> {link.username}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {unlinking === null ? (
        <LinkForm
          viewerId={viewerId}
          pending={change.isPending}
          onLink={(serverId, userId) => {
            change.mutate((api) =>
              api.linkMediaUser(account.id, serverId, userId),
            );
          }}
        />
      ) : (
        <ConfirmPanel
          title={`Unlink ${unlinking.username} on ${unlinking.media_server_name}?`}
          confirmLabel="Unlink"
          pending={change.isPending}
          error={error}
          onCancel={() => {
            change.reset();
            setUnlinking(null);
          }}
          onConfirm={() => {
            change.mutate(
              (api) =>
                api.unlinkMediaUser(account.id, unlinking.media_server_id),
              {
                onSuccess: () => {
                  setUnlinking(null);
                },
              },
            );
          }}
        >
          {account.username} no longer sees these statistics, and{" "}
          {unlinking.username} cannot sign in to Bloom until an administrator
          links them again.
        </ConfirmPanel>
      )}
    </section>
  );
}

// What a link does today. Links from before media-server sign-in show
// statistics until someone allows more.
function linkState(link: AccountLinkedMediaUser): string {
  if (link.sign_in_authorized) {
    return ", can sign in";
  }
  if (!link.active) {
    return ", same username only; not used because matching is off";
  }
  return link.source === "match"
    ? ", same username only; cannot sign in"
    : ", statistics only; cannot sign in";
}

function describeLinkError(error: unknown): string | undefined {
  if (error instanceof ApiError && error.code === "already_exists") {
    return "Another account is linked to that media user. Unlink it there first.";
  }
  return describeAuthorityError(
    error,
    "The media user could not be linked. Please try again.",
  );
}

function LinkForm({
  viewerId,
  pending,
  onLink,
}: Readonly<{
  viewerId: string;
  pending: boolean;
  onLink: (serverId: string, userId: string) => void;
}>): ReactNode {
  const id = useId();
  const playback = usePlaybackApi();
  const servers = useMediaServers(viewerId);
  const [serverId, setServerId] = useState("");
  const [userId, setUserId] = useState("");
  const users = useQuery({
    queryKey: ["accounts", "server-users", viewerId, serverId],
    queryFn: ({ signal }) => playback.mediaServerUsers(serverId, signal),
    enabled: serverId !== "",
    meta: { sessionScoped: true },
  });
  const options = servers.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <form
      className="inline-form"
      aria-label="Link a media user"
      onSubmit={(event) => {
        event.preventDefault();
        if (serverId !== "" && userId !== "" && !pending) {
          onLink(serverId, userId);
          setUserId("");
        }
      }}
    >
      <div>
        <label htmlFor={`${id}-server`}>Media server</label>
        <select
          id={`${id}-server`}
          value={serverId}
          onChange={(event) => {
            setServerId(event.target.value);
            setUserId("");
          }}
        >
          <option value="">Choose a server</option>
          {options.map((server) => (
            <option key={server.id} value={server.id}>
              {server.name}
            </option>
          ))}
        </select>
      </div>
      <div>
        <label htmlFor={`${id}-user`}>Media user</label>
        <select
          id={`${id}-user`}
          value={userId}
          disabled={serverId === "" || users.data === undefined}
          onChange={(event) => {
            setUserId(event.target.value);
          }}
        >
          <option value="">
            {users.isFetching ? "Loading users…" : "Choose a user"}
          </option>
          {(users.data?.items ?? []).map((user) => (
            <option key={user.id} value={user.id}>
              {user.name}
            </option>
          ))}
        </select>
      </div>
      <button
        type="submit"
        disabled={serverId === "" || userId === "" || pending}
      >
        Link media user
      </button>
      {users.isError ? (
        <p role="alert">The server&apos;s users could not be loaded.</p>
      ) : null}
    </form>
  );
}
