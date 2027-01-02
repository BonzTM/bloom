import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { flushSync } from "react-dom";

// The one way to make something from a list page: the list comes first, one
// button opens the form above it, and the form goes away when it is done.
// `subject` is what the form starts from, such as the row being edited.
export type CreateFlow<Subject> = Readonly<{
  // Set while the form is open; the key is new for each opening.
  draft: Readonly<{ key: number; subject: Subject | undefined }> | undefined;
  note: string;
  buttonId: string;
  open: (subject?: Subject) => void;
  // Closes without a result; focus goes back to what opened the form.
  cancel: () => void;
  // Says the result where the form was, and closes the form it belongs to. A
  // form opened since then, while the first was still saving, stays open.
  finish: (note: string) => void;
}>;

// What the form sends. Opening the form clears the last answer, but a save
// still running keeps its state: forgetting it would make the form look ready
// while the next save is dropped.
type Sending = Readonly<{ isPending: boolean; reset: () => void }>;

export function clearAnswer({ isPending, reset }: Sending): void {
  if (!isPending) {
    reset();
  }
}

export function useCreateFlow<Subject = never>(
  sending: Sending,
): CreateFlow<Subject> {
  const { isPending, reset } = sending;
  const [draft, setDraft] = useState<CreateFlow<Subject>["draft"]>();
  const [note, setNote] = useState("");
  const buttonId = useId();
  const opener = useRef<HTMLElement | null>(null);
  const openings = useRef(0);

  const open = useCallback(
    (subject?: Subject) => {
      const active = document.activeElement;
      opener.current = active instanceof HTMLElement ? active : null;
      openings.current += 1;
      setNote("");
      setDraft({ key: openings.current, subject });
      clearAnswer({ isPending, reset });
    },
    [isPending, reset],
  );
  const cancel = useCallback(() => {
    // At once, because what opened the form can be hidden while it is open.
    flushSync(() => {
      setDraft(undefined);
    });
    const target = opener.current;
    (target?.isConnected === true
      ? target
      : document.getElementById(buttonId)
    )?.focus();
  }, [buttonId]);
  const key = draft?.key;
  const finish = useCallback(
    (text: string) => {
      setDraft((current) => (current?.key === key ? undefined : current));
      setNote(text);
    },
    [key],
  );
  return { draft, note, buttonId, open, cancel, finish };
}

export function CreateButton<Subject>({
  flow,
  children,
}: Readonly<{ flow: CreateFlow<Subject>; children: string }>): ReactNode {
  return (
    <button
      id={flow.buttonId}
      type="button"
      className="btn-primary"
      aria-expanded={flow.draft !== undefined}
      onClick={() => {
        flow.open();
      }}
    >
      {children}
    </button>
  );
}

// A page's title, one sentence about it, and at most one thing to do.
export function PageHead({
  title,
  intro,
  action,
}: Readonly<{
  title: string;
  intro?: ReactNode;
  action?: ReactNode;
}>): ReactNode {
  return (
    <>
      <div className="page-head">
        <h1>{title}</h1>
        {action}
      </div>
      {intro === undefined ? null : <p className="page-intro">{intro}</p>}
    </>
  );
}

// The open form. It may open far above the row that asked for it, so focus
// brings the reader and the view to its heading.
export function CreatePanel({
  heading,
  children,
}: Readonly<{ heading: string; children: ReactNode }>): ReactNode {
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    headingRef.current?.focus();
  }, []);
  return (
    <section aria-label={heading} className="card panel">
      <h2 tabIndex={-1} ref={headingRef}>
        {heading}
      </h2>
      {children}
    </section>
  );
}

// What came of the form, said where it was. The form took the focus with it,
// so the outcome receives it, unless another form is open by then.
export function CreateNote<Subject>({
  flow,
}: Readonly<{ flow: CreateFlow<Subject> }>): ReactNode {
  const ref = useRef<HTMLParagraphElement>(null);
  const { note } = flow;
  const isOpen = flow.draft !== undefined;
  const openRef = useRef(isOpen);
  useEffect(() => {
    openRef.current = isOpen;
  }, [isOpen]);
  useEffect(() => {
    if (note !== "" && !openRef.current) {
      ref.current?.focus();
    }
  }, [note]);
  return (
    <p ref={ref} role="status" tabIndex={-1} className="create-note">
      {note}
    </p>
  );
}

// A list with nothing in it says why that matters and holds the button that
// changes it.
export function EmptyState({
  children,
  action,
}: Readonly<{ children: ReactNode; action?: ReactNode }>): ReactNode {
  return (
    <div className="empty-state">
      <p>{children}</p>
      {action}
    </div>
  );
}
