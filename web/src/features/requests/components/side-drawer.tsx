import { useEffect, useId, useRef, type ReactNode } from "react";
import { NavIcon } from "../../../app/nav-icons.js";

type SideDrawerProps = Readonly<{
  title: string;
  onClose: () => void;
  children: ReactNode;
}>;

// A panel over the right edge of the page, the full width of a phone. It is
// a native modal dialog, so the browser holds the focus inside, closes it on
// Escape, and gives the focus back to the button that opened it. Mount it to
// open it.
export function SideDrawer({
  title,
  onClose,
  children,
}: SideDrawerProps): ReactNode {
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
      // The button may be gone, for one because its work is done.
      const next =
        opener instanceof HTMLElement && opener.isConnected
          ? opener
          : document.querySelector("main");
      next?.focus({ preventScroll: true });
    };
  }, []);
  return (
    // The dialog closes itself on Escape; the click only adds the backdrop.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions
    <dialog
      ref={dialog}
      className="side-drawer"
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
      <div className="side-drawer-panel">
        <header className="side-drawer-head">
          <h2 id={id}>{title}</h2>
          <button type="button" className="btn-ghost" onClick={onClose}>
            <NavIcon name="close" />
            <span className="visually-hidden">Close {title.toLowerCase()}</span>
          </button>
        </header>
        {children}
      </div>
    </dialog>
  );
}
