import { useId, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { useAccountChange, useOwnSessions } from "../hooks/accounts-queries.js";
import { browserLabel } from "./account-format.js";

// Where the person is signed in, with a way to end each other session.
export function OwnSessions({
  viewerId,
}: Readonly<{ viewerId: string }>): ReactNode {
  const id = useId();
  const sessions = useOwnSessions(viewerId);
  const end = useAccountChange();
  const error = describeAuthorityError(
    end.error,
    "The session could not be ended. Please try again.",
  );
  const items = sessions.data ?? [];
  return (
    <section aria-labelledby={`${id}-heading`} className="card">
      <h2 id={`${id}-heading`}>Where you are signed in</h2>
      {error === undefined ? null : <p role="alert">{error}</p>}
      {sessions.status === "pending" ? (
        <AsyncStatus>Loading your sessions…</AsyncStatus>
      ) : null}
      {sessions.status === "error" ? (
        <>
          <AsyncStatus kind="alert">
            Your sessions could not be loaded.
          </AsyncStatus>
          <button
            type="button"
            onClick={() => {
              void sessions.refetch();
            }}
          >
            Retry
          </button>
        </>
      ) : null}
      <ul className="entry-list">
        {items.map((session) => (
          <li key={session.id}>
            <span>
              {browserLabel(session.user_agent)}
              <span className="row-detail">
                {session.current ? "This browser" : null}
                {session.current && session.started_at !== undefined
                  ? ", "
                  : null}
                {session.started_at === undefined ? null : (
                  <>
                    signed in{" "}
                    <time dateTime={session.started_at}>
                      {new Date(session.started_at).toLocaleString()}
                    </time>
                  </>
                )}
              </span>
            </span>
            {session.current ? null : (
              <button
                type="button"
                disabled={end.isPending}
                onClick={() => {
                  end.mutate((api) => api.endSession(session.id));
                }}
              >
                Sign out
                <span className="visually-hidden">
                  {" "}
                  {browserLabel(session.user_agent)}
                </span>
              </button>
            )}
          </li>
        ))}
      </ul>
      {sessions.status === "success" ? (
        <p>
          A browser that has not used Bloom since the last update appears here
          after its next visit. Signing out everywhere else ends its session
          too.
        </p>
      ) : null}
      {sessions.status === "success" ? (
        <button
          type="button"
          disabled={end.isPending}
          onClick={() => {
            end.mutate((api) => api.endSession(undefined));
          }}
        >
          Sign out everywhere else
        </button>
      ) : null}
    </section>
  );
}
