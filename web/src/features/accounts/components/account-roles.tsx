import { useId, useState, type ReactNode } from "react";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { useEveryRole } from "../../roles/hooks/roles-queries.js";
import type { AdminAccount } from "../api/accounts-schemas.js";
import { useAccountChange } from "../hooks/accounts-queries.js";

// The roles of one account. A change applies to the person's next request.
export function AccountRoles({
  viewerId,
  account,
}: Readonly<{ viewerId: string; account: AdminAccount }>): ReactNode {
  const id = useId();
  const roles = useEveryRole(viewerId);
  const change = useAccountChange();
  const [chosen, setChosen] = useState("");
  const manual = new Set(
    account.roles
      .filter((role) => role.source === "manual")
      .map((role) => role.id),
  );
  const signIns = account.media_users.filter((link) => link.sign_in_authorized);
  const available = (roles.data ?? []).filter((role) => !manual.has(role.id));
  const error = describeAuthorityError(
    change.error,
    "The roles could not be changed. Please try again.",
  );
  return (
    <section aria-labelledby={`${id}-heading`} className="card">
      <h2 id={`${id}-heading`}>Roles</h2>
      {error === undefined ? null : <p role="alert">{error}</p>}
      {account.roles.length === 0 ? (
        <p>No roles. This account can sign in but cannot do anything.</p>
      ) : (
        <ul className="entry-list">
          {account.roles.map((role) => (
            <li key={`${role.id}:${role.source}`}>
              <span>
                {role.name}
                {role.source === "oidc" ? (
                  <span className="row-detail">From single sign-on</span>
                ) : null}
              </span>
              <button
                type="button"
                disabled={change.isPending}
                onClick={() => {
                  change.mutate((api) => api.removeRole(account.id, role.id));
                }}
              >
                Remove
                <span className="visually-hidden"> {role.name}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      <form
        className="inline-form"
        aria-label="Add a role"
        onSubmit={(event) => {
          event.preventDefault();
          if (chosen !== "" && !change.isPending) {
            change.mutate((api) => api.assignRole(account.id, chosen), {
              onSuccess: () => {
                setChosen("");
              },
            });
          }
        }}
      >
        <div>
          <label htmlFor={`${id}-role`}>Add a role</label>
          <select
            id={`${id}-role`}
            value={chosen}
            onChange={(event) => {
              setChosen(event.target.value);
            }}
          >
            <option value="">Choose a role</option>
            {available.map((role) => (
              <option key={role.id} value={role.id}>
                {role.name}
              </option>
            ))}
          </select>
        </div>
        {chosen === "" || signIns.length === 0 ? null : (
          <p className="promotion-note" role="status">
            {signIns
              .map((link) => `${link.username} on ${link.media_server_name}`)
              .join(", ")}{" "}
            can sign in as {account.username} and gets this role too.
          </p>
        )}
        <button type="submit" disabled={chosen === "" || change.isPending}>
          Add role
        </button>
      </form>
      {roles.isError ? (
        <p role="alert">The roles to choose from could not be loaded.</p>
      ) : null}
    </section>
  );
}
