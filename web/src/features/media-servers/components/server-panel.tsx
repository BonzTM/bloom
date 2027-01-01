import { useEffect, useId, useRef, type ReactNode } from "react";

type ServerPanelProps = Readonly<{
  title: string;
  onClose: () => void;
  children: ReactNode;
}>;

// Settings of one server. Focus moves here when it opens, because it sits below
// the table whose button opened it.
export function ServerPanel({
  title,
  onClose,
  children,
}: ServerPanelProps): ReactNode {
  const headingId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  return (
    <section aria-labelledby={headingId} className="panel sign-in-settings">
      <div className="section-head">
        <h3 id={headingId} ref={heading} tabIndex={-1}>
          {title}
        </h3>
        <button type="button" className="btn-ghost" onClick={onClose}>
          Close
        </button>
      </div>
      {children}
    </section>
  );
}
