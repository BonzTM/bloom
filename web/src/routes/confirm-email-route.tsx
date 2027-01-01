import type { ReactNode } from "react";
import { Link, useParams } from "react-router-dom";
import { useSession } from "../features/auth/hooks/auth-queries.js";
import { CONFIRM_CODE_PATTERN } from "../features/notifications/api/contact-schemas.js";
import { describeContactError } from "../features/notifications/components/contact-errors.js";
import { useContactChange } from "../features/notifications/hooks/contact-queries.js";
import { ApiError } from "../lib/api/errors.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// The page that a confirmation link opens. Nothing happens until the person
// presses the button, because mail programs open links on their own.
export default function ConfirmEmailRoute(): ReactNode {
  usePageTitle(pageTitle("Confirm your address"));
  const { code = "" } = useParams();
  const session = useSession().data;
  if (session == null) {
    return null;
  }
  return CONFIRM_CODE_PATTERN.test(code) ? (
    <ConfirmPage
      key={code}
      code={code}
      accountId={session.account.id}
      username={session.account.username}
    />
  ) : (
    <Unavailable />
  );
}

function ConfirmPage({
  code,
  accountId,
  username,
}: Readonly<{ code: string; accountId: string; username: string }>): ReactNode {
  const change = useContactChange(accountId);
  if (change.error instanceof ApiError && change.error.status === 404) {
    return <Unavailable />;
  }
  if (change.isSuccess) {
    return (
      <div className="narrow">
        <h1>Your address is confirmed</h1>
        <p role="status">Bloom can now send you your own messages.</p>
        <p>
          <Link to="/notifications">Choose what Bloom tells you about</Link>
        </p>
      </div>
    );
  }
  const error = describeContactError(change.error);
  return (
    <div className="narrow">
      <h1>Confirm your address</h1>
      <p>
        You are signed in as <strong>{username}</strong>. Messages for this
        account will go to the address that got the link.
      </p>
      {error === undefined ? null : <p role="alert">{error}</p>}
      <button
        type="button"
        className="btn-primary"
        disabled={change.isPending}
        onClick={() => {
          change.mutate((api) => api.confirmEmail(code));
        }}
      >
        {change.isPending ? "Confirming…" : "Confirm address"}
      </button>
    </div>
  );
}

function Unavailable(): ReactNode {
  return (
    <div className="narrow">
      <h1>Link not available</h1>
      <p role="alert">
        This link is not valid, has expired, was already used, or belongs to
        another account.
      </p>
      <p>
        <Link to="/notifications">Send a new link</Link>
      </p>
    </div>
  );
}
