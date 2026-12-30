import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import {
  publicUrlSchema,
  type MediaServer,
} from "../api/media-servers-schemas.js";
import { useSetPublicUrl } from "../hooks/media-servers-queries.js";

type PublicAddressProps = Readonly<{ server: MediaServer; accountId: string }>;

// The address people open to watch, when it differs from the one Bloom uses.
// Without it, only administrators get a "Watch on" link.
export function PublicAddress({
  server,
  accountId,
}: PublicAddressProps): ReactNode {
  const [editing, setEditing] = useState(false);
  const openRef = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);
  useEffect(() => {
    if (!editing && returnFocus.current) {
      returnFocus.current = false;
      openRef.current?.focus();
    }
  }, [editing]);
  if (editing) {
    return (
      <PublicAddressForm
        server={server}
        accountId={accountId}
        onDone={() => {
          returnFocus.current = true;
          setEditing(false);
        }}
      />
    );
  }
  return (
    <div className="public-address">
      <span className="row-detail">
        Public address:{" "}
        {server.public_url === "" ? (
          "not set"
        ) : (
          <code>{server.public_url}</code>
        )}
      </span>
      <button
        ref={openRef}
        type="button"
        className="btn-ghost"
        onClick={() => {
          setEditing(true);
        }}
      >
        {server.public_url === "" ? "Set" : "Change"}
        <span className="visually-hidden">
          {" "}
          the public address of {server.name}
        </span>
      </button>
    </div>
  );
}

function PublicAddressForm({
  server,
  accountId,
  onDone,
}: PublicAddressProps & Readonly<{ onDone: () => void }>): ReactNode {
  const formId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string | undefined>(undefined);
  const save = useSetPublicUrl(accountId);
  useEffect(() => {
    inputRef.current?.focus();
  }, []);
  const inputId = `${formId}-public_url`;
  const hintId = `${inputId}-hint`;
  return (
    <form
      className="public-address-form"
      aria-label={`Public address of ${server.name}`}
      noValidate
      aria-busy={save.isPending}
      onSubmit={(event) => {
        event.preventDefault();
        const parsed = publicUrlSchema.safeParse(inputRef.current?.value ?? "");
        if (!parsed.success) {
          setError(parsed.error.issues[0]?.message);
          inputRef.current?.focus();
          return;
        }
        setError(undefined);
        save.mutate(
          { id: server.id, publicUrl: parsed.data },
          { onSuccess: onDone },
        );
      }}
    >
      <label htmlFor={inputId}>Public address</label>
      <input
        ref={inputRef}
        id={inputId}
        type="url"
        inputMode="url"
        autoComplete="off"
        spellCheck={false}
        placeholder="https://watch.example.com"
        defaultValue={server.public_url}
        aria-invalid={error !== undefined}
        aria-describedby={`${hintId} ${fieldErrorId(formId, "public_url")}`}
      />
      <p id={hintId} className="field-hint">
        Where people open this server in a browser. Leave it empty to show watch
        links to administrators only.
      </p>
      <FieldError formId={formId} field="public_url" message={error} />
      {save.isError ? (
        <p role="alert">The public address could not be saved. Try again.</p>
      ) : null}
      <div className="form-actions">
        <button type="submit" className="btn-primary" disabled={save.isPending}>
          {save.isPending ? "Saving…" : "Save address"}
        </button>
        <button type="button" className="btn-ghost" onClick={onDone}>
          Cancel
        </button>
      </div>
    </form>
  );
}
