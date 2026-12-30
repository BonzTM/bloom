import {
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import { ActionFailed } from "../../requests/components/list-states.js";
import {
  newPasswordSchema,
  type PasswordResetPreview,
} from "../api/password-reset-schemas.js";

type NewPasswordFormProps = Readonly<{
  preview: PasswordResetPreview;
  pending: boolean;
  failure: string | undefined;
  onSubmit: (password: string) => void;
}>;

export function NewPasswordForm({
  preview,
  pending,
  failure,
  onSubmit,
}: NewPasswordFormProps): ReactNode {
  const formId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string>();
  const ruleId = `${formId}-rule`;

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const parsed = newPasswordSchema.safeParse(inputRef.current?.value ?? "");
    if (!parsed.success) {
      setError(parsed.error.issues[0]?.message);
      inputRef.current?.focus();
      return;
    }
    setError(undefined);
    onSubmit(parsed.data);
  }

  return (
    <form
      onSubmit={handleSubmit}
      aria-label={`New password for ${preview.username}`}
      noValidate
      aria-busy={pending}
    >
      <ActionFailed summary={failure} />
      {/* Lets a password manager save the new password under the right name. */}
      <input
        type="text"
        name="username"
        autoComplete="username"
        value={preview.username}
        readOnly
        hidden
      />
      <div>
        <label htmlFor={`${formId}-password`}>New password</label>
        <p id={ruleId} className="field-hint">
          {preview.password_rule}
        </p>
        <input
          ref={inputRef}
          id={`${formId}-password`}
          name="password"
          type="password"
          autoComplete="new-password"
          required
          aria-invalid={error !== undefined}
          aria-describedby={`${ruleId} ${fieldErrorId(formId, "password")}`}
        />
        <FieldError formId={formId} field="password" message={error} />
      </div>
      <button type="submit" className="btn-primary" disabled={pending}>
        {pending ? "Saving…" : "Set new password"}
      </button>
      <p role="status">{pending ? "Setting your new password." : ""}</p>
    </form>
  );
}
