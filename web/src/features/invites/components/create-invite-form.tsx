import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { localDay } from "../../../lib/day.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import type {
  LibraryAccess,
  LibraryChoice,
} from "../../people/api/people-schemas.js";
import { LibraryPicker } from "../../people/components/library-picker.js";
import { LimitsFields } from "../../people/components/limits-fields.js";
import type { CreateInviteRequest, Invite } from "../api/invites-schemas.js";
import {
  EXPIRY_CHOICES,
  firstInvalidField,
  readCreateInviteInput,
  type CreateInviteField,
  type CreateInviteFieldErrors,
} from "./create-invite-input.js";
import { describeCreateInviteError } from "./invite-errors.js";

export type ServerChoice = Readonly<{ id: string; name: string }>;

// What the chosen server's libraries are, as far as the page knows.
export type LibrariesState = Readonly<{
  choices: readonly LibraryChoice[] | undefined;
  failed: boolean;
  onRetry: () => void;
}>;

type CreateInviteFormProps = Readonly<{
  servers: readonly ServerChoice[];
  serverId: string;
  onServer: (serverId: string) => void;
  libraries: LibrariesState;
  // The invite this one starts from, when it is a duplicate.
  template: Invite | undefined;
  pending: boolean;
  serverError: unknown;
  now: () => Date;
  onSubmit: (input: CreateInviteRequest) => void;
  onCancel: () => void;
}>;

const NO_LIMITS = {
  allow_downloads: true,
  allow_live_tv: true,
  max_active_sessions: 0,
  remote_bitrate_limit: 0,
} as const;

// Uncontrolled except for the server, which decides the libraries: the
// browser keeps the typed values, so a rejected submit never loses input. The
// route remounts the form for each new invite.
export function CreateInviteForm({
  servers,
  serverId,
  onServer,
  libraries,
  template,
  pending,
  serverError,
  now,
  onSubmit,
  onCancel,
}: CreateInviteFormProps): ReactNode {
  const formId = useId();
  const formRef = useRef<HTMLFormElement>(null);
  const summaryRef = useRef<HTMLParagraphElement>(null);
  const [errors, setErrors] = useState<CreateInviteFieldErrors>({});
  const [customExpiry, setCustomExpiry] = useState(false);
  const summary = describeCreateInviteError(serverError);

  useEffect(() => {
    if (summary !== undefined) {
      summaryRef.current?.focus();
    }
  }, [summary]);

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const result = readCreateInviteInput(
      new FormData(event.currentTarget),
      now(),
    );
    if (result.errors !== undefined) {
      setErrors(result.errors);
      focusField(formRef.current, firstInvalidField(result.errors));
      return;
    }
    setErrors({});
    onSubmit(result.input);
  }

  const summaryId = `${formId}-summary`;
  return (
    <form
      ref={formRef}
      className="invite-form"
      onSubmit={handleSubmit}
      aria-label="Create an invite"
      noValidate
      aria-busy={pending}
      aria-describedby={summary === undefined ? undefined : summaryId}
    >
      {summary === undefined ? null : (
        <p
          id={summaryId}
          className="invite-form-wide"
          role="alert"
          tabIndex={-1}
          ref={summaryRef}
        >
          {summary}
        </p>
      )}
      <div>
        <label htmlFor={`${formId}-media_server_id`}>Media server</label>
        <select
          id={`${formId}-media_server_id`}
          name="media_server_id"
          required
          value={serverId}
          onChange={(event) => {
            onServer(event.currentTarget.value);
          }}
          aria-invalid={errors.media_server_id !== undefined}
          aria-describedby={fieldErrorId(formId, "media_server_id")}
        >
          <option value="">Choose a server</option>
          {servers.map((server) => (
            <option key={server.id} value={server.id}>
              {server.name}
            </option>
          ))}
        </select>
        <FieldError
          formId={formId}
          field="media_server_id"
          message={errors.media_server_id}
        />
      </div>
      <TextField
        formId={formId}
        name="label"
        label="Label"
        initial={template?.label}
        error={errors.label}
      />
      <div>
        <label htmlFor={`${formId}-expiry`}>Expires</label>
        <select
          id={`${formId}-expiry`}
          name="expiry"
          defaultValue={
            template !== undefined && template.expires_at === undefined
              ? "never"
              : "week"
          }
          onChange={(event) => {
            setCustomExpiry(event.currentTarget.value === "custom");
          }}
          aria-invalid={errors.expiry !== undefined}
          aria-describedby={fieldErrorId(formId, "expiry")}
        >
          {EXPIRY_CHOICES.map((choice) => (
            <option key={choice.value} value={choice.value}>
              {choice.label}
            </option>
          ))}
        </select>
        <FieldError formId={formId} field="expiry" message={errors.expiry} />
        {customExpiry ? (
          <TextField
            formId={formId}
            name="expiry_day"
            label="Last day the invite works"
            type="date"
            min={localDay(now())}
            error={errors.expiry_day}
          />
        ) : null}
      </div>
      <TextField
        formId={formId}
        name="max_uses"
        label="Use limit"
        placeholder="No limit"
        numeric
        initial={template?.max_uses?.toString()}
        error={errors.max_uses}
      />
      <TextField
        formId={formId}
        name="account_days"
        label="Days of access after signup"
        hint="The new user is disabled after that many days."
        placeholder="No end"
        numeric
        initial={template?.account_duration_days?.toString()}
        error={errors.account_days}
      />
      <div className="invite-form-wide">
        <Libraries
          serverId={serverId}
          libraries={libraries}
          initial={templateLibraries(template, serverId)}
        />
        <FieldError
          formId={formId}
          field="libraries"
          message={errors.libraries}
        />
      </div>
      <div className="invite-form-wide">
        <LimitsFields
          formId={formId}
          initial={{
            allow_downloads:
              template?.allow_downloads ?? NO_LIMITS.allow_downloads,
            allow_live_tv: template?.allow_live_tv ?? NO_LIMITS.allow_live_tv,
            max_active_sessions:
              template?.max_active_sessions ?? NO_LIMITS.max_active_sessions,
            remote_bitrate_limit:
              template?.remote_bitrate_limit ?? NO_LIMITS.remote_bitrate_limit,
          }}
          errors={errors}
        />
      </div>
      <div className="form-actions invite-form-wide">
        <button type="submit" className="btn-primary" disabled={pending}>
          {pending ? "Creating…" : "Create invite"}
        </button>
        <button
          type="button"
          className="btn-ghost"
          disabled={pending}
          onClick={onCancel}
        >
          Cancel
        </button>
      </div>
      <p role="status">{pending ? "Creating the invite." : ""}</p>
    </form>
  );
}

