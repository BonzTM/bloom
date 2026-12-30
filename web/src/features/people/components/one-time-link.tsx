import { useEffect, useRef, useState, type ReactNode } from "react";

type OneTimeLinkProps = Readonly<{
  heading: string;
  children: ReactNode;
  link: string;
  onDismiss: () => void;
}>;

type CopyState = "idle" | "copied" | "failed";

const COPY_MESSAGES: Readonly<Record<CopyState, string>> = {
  idle: "",
  copied: "Link copied.",
  failed: "Copying failed. Select the link and copy it by hand.",
};

// The one time a secret link is visible. Focus lands on it so a keyboard user
// finds it at once; dismissing it drops the code from the page.
export function OneTimeLink({
  heading,
  children,
  link,
  onDismiss,
}: OneTimeLinkProps): ReactNode {
  const headingRef = useRef<HTMLHeadingElement>(null);
  const [copy, setCopy] = useState<CopyState>("idle");
  useEffect(() => {
    headingRef.current?.focus();
  }, []);

  async function copyLink(): Promise<void> {
    try {
      await navigator.clipboard.writeText(link);
      setCopy("copied");
    } catch {
      setCopy("failed");
    }
  }

  return (
    <section className="invite-link" aria-label={heading}>
      <h3 tabIndex={-1} ref={headingRef}>
        {heading}
      </h3>
      {children}
      <div className="invite-link-actions">
        <button
          type="button"
          onClick={() => {
            void copyLink();
          }}
        >
          Copy link
        </button>
        <button type="button" onClick={onDismiss}>
          Dismiss
        </button>
      </div>
      <p role="status">{COPY_MESSAGES[copy]}</p>
    </section>
  );
}
