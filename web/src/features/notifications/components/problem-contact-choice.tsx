import { useId, useState, type ReactNode } from "react";
import type { OwnContact, ProblemContacts } from "../api/contact-schemas.js";
import { useContactChange } from "../hooks/contact-queries.js";
import { describeContactError } from "./contact-errors.js";

type Props = Readonly<{ accountId: string; contact: OwnContact }>;

// How a person hears that their report is resolved. A mention shows the whole
// channel who reported, so the text says that before they turn it on.
export function ProblemContactChoice({ accountId, contact }: Props): ReactNode {
  const change = useContactChange(accountId);
  const [wanted, setWanted] = useState<ProblemContacts>(contact);
  const error = describeContactError(change.error);
  const shown = change.isPending ? wanted : contact;
  function choose(part: Partial<ProblemContacts>): void {
    // Disabling a box while it saves would take the focus away.
    if (change.isPending) {
      return;
    }
    const next = {
      problem_emails: contact.problem_emails,
      problem_mentions: contact.problem_mentions,
      ...part,
    };
    setWanted(next);
    change.mutate((api) => api.setProblemContacts(next));
  }
  return (
    <>
      <h3>When your problem report is resolved</h3>
      <Choice
        label="Send me an email"
        checked={shown.problem_emails}
        onChange={(checked) => {
          choose({ problem_emails: checked });
        }}
      >
        Your emails about requests do not depend on this.
        {contact.email === "" ? " This needs a confirmed email address." : ""}
      </Choice>
      <Choice
        label="Mention me on Discord"
        checked={shown.problem_mentions}
        onChange={(checked) => {
          choose({ problem_mentions: checked });
        }}
      >
        Everybody in the shared channel then sees that you reported the problem,
        and for which title. They do not see what you wrote.
        {contact.discord_id === "" ? " This needs a Discord ID." : ""}
      </Choice>
      {error === undefined ? null : <p role="alert">{error}</p>}
      <p role="status">{change.isSuccess ? "Your choice is saved." : ""}</p>
    </>
  );
}

function Choice({
  label,
  checked,
  children,
  onChange,
}: Readonly<{
  label: string;
  checked: boolean;
  children: ReactNode;
  onChange: (checked: boolean) => void;
}>): ReactNode {
  const id = useId();
  return (
    <label className="choice choice-detailed" htmlFor={id}>
      <input
        id={id}
        type="checkbox"
        checked={checked}
        onChange={(event) => {
          onChange(event.target.checked);
        }}
      />
      <span>
        {label}
        <span className="row-detail">{children}</span>
      </span>
    </label>
  );
}
