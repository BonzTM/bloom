import { useEffect, useId, useRef, type ReactNode } from "react";

type ConfirmPanelProps = Readonly<{
  title: string;
  // What will happen, in one or two sentences.
  children: ReactNode;
  confirmLabel: string;
  pending: boolean;
  error?: string | undefined;
  danger?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}>;

// Asks before a change that is hard to take back and says what it does. Focus
// moves to the question, so a screen reader reads it before the buttons.
export function ConfirmPanel({
  title,
  children,
  confirmLabel,
  pending,
  error,
  danger = true,
  onConfirm,
  onCancel,
}: ConfirmPanelProps): ReactNode {
  const id = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  return (
    <section
      className="panel confirm-panel"
      aria-labelledby={`${id}-title`}
      aria-describedby={`${id}-text`}
    >
      <h3 id={`${id}-title`} ref={heading} tabIndex={-1}>
        {title}
      </h3>
      <p id={`${id}-text`}>{children}</p>
      {error === undefined ? null : <p role="alert">{error}</p>}
      <span className="row-actions">
        <button
          type="button"
          className={danger ? "btn-danger" : "btn-primary"}
          disabled={pending}
          onClick={onConfirm}
        >
          {pending ? "Working…" : confirmLabel}
        </button>
        <button
          type="button"
          className="btn-ghost"
          disabled={pending}
          onClick={onCancel}
        >
          Cancel
        </button>
      </span>
    </section>
  );
}
