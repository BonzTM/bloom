import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { ApiError } from "../../../lib/api/errors.js";
import type { MediaServer } from "../api/media-servers-schemas.js";
import type { MediaServerSignIn } from "../api/sign-in-schemas.js";
import {
  useMediaServerSignIn,
  useSetMediaServerSignIn,
} from "../hooks/media-servers-queries.js";
import { SignupHelpSettings } from "./signup-help-settings.js";

type SignInSettingsProps = Readonly<{
  accountId: string;
  server: Pick<MediaServer, "id" | "name">;
}>;

// How people get into one server: sign-in with its accounts, and the help after
// signup. Each part loads and saves on its own. Focus moves here when it opens, because
// it sits below the table whose button opened it.
export function SignInSettings({
  accountId,
  server,
  onClose,
}: SignInSettingsProps & Readonly<{ onClose: () => void }>): ReactNode {
  const headingId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  return (
    <section aria-labelledby={headingId} className="panel sign-in-settings">
      <div className="section-head">
        <h3 id={headingId} ref={heading} tabIndex={-1}>
          Sign-in with {server.name}
        </h3>
        <button type="button" className="btn-ghost" onClick={onClose}>
          Close
        </button>
      </div>
      <OpenSettings accountId={accountId} server={server} />
      <SignupHelpSettings accountId={accountId} server={server} />
    </section>
  );
}

function OpenSettings({ accountId, server }: SignInSettingsProps): ReactNode {
  const settings = useMediaServerSignIn(accountId, server.id);
  if (settings.status === "pending") {
    return <AsyncStatus>Loading sign-in settings…</AsyncStatus>;
  }
  if (settings.status === "error") {
    return (
      <>
        <AsyncStatus kind="alert">
          The sign-in settings could not be loaded.
        </AsyncStatus>
        <button
          type="button"
          onClick={() => {
            void settings.refetch();
          }}
        >
          Retry
        </button>
      </>
    );
  }
  return (
    <SettingsForm
      accountId={accountId}
      server={server}
      current={settings.data}
    />
  );
}

function SettingsForm({
  accountId,
  server,
  current,
}: SignInSettingsProps & Readonly<{ current: MediaServerSignIn }>): ReactNode {
  const id = useId();
  const save = useSetMediaServerSignIn(accountId, server.id);
  const [enabled, setEnabled] = useState(current.enabled);
  const [match, setMatch] = useState(current.match_usernames);
  const [roleId, setRoleId] = useState(current.default_role_id);
  const role = current.available_roles.find((item) => item.id === roleId);
  // A default role the operator may not grant is kept, but only by name.
  const hiddenRole = roleId !== "" && role === undefined;
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (!save.isPending) {
      save.mutate({
        enabled,
        match_usernames: match,
        default_role_id: roleId,
      });
    }
  }
  return (
    <form
      aria-label={`Sign-in with ${server.name}`}
      aria-busy={save.isPending}
      onSubmit={handleSubmit}
    >
      {save.isError ? (
        <AsyncStatus kind="alert">{describeSaveError(save.error)}</AsyncStatus>
      ) : null}
      <label className="choice">
        <input
          type="checkbox"
          checked={enabled}
          onChange={(event) => {
            setEnabled(event.target.checked);
          }}
        />
        People can sign in with their {server.name} account
      </label>
      <div>
        <label htmlFor={`${id}-role`}>Role for new accounts</label>
        <select
          id={`${id}-role`}
          value={roleId}
          disabled={!enabled}
          aria-describedby={`${id}-hint`}
          onChange={(event) => {
            setRoleId(event.target.value);
          }}
        >
          <option value="">Do not create accounts</option>
          {hiddenRole ? (
            <option value={roleId}>{current.default_role}</option>
          ) : null}
          {current.available_roles.map((item) => (
            <option key={item.id} value={item.id}>
              {item.name}
            </option>
          ))}
        </select>
        <p id={`${id}-hint`} className="field-hint">
          {roleId === ""
            ? "Only people whose account is already linked can sign in."
            : "A first sign-in creates a Bloom account with this role."}
        </p>
      </div>
      {enabled && role?.administrative === true ? (
        <p role="alert">
          Everyone on {server.name} would be able to administer Bloom with this
          role.
        </p>
      ) : null}
      <div>
        <label className="choice">
          <input
            type="checkbox"
            checked={match}
            aria-describedby={`${id}-match-hint`}
            onChange={(event) => {
              setMatch(event.target.checked);
            }}
          />
          Link accounts to {server.name} users with the same username
        </label>
        <p id={`${id}-match-hint`} className="field-hint">
          Turn this on only if equal names are always the same person. A Bloom
          account then sees the statistics and notifications of the{" "}
          {server.name} user with its name. It never lets anyone sign in.
          Turning it off hides that data at once and keeps the links.
        </p>
      </div>
      <span className="row-actions">
        <button type="submit" className="btn-primary" disabled={save.isPending}>
          {save.isPending ? "Saving…" : "Save sign-in"}
        </button>
      </span>
      <p role="status">{save.isSuccess ? "Sign-in settings saved." : ""}</p>
    </form>
  );
}

function describeSaveError(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === "permission_not_held") {
      return "You cannot give a role or data that you do not have yourself. Linking by username needs the permission to see everyone's statistics.";
    }
    if (error.code === "last_role_administrator") {
      return "This is the only way someone who administers roles can sign in. Give another account that permission first.";
    }
    if (error.status === 404) {
      return "That server was removed.";
    }
    if (error.status === 422) {
      return "That role no longer exists. Choose another one.";
    }
  }
  return "The sign-in settings could not be saved. Please try again.";
}