// A duplicate keeps its libraries only on the server they belong to.
function templateLibraries(
  template: Invite | undefined,
  serverId: string,
): LibraryAccess {
  if (
    template?.media_server_id !== serverId ||
    template.library_ids.length === 0
  ) {
    return { all: true, library_ids: [] };
  }
  return { all: false, library_ids: template.library_ids.map(compactId) };
}

// Media servers spell the same library id with and without hyphens.
function compactId(id: string): string {
  return /^[0-9a-f-]{36}$/iu.test(id)
    ? id.replaceAll("-", "").toLowerCase()
    : id;
}

type LibrariesProps = Readonly<{
  serverId: string;
  libraries: LibrariesState;
  initial: LibraryAccess;
}>;

function Libraries({
  serverId,
  libraries,
  initial,
}: LibrariesProps): ReactNode {
  if (serverId === "") {
    return <p className="field-hint">Choose a server to pick its libraries.</p>;
  }
  if (libraries.choices !== undefined) {
    return (
      <LibraryPicker
        key={serverId}
        libraries={libraries.choices}
        initial={initial}
      />
    );
  }
  if (!libraries.failed) {
    return <AsyncStatus>Loading libraries…</AsyncStatus>;
  }
  return (
    <>
      <AsyncStatus kind="alert">
        The libraries on this server could not be loaded, so no invite can be
        created for it yet.
      </AsyncStatus>
      <button type="button" onClick={libraries.onRetry}>
        Retry
      </button>
    </>
  );
}

type TextFieldProps = Readonly<{
  formId: string;
  name: CreateInviteField;
  label: string;
  error: string | undefined;
  hint?: string;
  type?: "text" | "date";
  min?: string;
  numeric?: boolean;
  placeholder?: string;
  initial?: string | undefined;
}>;

function TextField({
  formId,
  name,
  label,
  error,
  hint,
  type = "text",
  min,
  numeric = false,
  placeholder,
  initial = "",
}: TextFieldProps): ReactNode {
  const id = `${formId}-${name}`;
  const errorId = fieldErrorId(formId, name);
  return (
    <div>
      <label htmlFor={id}>{label}</label>
      <input
        id={id}
        name={name}
        type={type}
        min={min}
        inputMode={numeric ? "numeric" : undefined}
        autoComplete="off"
        placeholder={placeholder}
        defaultValue={initial}
        aria-invalid={error !== undefined}
        aria-describedby={
          hint === undefined ? errorId : `${id}-hint ${errorId}`
        }
      />
      {hint === undefined ? null : (
        <p id={`${id}-hint`} className="field-hint">
          {hint}
        </p>
      )}
      <FieldError formId={formId} field={name} message={error} />
    </div>
  );
}

// Fields carry their own names, except the libraries: their group starts at
// the scope choice.
function focusField(
  form: HTMLFormElement | null,
  field: CreateInviteField | undefined,
): void {
  if (form === null || field === undefined) {
    return;
  }
  const name = field === "libraries" ? "library_scope" : field;
  form
    .querySelector<HTMLElement>(
      field === "libraries" ? `[name="${name}"]:checked` : `[name="${name}"]`,
    )
    ?.focus();
}
