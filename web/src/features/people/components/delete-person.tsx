import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import { ActionFailed } from "../../requests/components/list-states.js";

type DeletePersonProps = Readonly<{
  name: string;
  serverName: string;
  pending: boolean;
  failure: string | undefined;
  onDelete: () => void;
}>;

// Deleting cannot be undone, so it takes the person's name, typed.
export function DeletePerson({
  name,
  serverName,
  pending,
  failure,
  onDelete,
}: DeletePersonProps): ReactNode {
  const formId = useId();
  const openRef = useRef<HTMLButtonElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const returnFocus = useRef(false);
  const [open, setOpen] = useState(false);
  const [mismatch, setMismatch] = useState(false);
  useEffect(() => {
    if (open) {
      inputRef.current?.focus();
    } else if (returnFocus.current) {
      returnFocus.current = false;
      openRef.current?.focus();
    }
  }, [open]);

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    if (inputRef.current?.value.trim() !== name) {
      setMismatch(true);
      inputRef.current?.focus();
      return;
    }
    setMismatch(false);
    onDelete();
  }

  return (
    <>
      <p>
        This removes {name} from {serverName} with their watch progress and
        settings there. It cannot be undone. Statistics in Bloom stay.
      </p>
      <ActionFailed summary={failure} />
      {open ? (
        <form
          onSubmit={handleSubmit}
          aria-label={`Delete ${name}`}
          noValidate
          aria-busy={pending}
        >
          <div>
            <label htmlFor={`${formId}-name`}>Type {name} to confirm</label>
            <input
              ref={inputRef}
              id={`${formId}-name`}
              type="text"
              autoComplete="off"
              spellCheck={false}
              aria-invalid={mismatch}
              aria-describedby={fieldErrorId(formId, "name")}
            />
            <FieldError
              formId={formId}
              field="name"
              message={mismatch ? "The name does not match." : undefined}
            />
          </div>
          <div className="form-actions">
            <button type="submit" className="btn-danger" disabled={pending}>
              {pending ? "Deleting…" : `Delete ${name} for good`}
            </button>
            <button
              type="button"
              className="btn-ghost"
              disabled={pending}
              onClick={() => {
                returnFocus.current = true;
                setMismatch(false);
                setOpen(false);
              }}
            >
              Keep {name}
            </button>
          </div>
        </form>
      ) : (
        <button
          ref={openRef}
          type="button"
          className="btn-danger"
          onClick={() => {
            setOpen(true);
          }}
        >
          Delete {name}
        </button>
      )}
    </>
  );
}
