import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { When } from "../../../components/when.js";
import { accessDenial } from "../../../lib/api/errors.js";
import { useSessionRecheck } from "../../auth/hooks/auth-queries.js";
import { LoadFailed } from "../../requests/components/list-states.js";
import type { OwnContact } from "../api/contact-schemas.js";
import { useContactChange, useOwnContact } from "../hooks/contact-queries.js";
import { describeContactError } from "./contact-errors.js";
import { ProblemContactChoice } from "./problem-contact-choice.js";

// Where messages to this person alone go. Nobody else can read it.
export function OwnContactCard({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const contact = useOwnContact(accountId);
  const denial = accessDenial(contact.error);
  useSessionRecheck(denial !== undefined, contact.errorUpdatedAt);
  return (
    <section aria-labelledby="contact-heading" className="card">
      <h2 id="contact-heading">Where to reach you</h2>
      {denial !== undefined ? (
        // What was loaded before must not stay on the screen.
        <AsyncStatus kind="alert">
          {denial === "forbidden"
            ? "You may not manage your contact."
            : "Your contact could not be loaded because your sign-in could not be confirmed."}
        </AsyncStatus>
      ) : contact.data !== undefined ? (
        <>
          <EmailContact accountId={accountId} contact={contact.data} />
          <DiscordContact accountId={accountId} id={contact.data.discord_id} />
          <ProblemContactChoice accountId={accountId} contact={contact.data} />
        </>
      ) : contact.isError ? (
        <LoadFailed noun="contact" onRetry={contact.refetch} />
      ) : (
        <AsyncStatus>Loading your contact…</AsyncStatus>
      )}
    </section>
  );
}

type EmailProps = Readonly<{ accountId: string; contact: OwnContact }>;

function EmailContact({ accountId, contact }: EmailProps): ReactNode {
  const id = useId();
  const change = useContactChange(accountId);
  const [address, setAddress] = useState("");
  const [sentTo, setSentTo] = useState("");
  const error = describeContactError(change.error);
  const known = contact.email !== "" || contact.pending_email !== "";
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const email = address.trim();
    if (change.isPending) {
      return;
    }
    setSentTo("");
    change.mutate((api) => api.enterEmail(email), {
      onSuccess: () => {
        setSentTo(email);
        setAddress("");
      },
    });
  }
  return (
    <form aria-label="Email address" noValidate onSubmit={handleSubmit}>
      <h3>Email</h3>
      <EmailState contact={contact} />
      {contact.email_available ? (
        <div className="field">
          <label htmlFor={`${id}-email`}>
            {known ? "New email address" : "Email address"}
          </label>
          <input
            id={`${id}-email`}
            type="email"
            autoComplete="email"
            maxLength={254}
            value={address}
            aria-invalid={error !== undefined}
            aria-describedby={`${id}-help`}
            onChange={(event) => {
              setAddress(event.target.value);
            }}
          />
          <p id={`${id}-help`} className="row-detail">
            Bloom sends a link to this address. Open it while you are signed in
            as this account.
          </p>
        </div>
      ) : (
        <p>
          Bloom cannot send email yet. An administrator can add an email
          channel.
        </p>
      )}
      {error === undefined ? null : <p role="alert">{error}</p>}
      <div className="form-actions">
        {contact.email_available ? (
          <button type="submit" disabled={change.isPending || address === ""}>
            {change.isPending ? "Working…" : "Send link"}
          </button>
        ) : null}
        {known ? (
          <button
            type="button"
            className="btn-danger"
            disabled={change.isPending}
            onClick={() => {
              setSentTo("");
              change.mutate((api) => api.removeEmail());
            }}
          >
            Remove email address
          </button>
        ) : null}
      </div>
      <p role="status">{sentTo === "" ? "" : `Link sent to ${sentTo}.`}</p>
    </form>
  );
}

function EmailState({ contact }: Readonly<{ contact: OwnContact }>): ReactNode {
  return (
    <>
      <p>
        {contact.email === "" ? (
          "No confirmed address."
        ) : (
          <>
            Messages to you go to <strong>{contact.email}</strong>.
          </>
        )}
      </p>
      {contact.pending_email === "" ? null : (
        <p>
          <strong>{contact.pending_email}</strong> waits for you to open its
          link.
          {contact.pending_expires_at === undefined ? null : (
            <>
              {" "}
              The link expires <When at={contact.pending_expires_at} />.
            </>
          )}
        </p>
      )}
    </>
  );
}

function DiscordContact({
  accountId,
  id,
}: Readonly<{ accountId: string; id: string }>): ReactNode {
  const change = useContactChange(accountId);
  const error = describeContactError(change.error);
  return (
    <>
      <h3>Discord</h3>
      {id === "" ? (
        <p>No Discord ID. An administrator can add yours.</p>
      ) : (
        <>
          <p>
            Messages in the shared Discord channel can mention{" "}
            <strong>{id}</strong>.
          </p>
          <button
            type="button"
            className="btn-danger"
            disabled={change.isPending}
            onClick={() => {
              change.mutate((api) => api.removeDiscordID());
            }}
          >
            Remove Discord ID
          </button>
        </>
      )}
      {error === undefined ? null : <p role="alert">{error}</p>}
    </>
  );
}
