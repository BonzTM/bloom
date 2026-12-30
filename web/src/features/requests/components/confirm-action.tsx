import { useEffect, useRef, useState, type ReactNode } from "react";

type ConfirmActionProps = Readonly<{
  // "Delete record", "Confirm delete", "Keep record".
  action: string;
  confirm: string;
  dismiss: string;
  // What will happen, shown before the person confirms.
  consequence: string;
  // The title the action is about, read after each label.
  subject: string;
  busy: boolean;
  busyLabel: string;
  onConfirm: () => void;
}>;

// A destructive action in a row: it says what it will do, then asks. Focus
// follows the question and comes back to the first control when dismissed.
export function ConfirmAction({
  action,
  confirm,
  dismiss,
  consequence,
  subject,
  busy,
  busyLabel,
  onConfirm,
}: ConfirmActionProps): ReactNode {
  const [open, setOpen] = useState(false);
  const openRef = useRef<HTMLButtonElement>(null);
  const confirmRef = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);
  useEffect(() => {
    if (open) {
      confirmRef.current?.focus();
    } else if (returnFocus.current) {
      returnFocus.current = false;
      openRef.current?.focus();
    }
  }, [open]);
  if (busy) {
    return <span role="status">{busyLabel}</span>;
  }
  const about = <span className="visually-hidden"> {subject}</span>;
  if (!open) {
    return (
      <button
        ref={openRef}
        type="button"
        className="btn-ghost"
        onClick={() => {
          setOpen(true);
        }}
      >
        {action}
        {about}
      </button>
    );
  }
  return (
    <span className="confirm-action" role="group" aria-label={consequence}>
      <span className="row-detail" aria-hidden="true">
        {consequence}
      </span>
      <span className="confirm-remove">
        <button
          ref={confirmRef}
          type="button"
          className="btn-danger"
          onClick={() => {
            setOpen(false);
            onConfirm();
          }}
        >
          {confirm}
          {about}
        </button>
        <button
          type="button"
          className="btn-ghost"
          onClick={() => {
            returnFocus.current = true;
            setOpen(false);
          }}
        >
          {dismiss}
          {about}
        </button>
      </span>
    </span>
  );
}
