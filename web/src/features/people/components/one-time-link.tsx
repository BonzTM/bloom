import { useEffect, useRef, useState, type ReactNode } from "react";

type OneTimeLinkProps = Readonly<{
  heading: string;
  children: ReactNode;
  // What the text is: a link, or an API key.
  what?: "link" | "key";
  link: string;
  onDismiss: () => void;
}>;

type CopyState = "idle" | "copied" | "failed";

const COPY_MESSAGES = {
  link: {
    idle: "",
    copied: "Link copied.",
    failed: "Copying failed. Select the link and copy it by hand.",
  },
  key: {
    idle: "",
    copied: "Key copied.",
    failed: "Copying failed. Select the key and copy it by hand.",
  },
} as const satisfies Record<string, Record<CopyState, string>>;

// The one time a secret link or key is visible. Focus lands on it so a keyboard user
// finds it at once; dismissing it drops the code from the page.
export function OneTimeLink({
  heading,
  children,
  what = "link",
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
          {`Copy ${what}`}
        </button>
        <button type="button" onClick={onDismiss}>
          Dismiss
        </button>
      </div>
      <p role="status">{COPY_MESSAGES[what][copy]}</p>
    </section>
  );
}
