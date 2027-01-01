import type { ReactNode } from "react";
import { PageHead } from "../components/create-flow.js";
import { When } from "../components/when.js";
import { AsyncStatus } from "../components/async-status.js";
import {
  rolesLabel,
  signInMethodsLabel,
} from "../features/accounts/components/account-format.js";
import { OwnApiKeys } from "../features/accounts/components/api-keys.js";
import { ChangePassword } from "../features/accounts/components/change-password.js";
import { OwnMediaUsers } from "../features/accounts/components/own-media-users.js";
import { OwnSessions } from "../features/accounts/components/own-sessions.js";
import { useOwnAccount } from "../features/accounts/hooks/accounts-queries.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { ReportFailed } from "../features/playback/components/stats-panels.js";
import { accessDenial } from "../lib/api/errors.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// The signed-in person's own account, reached from the account menu.
export default function OwnAccountRoute(): ReactNode {
  usePageTitle(pageTitle("My account"));
  const session = useSession().data;
  if (session == null) {
    return null;
  }
  const viewerId = session.account.id;
  const keys = hasPermission(session.permissions, permissions.apiKeysManageOwn);
  if (hasPermission(session.permissions, permissions.accountManageOwn)) {
    return <OwnAccountPage key={viewerId} viewerId={viewerId} keys={keys} />;
  }
  return (
    <>
      <NotAllowed />
      {keys ? <OwnApiKeys key={viewerId} viewerId={viewerId} /> : null}
    </>
  );
}

function NotAllowed(): ReactNode {
  return (
    <PageHead
      title="My account"
      intro="You cannot change your own account. Ask an administrator to change your password, end your sessions, or link a media user."
    />
  );
}

function OwnAccountPage({
  viewerId,
  keys,
}: Readonly<{ viewerId: string; keys: boolean }>): ReactNode {
  const account = useOwnAccount(viewerId);
  useSessionRecheck(
    accessDenial(account.error) !== undefined,
    account.errorUpdatedAt,
  );
  if (accessDenial(account.error) === "forbidden") {
    return <NotAllowed />;
  }
  if (account.status === "pending") {
    return <AsyncStatus>Loading your account…</AsyncStatus>;
  }
  if (account.data === undefined) {
    return <ReportFailed what="Your account" onRetry={account.refetch} />;
  }
  const item = account.data;
  return (
    <>
      <PageHead
        title="My account"
        intro="How you sign in to Bloom, and what is linked to you."
      />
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
            <When at={item.created_at} />
          </dd>
        </div>
      </dl>
      <OwnMediaUsers account={item} />
      {item.sign_in_methods.includes("local") ? (
        <ChangePassword account={item} />
      ) : null}
      <OwnSessions viewerId={viewerId} />
      {keys ? <OwnApiKeys viewerId={viewerId} /> : null}
    </>
  );
}
