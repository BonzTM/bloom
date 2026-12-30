import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import { useEveryRole } from "../../roles/hooks/roles-queries.js";
import {
  createAccountInputSchema,
  type AdminAccount,
} from "../api/accounts-schemas.js";
import { useAccountChange } from "../hooks/accounts-queries.js";

type CreateAccountFormProps = Readonly<{
  viewerId: string;
  // Choosing a role needs the permission to administer roles.
  canGrant: boolean;
  // Called with the new username, or without one when cancelled.
  onDone: (username?: string) => void;
}>;

export function CreateAccountForm({
  viewerId,
  canGrant,
  onDone,
}: CreateAccountFormProps): ReactNode {
  const id = useId();
  const create = useAccountChange<AdminAccount>();
  const [invalid, setInvalid] = useState<Readonly<Record<string, string>>>({});
  const first = useRef<HTMLInputElement>(null);
  useEffect(() => {
    first.current?.focus();
  }, []);
  const refused = create.error instanceof ApiError ? create.error.fields : [];
  const errors: Readonly<Record<string, string | undefined>> = {
    ...Object.fromEntries(refused.map((item) => [item.field, item.message])),
    ...invalid,
  };
  const summary =
    refused.length > 0
      ? undefined
      : describeAuthorityError(
          create.error,
          "The account could not be created. Please try again.",
        );

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (create.isPending) {
      return;
    }
    const data = new FormData(event.currentTarget);
    const role = data.get("role");
    const parsed = createAccountInputSchema.safeParse({
      username: data.get("username"),
      password: data.get("password"),
      role_ids: typeof role === "string" && role !== "" ? [role] : [],
    });
    if (!parsed.success) {
      setInvalid(
        Object.fromEntries(
          parsed.error.issues.map((issue) => [
            String(issue.path[0]),
            issue.message,
          ]),
        ),
      );
      first.current?.focus();
      return;
    }
    setInvalid({});
    create.mutate((api) => api.create(parsed.data), {
      onSuccess: (account) => {
        onDone(account.username);
      },
    });
  }

  return (
    <form
      className="panel task-form"
      aria-labelledby={`${id}-title`}
      aria-busy={create.isPending}
      noValidate
      onSubmit={handleSubmit}
    >
      <h2 id={`${id}-title`}>Create an account</h2>
      {summary === undefined ? null : <p role="alert">{summary}</p>}
      <div>
        <label htmlFor={`${id}-username`}>Username</label>
        <input
          ref={first}
          id={`${id}-username`}
          name="username"
          autoComplete="off"
          aria-invalid={errors.username !== undefined}
          aria-describedby={fieldErrorId(id, "username")}
        />
        <FieldError formId={id} field="username" message={errors.username} />
      </div>
      <div>
        <label htmlFor={`${id}-password`}>Password</label>
        <input
          id={`${id}-password`}
          name="password"
          type="password"
          autoComplete="new-password"
          aria-invalid={errors.password !== undefined}
          aria-describedby={fieldErrorId(id, "password")}
        />
        <FieldError formId={id} field="password" message={errors.password} />
      </div>
      {canGrant ? <RoleField id={`${id}-role`} viewerId={viewerId} /> : null}
      <span className="row-actions">
        <button
          type="submit"
          className="btn-primary"
          disabled={create.isPending}
        >
          {create.isPending ? "Creating…" : "Create"}
        </button>
        <button
          type="button"
          className="btn-ghost"
          onClick={() => {
            onDone();
          }}
        >
          Cancel
        </button>
      </span>
    </form>
  );
}

function RoleField({
  id,
  viewerId,
}: Readonly<{ id: string; viewerId: string }>): ReactNode {
  const roles = useEveryRole(viewerId);
  const options = roles.data ?? [];
  const member = options.find((role) => role.name === "member");
  return (
    <div>
      <label htmlFor={id}>Role</label>
      <select
        // The usual role is chosen once the list arrives.
        key={member?.id ?? "none"}
        id={id}
        name="role"
        defaultValue={member?.id ?? ""}
      >
        <option value="">No role yet</option>
        {options.map((role) => (
          <option key={role.id} value={role.id}>
            {role.name}
          </option>
        ))}
      </select>
      {roles.isError ? (
        <p role="alert">
          The roles could not be loaded. You can add one later.
        </p>
      ) : null}
    </div>
  );
}
