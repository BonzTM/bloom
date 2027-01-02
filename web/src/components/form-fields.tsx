import { useRef, useState, type ReactNode, type RefObject } from "react";

type SavingForm = Readonly<{
  // This form is the one that saves. A page can share one save between its forms, and a
  // form that was opened meanwhile stays open to changes.
  isSaving: boolean;
  // Call it right before the form sends.
  hold: () => void;
  submit: Readonly<{
    ref: RefObject<HTMLButtonElement | null>;
    disabled: boolean;
    "aria-disabled": boolean;
  }>;
}>;

// A save can take half a minute. What is typed during it would be lost with the form, so
// the fields lock. A locked field loses the focus, so the button that sends takes it first
// and keeps it: it is not disabled for the browser, and the form ignores it.
export function useSavingForm(pending: boolean): SavingForm {
  const ref = useRef<HTMLButtonElement>(null);
  const [sent, setSent] = useState(false);
  const isSaving = pending && sent;
  return {
    isSaving,
    hold: () => {
      ref.current?.focus();
      setSent(true);
    },
    submit: { ref, disabled: pending && !sent, "aria-disabled": isSaving },
  };
}

// The fields of a form that lock together. Cancel stays outside.
export function FormFields({
  locked,
  children,
}: Readonly<{ locked: boolean; children: ReactNode }>): ReactNode {
  return (
    <fieldset role="presentation" className="form-fields" disabled={locked}>
      {children}
    </fieldset>
  );
}
