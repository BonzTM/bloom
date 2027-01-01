import { useId, useState, type ReactNode } from "react";
import type { OwnContact } from "../api/contact-schemas.js";
import { useContactChange } from "../hooks/contact-queries.js";
import { describeContactError } from "./contact-errors.js";

type Props = Readonly<{ accountId: string; contact: OwnContact }>;

// A mention shows the whole channel who reported, so the person decides, and the
// text says so before they do.
export function ProblemMentionChoice({ accountId, contact }: Props): ReactNode {
  const id = useId();
  const change = useContactChange(accountId);
  const [wanted, setWanted] = useState(false);
  const error = describeContactError(change.error);
  return (
    <>
      <label className="choice choice-detailed" htmlFor={id}>
        <input
          id={id}
          type="checkbox"
          checked={change.isPending ? wanted : contact.problem_mentions}
          onChange={(event) => {
            const enabled = event.target.checked;
            // Disabling the box while it saves would take the focus away.
            if (change.isPending) {
              return;
            }
            setWanted(enabled);
            change.mutate((api) => api.setProblemMentions(enabled));
          }}
        />
        <span>
          Mention me on Discord when my problem report is resolved
          <span className="row-detail">
            Everybody in that channel then sees that you reported the problem,
            and for which title. They do not see what you wrote.
            {contact.discord_id === "" ? " This needs a Discord ID." : ""}
          </span>
        </span>
      </label>
      {error === undefined ? null : <p role="alert">{error}</p>}
      <p role="status">{change.isSuccess ? "Your choice is saved." : ""}</p>
    </>
  );
}
