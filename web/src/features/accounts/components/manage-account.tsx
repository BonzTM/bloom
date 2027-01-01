import { useState, type ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { ConfirmPanel } from "../../../components/confirm-panel.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { hasPermission, permissions } from "../../auth/permissions.js";
import { RoleQuotaControls } from "../../roles/components/role-quota-controls.js";
import type { AdminAccount } from "../api/accounts-schemas.js";
import { useAccountChange } from "../hooks/accounts-queries.js";
import { AccountDiscord } from "./account-discord.js";
import { AccountLinks } from "./account-links.js";
import { AccountRoles } from "./account-roles.js";
import { AccountApiKeys } from "./api-keys.js";

type ManageAccountProps = Readonly<{
  viewerId: string;
  account: AdminAccount;
  granted: readonly string[];
}>;

// Everything an operator can change about one account. Each section appears
// only with the permission that its requests need.
export function ManageAccount({
  viewerId,
  account,
  granted,
}: ManageAccountProps): ReactNode {
  const canSettings = hasPermission(granted, permissions.adminSettings);
  return (
    <>
      {hasPermission(granted, permissions.adminRoles) ? (
        <AccountRoles viewerId={viewerId} account={account} />
      ) : null}
      {canSettings ? (
        <AccountLinks viewerId={viewerId} account={account} />
      ) : null}
      {canSettings ? (
        <section aria-labelledby="account-quota-heading" className="card">
          <h2 id="account-quota-heading">Request quota</h2>
          <p className="section-intro">
            A quota set here replaces the quotas of the account&apos;s roles.
          </p>
          <RoleQuotaControls
            accountId={viewerId}
            scope="accounts"
            roleId={account.id}
            roleName={account.username}
          />
        </section>
      ) : null}
      <AccountDiscord viewerId={viewerId} account={account} />
      <AccountApiKeys viewerId={viewerId} account={account} />
      {account.is_self ? null : <AccountAccess account={account} />}
    </>
  );
}

function AccountAccess({
  account,
}: Readonly<{ account: AdminAccount }>): ReactNode {
  const navigate = useNavigate();
  const change = useAccountChange<unknown>();
  const [asking, setAsking] = useState<"disable" | "delete" | null>(null);
  const error = describeAuthorityError(
    change.error,
    "The account could not be changed. Please try again.",
  );
  function ask(next: "disable" | "delete" | null): void {
    change.reset();
    setAsking(next);
  }
  return (
    <section aria-labelledby="account-access-heading" className="card">
      <h2 id="account-access-heading">Access</h2>
      {asking === null && error !== undefined ? (
        <p role="alert">{error}</p>
      ) : null}
      {asking === null ? (
        <span className="row-actions">
          {account.disabled ? (
            <button
              type="button"
              disabled={change.isPending}
              onClick={() => {
                change.mutate((api) => api.setDisabled(account.id, false));
              }}
            >
              Enable account
            </button>
          ) : (
            <button
              type="button"
              onClick={() => {
                ask("disable");
              }}
            >
              Disable account
            </button>
          )}
          <button
            type="button"
            className="btn-danger"
            onClick={() => {
              ask("delete");
            }}
          >
            Delete account
          </button>
        </span>
      ) : null}
      {asking === "disable" ? (
        <ConfirmPanel
          title={`Disable ${account.username}?`}
          confirmLabel="Disable"
          pending={change.isPending}
          error={error}
          onCancel={() => {
            ask(null);
          }}
          onConfirm={() => {
            change.mutate((api) => api.setDisabled(account.id, true), {
              onSuccess: () => {
                setAsking(null);
              },
            });
          }}
        >
          They are signed out everywhere, and their API keys stop. They cannot
          sign in, and no key works, until you enable the account. Nothing is
          deleted.
        </ConfirmPanel>
      ) : null}
      {asking === "delete" ? (
        <ConfirmPanel
          title={`Delete ${account.username}?`}
          confirmLabel="Delete"
          pending={change.isPending}
          error={error}
          onCancel={() => {
            ask(null);
          }}
          onConfirm={() => {
            change.mutate((api) => api.remove(account.id), {
              onSuccess: () => {
                void navigate("/admin/accounts", { replace: true });
              },
            });
          }}
        >
          The account, its roles and its links are removed for good. The media
          server keeps its user, who can get a new Bloom account by signing in
          with it. To keep someone out, disable the account instead.
        </ConfirmPanel>
      ) : null}
    </section>
  );
}
