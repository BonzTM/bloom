import { useEffect, useId, useRef, type ReactNode } from "react";
import { NavIcon } from "../app/nav-icons.js";

type ModalDialogProps = Readonly<{
  title: string;
  closeLabel: string;
  onClose: () => void;
  children: ReactNode;
}>;

// A centered modal overlay backed by a native dialog element, so the browser
// traps focus inside, closes on Escape, and returns focus to the triggering
// control when unmounted.
export function ModalDialog({
  title,
  closeLabel,
  onClose,
  children,
}: ModalDialogProps): ReactNode {
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const element = dialog.current;
    const opener = document.activeElement;
    if (element !== null && !element.open) {
      element.showModal();
    }
    return () => {
      element?.close();
      const next =
        opener instanceof HTMLElement && opener.isConnected
          ? opener
          : document.querySelector("main");
      next?.focus({ preventScroll: true });
    };
  }, []);
  return (
    // Escape is handled by the dialog cancel event; click handles backdrop dismissal.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions
    <dialog
      ref={dialog}
      className="modal-dialog"
      aria-labelledby={id}
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) {
          onClose();
        }
      }}
    >
      <div className="modal-panel">
        <header className="modal-head">
          <h2 id={id}>{title}</h2>
          <button type="button" className="btn-ghost" onClick={onClose}>
            <NavIcon name="close" />
            <span className="visually-hidden">{closeLabel}</span>
          </button>
        </header>
        <div className="modal-body">{children}</div>
      </div>
    </dialog>
  );
}
