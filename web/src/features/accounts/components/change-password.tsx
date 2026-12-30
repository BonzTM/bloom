import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import type { AdminAccount } from "../api/accounts-schemas.js";
import { useAccountChange } from "../hooks/accounts-queries.js";

const FIELDS = [
  ["current_password", "Current password", "current-password"],
  ["new_password", "New password", "new-password"],
  ["repeat_password", "Repeat new password", "new-password"],
] as const;

// The form opens from a button, so the page stays a page to read.
export function ChangePassword({
  account,
}: Readonly<{ account: AdminAccount }>): ReactNode {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [changed, setChanged] = useState(false);
  return (
    <section aria-labelledby={`${id}-heading`} className="card">
      <h2 id={`${id}-heading`}>Bloom password</h2>
      {open ? (
        <PasswordForm
          account={account}
          onDone={(success) => {
            setOpen(false);
            setChanged(success);
          }}
        />
      ) : (
        <button
          type="button"
          onClick={() => {
            setChanged(false);
            setOpen(true);
          }}
        >
          Change password
        </button>
      )}
      <p role="status">
        {changed
          ? "Your password is changed. Every other session is signed out."
          : ""}
      </p>
    </section>
  );
}

function PasswordForm({
  account,
  onDone,
}: Readonly<{
  account: AdminAccount;
  onDone: (success: boolean) => void;
}>): ReactNode {
  const id = useId();
  const change = useAccountChange();
  const signIns = account.media_users.filter((link) => link.sign_in_authorized);
  const [invalid, setInvalid] = useState<Readonly<Record<string, string>>>({});
  const refused = change.error instanceof ApiError ? change.error.fields : [];
  const errors: Readonly<Record<string, string | undefined>> = {
    ...Object.fromEntries(refused.map((item) => [item.field, item.message])),
    ...invalid,
  };
  const summary = describePasswordError(change.error, refused.length > 0);

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (change.isPending) {
      return;
    }
    const data = new FormData(event.currentTarget);
    const text = (name: string): string => {
      const value = data.get(name);
      return typeof value === "string" ? value : "";
    };
    const next: Record<string, string> = {};
    if (text("current_password") === "") {
      next.current_password = "Enter your current password.";
    }
    if (text("new_password") === "") {
      next.new_password = "Enter a new password.";
    } else if (text("new_password") !== text("repeat_password")) {
      next.repeat_password = "The two new passwords are not the same.";
    }
    setInvalid(next);
    if (Object.keys(next).length > 0) {
      return;
    }
    change.mutate(
      (api) =>
        api.changePassword({
          current_password: text("current_password"),
          new_password: text("new_password"),
          unlink_media_server_ids: data
            .getAll("unlink")
            .filter((value) => typeof value === "string"),
        }),
      {
        onSuccess: () => {
          onDone(true);
        },
      },
    );
  }

  return (
    <form
      aria-label="Change password"
      aria-busy={change.isPending}
      noValidate
      onSubmit={handleSubmit}
    >
      {summary === undefined ? null : <p role="alert">{summary}</p>}
      {/* Lets a password manager store the new password for the right name. */}
      <input
        type="text"
        name="username"
        value={account.username}
        autoComplete="username"
        readOnly
        hidden
      />
      {FIELDS.map(([name, label, autoComplete]) => (
        <div key={name}>
          <label htmlFor={`${id}-${name}`}>{label}</label>
          <input
            id={`${id}-${name}`}
            name={name}
            type="password"
            autoComplete={autoComplete}
            aria-invalid={errors[name] !== undefined}
            aria-describedby={fieldErrorId(id, name)}
          />
          <FieldError formId={id} field={name} message={errors[name]} />
        </div>
      ))}
      {signIns.length === 0 ? null : (
        <fieldset className="template-fields">
          <legend>These can also sign in as you</legend>
          {signIns.map((link) => (
            <label key={link.media_server_id} className="choice">
              <input
                type="checkbox"
                name="unlink"
                value={link.media_server_id}
              />
              Remove {link.username} on {link.media_server_name}
            </label>
          ))}
          <p className="field-hint">
            A new Bloom password does not change them. Remove any that you do
            not know.
          </p>
        </fieldset>
      )}
      <p className="field-hint">
        Every other browser that is signed in to your account is signed out.
      </p>
      <span className="row-actions">
        <button
          type="submit"
          className="btn-primary"
          disabled={change.isPending}
        >
          {change.isPending ? "Changing…" : "Change password"}
        </button>
        <button
          type="button"
          className="btn-ghost"
          onClick={() => {
            onDone(false);
          }}
        >
          Cancel
        </button>
      </span>
    </form>
  );
}

function describePasswordError(
  error: unknown,
  shownAtField: boolean,
): string | undefined {
  if (shownAtField) {
    return undefined;
  }
  if (error instanceof ApiError && error.status === 429) {
    return "Too many attempts. Please wait a moment and try again.";
  }
  return describeAuthorityError(
    error,
    "The password could not be changed. Please try again.",
  );
}
