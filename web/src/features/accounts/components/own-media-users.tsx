import { useId, useState, type ReactNode } from "react";
import { ConfirmPanel } from "../../../components/confirm-panel.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";
import type { MediaServerProvider } from "../../auth/api/auth-schemas.js";
import { describeMediaLoginError } from "../../auth/components/login-errors.js";
import { LoginForm } from "../../auth/components/login-form.js";
import { useSignInProviders } from "../../auth/hooks/auth-queries.js";
import type {
  AccountLinkedMediaUser,
  AdminAccount,
} from "../api/accounts-schemas.js";
import { useAccountChange } from "../hooks/accounts-queries.js";

// The media users of the signed-in person. Linking asks for the media-server
// password, which proves that the media user is theirs.
export function OwnMediaUsers({
  account,
}: Readonly<{ account: AdminAccount }>): ReactNode {
  const id = useId();
  const providers = useSignInProviders().data?.providers ?? [];
  const link = useAccountChange<AdminAccount>();
  const unlink = useAccountChange();
  const [open, setOpen] = useState<MediaServerProvider | null>(null);
  const [removing, setRemoving] = useState<AccountLinkedMediaUser | null>(null);
  const hasPassword = account.sign_in_methods.includes("local");
  const [linked, setLinked] = useState("");
  const links = account.media_users.filter((item) => !item.suppressed);
  const authorized = new Set(
    links
      .filter((item) => item.sign_in_authorized)
      .map((item) => item.media_server_id),
  );
  const linkable = providers
    .filter((provider) => provider.id === "media_server")
    .filter((provider) => !authorized.has(provider.media_server_id));
  return (
    <section aria-labelledby={`${id}-heading`} className="card">
      <h2 id={`${id}-heading`}>Media users</h2>
      {links.length === 0 ? (
        <p>
          No media user is linked, so Bloom cannot show your own statistics.
        </p>
      ) : (
        <ul className="entry-list">
          {links.map((item) => (
            <li key={item.media_server_id}>
              <span>
                {item.username}
                <span className="row-detail">
                  {item.media_server_name}
                  {item.sign_in_authorized
                    ? ", can sign in as you"
                    : ", shows statistics only"}
                </span>
              </span>
              <button
                type="button"
                disabled={unlink.isPending}
                onClick={() => {
                  setLinked("");
                  setRemoving(item);
                }}
              >
                Remove
                <span className="visually-hidden"> {item.username}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      <p role="status">{linked}</p>
      {removing === null ? null : (
        <ConfirmPanel
          title={`Remove ${removing.username} on ${removing.media_server_name}?`}
          confirmLabel="Remove link"
          pending={unlink.isPending}
          error={describeAuthorityError(
            unlink.error,
            "The link could not be removed. Please try again.",
          )}
          onCancel={() => {
            unlink.reset();
            setRemoving(null);
          }}
          onConfirm={() => {
            unlink.mutate(
              (api) => api.unlinkOwnMediaUser(removing.media_server_id),
              {
                onSuccess: () => {
                  setLinked(`${removing.username} is no longer linked.`);
                  setRemoving(null);
                },
              },
            );
          }}
        >
          {removing.username} can no longer sign in as you, and browsers that
          signed in that way are signed out. You stop seeing its statistics. You
          can link it again with its password.
        </ConfirmPanel>
      )}
      {open === null ? (
        <span className="row-actions">
          {linkable.map((provider) => (
            <button
              key={provider.media_server_id}
              type="button"
              onClick={() => {
                link.reset();
                setLinked("");
                setOpen(provider);
              }}
            >
              Link my {provider.display_name} account
            </button>
          ))}
        </span>
      ) : (
        <div className="panel">
          <h3>Link your {open.display_name} account</h3>
          <p className="section-intro">
            Enter the username and password you use on {open.display_name}.
            Afterwards you can sign in to Bloom with either one.
          </p>
          <LoginForm
            label={`Link your ${open.display_name} account`}
            submitLabel="Link account"
            pending={link.isPending}
            serverError={link.error}
            describeError={(error) => describeLinkError(open, error)}
            onSubmit={(input, form) => {
              const current = new FormData(form).get("current_password");
              link.mutate(
                (api) =>
                  api.linkOwnMediaUser(open.media_server_id, {
                    ...input,
                    ...(typeof current === "string"
                      ? { current_password: current }
                      : {}),
                  }),
                {
                  onSuccess: () => {
                    setLinked(`Your ${open.display_name} account is linked.`);
                    setOpen(null);
                  },
                },
              );
            }}
          >
            {hasPassword ? (
              <div>
                <label htmlFor={`${id}-current`}>Your Bloom password</label>
                <input
                  id={`${id}-current`}
                  name="current_password"
                  type="password"
                  autoComplete="off"
                  aria-describedby={`${id}-current-hint`}
                />
                <p id={`${id}-current-hint`} className="field-hint">
                  Asked because the link is a lasting way to sign in.
                </p>
              </div>
            ) : null}
          </LoginForm>
          <button
            type="button"
            className="btn-ghost"
            onClick={() => {
              setOpen(null);
            }}
          >
            Cancel
          </button>
        </div>
      )}
    </section>
  );
}

function describeLinkError(
  provider: MediaServerProvider,
  error: unknown,
): string | undefined {
  if (
    error instanceof ApiError &&
    error.fields.some((item) => item.field === "current_password")
  ) {
    return "Your Bloom password is missing or incorrect.";
  }
  if (error instanceof ApiError && error.code === "recent_sign_in_required") {
    return describeAuthorityError(error, "");
  }
  if (error instanceof ApiError && error.code === "already_exists") {
    return `Your account or that ${provider.display_name} user already has a link. Ask an administrator to change it.`;
  }
  return describeMediaLoginError(provider.display_name, error);
}
