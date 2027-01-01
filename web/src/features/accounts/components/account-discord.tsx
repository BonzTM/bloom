import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import type { AdminAccount } from "../api/accounts-schemas.js";
import {
  useAccountChange,
  useAccountDiscordID,
} from "../hooks/accounts-queries.js";

const DISCORD_ID = /^[1-9][0-9]{16,19}$/;

// An operator sets the ID, because Bloom cannot check who owns it.
export function AccountDiscord({
  viewerId,
  account,
}: Readonly<{ viewerId: string; account: AdminAccount }>): ReactNode {
  const id = useId();
  const stored = useAccountDiscordID(viewerId, account.id);
  const change = useAccountChange<unknown>();
  const [draft, setDraft] = useState("");
  const [invalid, setInvalid] = useState(false);
  const error = invalid
    ? "Enter the user ID: 17 to 20 digits, not the name."
    : describeAuthorityError(
        change.error ?? stored.error,
        "The Discord ID could not be read or changed. Please try again.",
      );
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const value = draft.trim();
    const refused = !DISCORD_ID.test(value);
    setInvalid(refused);
    if (refused || change.isPending) {
      return;
    }
    change.mutate((api) => api.setDiscordID(account.id, value), {
      onSuccess: () => {
        setDraft("");
      },
    });
  }
  return (
    <section aria-labelledby={`${id}-heading`} className="card">
      <h2 id={`${id}-heading`}>Discord</h2>
      <p className="section-intro">
        Messages in the shared channel can mention this person. Bloom cannot
        check who owns an ID. A wrong one disturbs a stranger.
      </p>
      {stored.data === undefined ? null : (
        <p>
          {stored.data === "" ? "No Discord ID." : `Discord ID: ${stored.data}`}
        </p>
      )}
      <form aria-label="Discord ID" noValidate onSubmit={handleSubmit}>
        <div className="field">
          <label htmlFor={`${id}-discord`}>Discord user ID</label>
          <input
            id={`${id}-discord`}
            inputMode="numeric"
            autoComplete="off"
            maxLength={20}
            value={draft}
            aria-invalid={invalid}
            onChange={(event) => {
              setDraft(event.target.value);
            }}
          />
        </div>
        {error === undefined ? null : <p role="alert">{error}</p>}
        <div className="form-actions">
          <button type="submit" disabled={change.isPending}>
            Save Discord ID
          </button>
          {stored.data === undefined || stored.data === "" ? null : (
            <button
              type="button"
              className="btn-danger"
              disabled={change.isPending}
              onClick={() => {
                setInvalid(false);
                change.mutate((api) => api.removeDiscordID(account.id));
              }}
            >
              Remove Discord ID
            </button>
          )}
        </div>
      </form>
    </section>
  );
}
