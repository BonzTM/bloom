import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { ConfirmPanel } from "../../../components/confirm-panel.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import {
  roleInputSchema,
  type PermissionEntry,
  type Role,
} from "../api/roles-schemas.js";
import {
  useDeleteRole,
  usePermissionCatalog,
  useSaveRole,
} from "../hooks/roles-queries.js";

export type RoleTask =
  | Readonly<{ kind: "create" }>
  | Readonly<{ kind: "edit" | "delete"; role: Role }>;

type RoleTaskPanelProps = Readonly<{
  task: RoleTask | null;
  // What the signed-in person may do, and so may give to a role.
  granted: readonly string[];
  onDone: (message: string) => void;
}>;

// The one change in progress above the table: create, edit, or delete.
export function RoleTaskPanel({
  task,
  granted,
  onDone,
}: RoleTaskPanelProps): ReactNode {
  if (task === null) {
    return null;
  }
  if (task.kind === "delete") {
    return <DeleteRole key={task.role.id} role={task.role} onDone={onDone} />;
  }
  const role = task.kind === "edit" ? task.role : undefined;
  return (
    <RoleForm
      key={role?.id ?? "new"}
      role={role}
      granted={granted}
      onDone={onDone}
    />
  );
}

function DeleteRole({
  role,
  onDone,
}: Readonly<{ role: Role; onDone: (message: string) => void }>): ReactNode {
  const remove = useDeleteRole();
  return (
    <ConfirmPanel
      title={`Delete ${role.name}?`}
      confirmLabel="Delete role"
      pending={remove.isPending}
      error={describeAuthorityError(
        remove.error,
        "The role could not be deleted. Please try again.",
      )}
      onConfirm={() => {
        remove.mutate(role.id, {
          onSuccess: () => {
            onDone(`${role.name} deleted.`);
          },
        });
      }}
      onCancel={() => {
        onDone("");
      }}
    >
      Everyone who holds this role loses its permissions at once. This cannot be
      undone.
    </ConfirmPanel>
  );
}

function RoleForm({
  role,
  granted,
  onDone,
}: Readonly<{
  role: Role | undefined;
  granted: readonly string[];
  onDone: (message: string) => void;
}>): ReactNode {
  const id = useId();
  const catalog = usePermissionCatalog();
  const save = useSaveRole(role?.id);
  const [errors, setErrors] = useState<Readonly<Record<string, string>>>({});
  const nameRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    nameRef.current?.focus();
  }, []);
  const title = role === undefined ? "Create a role" : `Edit ${role.name}`;
  const summary = describeAuthorityError(
    save.error,
    "The role could not be saved. Please try again.",
  );

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (save.isPending) {
      return;
    }
    const data = new FormData(event.currentTarget);
    const parsed = roleInputSchema.safeParse({
      name: data.get("name"),
      description: data.get("description"),
      permissions: data.getAll("permissions"),
    });
    if (!parsed.success) {
      setErrors(
        Object.fromEntries(
          parsed.error.issues.map((issue) => [
            String(issue.path[0]),
            issue.message,
          ]),
        ),
      );
      nameRef.current?.focus();
      return;
    }
    setErrors({});
    save.mutate(parsed.data, {
      onSuccess: (saved) => {
        onDone(`${saved.name} saved.`);
      },
    });
  }

  return (
    <form
      className="panel task-form"
      aria-labelledby={`${id}-title`}
      aria-busy={save.isPending}
      noValidate
      onSubmit={handleSubmit}
    >
      <h2 id={`${id}-title`}>{title}</h2>
      {summary === undefined ? null : <p role="alert">{summary}</p>}
      <div>
        <label htmlFor={`${id}-name`}>Name</label>
        <input
          ref={nameRef}
          id={`${id}-name`}
          name="name"
          defaultValue={role?.name}
          autoComplete="off"
          aria-invalid={errors.name !== undefined}
          aria-describedby={fieldErrorId(id, "name")}
        />
        <FieldError formId={id} field="name" message={errors.name} />
      </div>
      <div>
        <label htmlFor={`${id}-description`}>Description</label>
        <input
          id={`${id}-description`}
          name="description"
          defaultValue={role?.description}
          autoComplete="off"
          aria-invalid={errors.description !== undefined}
          aria-describedby={fieldErrorId(id, "description")}
        />
        <FieldError
          formId={id}
          field="description"
          message={errors.description}
        />
      </div>
      {catalog.status === "pending" ? (
        <AsyncStatus>Loading permissions…</AsyncStatus>
      ) : null}
      {catalog.status === "error" ? (
        <AsyncStatus kind="alert">
          The permissions could not be loaded. Close this form and try again.
        </AsyncStatus>
      ) : null}
      {catalog.data === undefined ? null : (
        <PermissionChoices
          catalog={catalog.data}
          selected={role?.permissions ?? []}
          granted={granted}
        />
      )}
      <span className="row-actions">
        <button
          type="submit"
          className="btn-primary"
          disabled={save.isPending || catalog.data === undefined}
        >
          {save.isPending ? "Saving…" : "Save role"}
        </button>
        <button
          type="button"
          className="btn-ghost"
          onClick={() => {
            onDone("");
          }}
        >
          Cancel
        </button>
      </span>
    </form>
  );
}

const MODULE_LABELS: Readonly<Record<string, string>> = {
  users: "People",
  requests: "Requests",
  stats: "Statistics",
  admin: "Administration",
  notifications: "Notifications",
};

// The catalog as checkboxes, one group for each area. A permission the person
// does not hold is shown but cannot be chosen: the server would refuse it.
function PermissionChoices({
  catalog,
  selected,
  granted,
}: Readonly<{
  catalog: readonly PermissionEntry[];
  selected: readonly string[];
  granted: readonly string[];
}>): ReactNode {
  const modules = [...new Set(catalog.map((entry) => entry.module))];
  return (
    <div className="permission-groups">
      {modules.map((module) => (
        <fieldset key={module}>
          <legend>{MODULE_LABELS[module] ?? module}</legend>
          {catalog
            .filter((entry) => entry.module === module)
            .map((entry) => (
              <label key={entry.id} className="choice choice-detailed">
                <input
                  type="checkbox"
                  name="permissions"
                  value={entry.id}
                  defaultChecked={selected.includes(entry.id)}
                  disabled={!granted.includes(entry.id)}
                />
                <span>
                  {entry.description === "" ? entry.id : entry.description}
                  <code className="row-detail">{entry.id}</code>
                </span>
              </label>
            ))}
        </fieldset>
      ))}
    </div>
  );
}
