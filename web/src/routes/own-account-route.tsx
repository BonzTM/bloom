import type { ReactNode } from "react";
import { AsyncStatus } from "../components/async-status.js";
import {
  formatCreated,
  rolesLabel,
  signInMethodsLabel,
} from "../features/accounts/components/account-format.js";
import { ChangePassword } from "../features/accounts/components/change-password.js";
import { OwnMediaUsers } from "../features/accounts/components/own-media-users.js";
import { OwnSessions } from "../features/accounts/components/own-sessions.js";
import { useOwnAccount } from "../features/accounts/hooks/accounts-queries.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { ReportFailed } from "../features/playback/components/stats-panels.js";
import { accessDenial } from "../lib/api/errors.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// The signed-in person's own account, reached from the account menu.
export default function OwnAccountRoute(): ReactNode {
  usePageTitle(pageTitle("My account"));
  const viewerId = useSession().data?.account.id;
  return viewerId === undefined ? null : (
    <OwnAccountPage key={viewerId} viewerId={viewerId} />
  );
}

function OwnAccountPage({
  viewerId,
}: Readonly<{ viewerId: string }>): ReactNode {
  const account = useOwnAccount(viewerId);
  useSessionRecheck(
    accessDenial(account.error) !== undefined,
    account.errorUpdatedAt,
  );
  if (account.status === "pending") {
    return <AsyncStatus>Loading your account…</AsyncStatus>;
  }
  if (account.data === undefined) {
    return <ReportFailed what="Your account" onRetry={account.refetch} />;
  }
  const item = account.data;
  return (
    <>
      <h1>My account</h1>
      <dl className="facts">
        <div>
          <dt>Username</dt>
          <dd>{item.username}</dd>
        </div>
        <div>
          <dt>Roles</dt>
          <dd>{rolesLabel(item.roles)}</dd>
        </div>
        <div>
          <dt>Signs in with</dt>
          <dd>{signInMethodsLabel(item.sign_in_methods)}</dd>
        </div>
        <div>
          <dt>Created</dt>
          <dd>
            <time dateTime={item.created_at}>
              {formatCreated(item.created_at)}
            </time>
          </dd>
        </div>
      </dl>
      <OwnMediaUsers account={item} />
      {item.sign_in_methods.includes("local") ? (
        <ChangePassword account={item} />
      ) : null}
      <OwnSessions viewerId={viewerId} />
    </>
  );
}
