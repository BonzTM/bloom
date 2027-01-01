import {
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { CreatePanel } from "../../../components/create-flow.js";
import { ConfirmPanel } from "../../../components/confirm-panel.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { permissions } from "../../auth/permissions.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import {
  roleInputSchema,
  type PermissionEntry,
  type Role,
} from "../api/roles-schemas.js";
import {
  usePermissionCatalog,
  type useDeleteRole,
  type useSaveRole,
} from "../hooks/roles-queries.js";

export type RoleTask = Readonly<{ kind: "edit" | "delete"; role: Role }>;

type RoleTaskPanelProps = Readonly<{
  // The role to change; without one the panel creates a role.
  task: RoleTask | undefined;
  // What the signed-in person may do, and so may give to a role.
  granted: readonly string[];
  save: ReturnType<typeof useSaveRole>;
  remove: ReturnType<typeof useDeleteRole>;
  onDone: (message: string) => void;
  onCancel: () => void;
}>;

// The one change in progress above the table: create, edit, or delete.
export function RoleTaskPanel({
  task,
  granted,
  save,
  remove,
  onDone,
  onCancel,
}: RoleTaskPanelProps): ReactNode {
  if (task?.kind === "delete") {
    return (
      <DeleteRole
        role={task.role}
        remove={remove}
        onDone={onDone}
        onCancel={onCancel}
      />
    );
  }
  const title = task === undefined ? "Create a role" : `Edit ${task.role.name}`;
  return (
    <CreatePanel heading={title}>
      <RoleForm
        title={title}
        role={task?.role}
        granted={granted}
        save={save}
        onDone={onDone}
        onCancel={onCancel}
      />
    </CreatePanel>
  );
}

function DeleteRole({
  role,
  remove,
  onDone,
  onCancel,
}: Readonly<{
  role: Role;
  remove: ReturnType<typeof useDeleteRole>;
  onDone: (message: string) => void;
  onCancel: () => void;
}>): ReactNode {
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
      onCancel={onCancel}
    >
      Everyone who holds this role loses its permissions at once. This cannot be
      undone.
    </ConfirmPanel>
  );
}

function RoleForm({
  title,
  role,
  granted,
  save,
  onDone,
  onCancel,
}: Readonly<{
  title: string;
  save: ReturnType<typeof useSaveRole>;
  role: Role | undefined;
  granted: readonly string[];
  onDone: (message: string) => void;
  onCancel: () => void;
}>): ReactNode {
  const id = useId();
  const catalog = usePermissionCatalog();
  const [errors, setErrors] = useState<Readonly<Record<string, string>>>({});
  const nameRef = useRef<HTMLInputElement>(null);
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
    save.mutate(
      { id: role?.id, input: parsed.data },
      {
        onSuccess: (saved) => {
          onDone(`${saved.name} saved.`);
        },
      },
    );
  }

  return (
    <form
      className="task-form"
      aria-label={title}
      aria-busy={save.isPending}
      noValidate
      onSubmit={handleSubmit}
    >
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
          selected={role?.permissions ?? NEW_ROLE_PERMISSIONS}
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
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </span>
    </form>
  );
}

const MODULE_LABELS: Readonly<Record<string, string>> = {
  users: "People",
  requests: "Requests",
  reports: "Problem reports",
  stats: "Statistics",
  admin: "Administration",
  notifications: "Notifications",
  account: "Own account",
};

// People expect to manage their own account, so a new role starts with it.
const NEW_ROLE_PERMISSIONS: readonly string[] = [permissions.accountManageOwn];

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
          {module === "account" ? (
            <p className="field-hint">
              Without this, people who hold only this role cannot change their
              password, end their sessions, or link a media user. An
              administrator has to do it for them.
            </p>
          ) : null}
        </fieldset>
      ))}
    </div>
  );
}
