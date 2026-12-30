import { useState, type ReactNode } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import {
  peopleServerIdSchema,
  personIdSchema,
  type PeopleServer,
  type Person,
} from "../features/people/api/people-schemas.js";
import { AccessForm } from "../features/people/components/access-form.js";
import { DeletePerson } from "../features/people/components/delete-person.js";
import type { PasswordResetLink } from "../features/people/api/password-reset-schemas.js";
import { OneTimeLink } from "../features/people/components/one-time-link.js";
import { useCreatePasswordReset } from "../features/people/hooks/password-reset.js";
import { ExpiryForm } from "../features/people/components/expiry-form.js";
import { describePersonError } from "../features/people/components/people-errors.js";
import {
  describeServerFailure,
  endLabel,
} from "../features/people/components/people-format.js";
import {
  LastSeen,
  PersonState,
} from "../features/people/components/people-table.js";
import {
  useDeletePerson,
  usePersonExpiry,
  usePeopleLibraries,
  usePeopleServers,
  useServerPeople,
  useUpdatePerson,
} from "../features/people/hooks/people-queries.js";
import { userStatsPath } from "../features/playback/components/stats-panels.js";
import { ConfirmControls } from "../features/requests/components/confirm-controls.js";
import {
  ActionFailed,
  LoadFailed,
  RetryButton,
} from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { NotFoundRoute } from "./not-found-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// One person on one media server, and everything an operator can change.
export default function MediaUserRoute(): ReactNode {
  const params = useParams();
  const session = useSession();
  const serverId = peopleServerIdSchema.safeParse(params.serverId);
  const personId = personIdSchema.safeParse(params.personId);
  if (!serverId.success || !personId.success) {
    return <NotFoundRoute />;
  }
  if (session.data == null) {
    return null;
  }
  const viewerId = session.data.account.id;
  return (
    <PersonPage
      key={`${viewerId}:${serverId.data}:${personId.data}`}
      viewerId={viewerId}
      serverId={serverId.data}
      personId={personId.data}
      showStats={hasPermission(
        session.data.permissions,
        permissions.statsReadAll,
      )}
    />
  );
}

type PersonPageProps = Readonly<{
  viewerId: string;
  serverId: string;
  personId: string;
  showStats: boolean;
}>;

function PersonPage({
  viewerId,
  serverId,
  personId,
  showStats,
}: PersonPageProps): ReactNode {
  const servers = usePeopleServers(viewerId);
  const people = useServerPeople(viewerId, serverId);
  const person = people.data?.items.find((item) => item.id === personId);
  usePageTitle(pageTitle(person?.name ?? "Person"));
  const failed = servers.isError ? servers : people;
  const denial = accessDenial(failed.error);
  useSessionRecheck(denial !== undefined, failed.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (servers.data === undefined) {
    return servers.isError ? (
      <LoadFailed noun="media servers" onRetry={servers.refetch} />
    ) : (
      <AsyncStatus>Loading person…</AsyncStatus>
    );
  }
  const server = servers.data.find((item) => item.id === serverId);
  if (server === undefined) {
    return <NotFoundRoute />;
  }
  return (
    <>
      <p>
        <Link to="/admin/people">All people</Link>
      </p>
      {people.data === undefined ? (
        people.isError ? (
          <>
            <AsyncStatus kind="alert">
              {describeServerFailure(server.name, people.error)}
            </AsyncStatus>
            <RetryButton
              retrying={people.isFetching}
              onRetry={people.refetch}
            />
          </>
        ) : (
          <AsyncStatus>Loading person…</AsyncStatus>
        )
      ) : person === undefined ? (
        <>
          <h1>Not here</h1>
          <p>This person is no longer on {server.name}.</p>
        </>
      ) : (
        <PersonDetails
          viewerId={viewerId}
          server={server}
          person={person}
          showStats={showStats}
        />
      )}
    </>
  );
}

type PersonProps = Readonly<{
  viewerId: string;
  server: PeopleServer;
  person: Person;
}>;

function PersonDetails({
  viewerId,
  server,
  person,
  showStats,
}: PersonProps & Readonly<{ showStats: boolean }>): ReactNode {
  return (
    <>
      <h1 className="person-heading">
        <span className="avatar" aria-hidden="true">
          {person.name.slice(0, 1).toUpperCase()}
        </span>
        {person.name}
      </h1>
      <dl className="facts">
        <div>
          <dt>Server</dt>
          <dd>{server.name}</dd>
        </div>
        <div>
          <dt>State</dt>
          <dd>
            <PersonState person={person} />
          </dd>
        </div>
        <div>
          <dt>Last seen</dt>
          <dd>
            <LastSeen at={person.last_seen_at} />
          </dd>
        </div>
        <div>
          <dt>Bloom account</dt>
          <dd>
            {person.account === undefined ? (
              "None"
            ) : (
              <Link
                to={`/admin/accounts/${encodeURIComponent(person.account.id)}`}
              >
                {person.account.username}
              </Link>
            )}
          </dd>
        </div>
        {showStats ? (
          <div>
            <dt>Watching</dt>
            <dd>
              <Link to={userStatsPath(server.id, person.id)}>
                What {person.name} watched
              </Link>
            </dd>
          </div>
        ) : null}
      </dl>
      {person.administrator ? (
        <p>
          {person.name} is an administrator of {server.name}. Bloom never
          changes administrators; manage them on the server itself.
        </p>
      ) : (
        <>
          <SignInSection viewerId={viewerId} server={server} person={person} />
          <AccessSection viewerId={viewerId} server={server} person={person} />
          <ExpirySection viewerId={viewerId} server={server} person={person} />
          {server.set_password ? (
            <PasswordSection server={server} person={person} />
          ) : null}
          <DeleteSection viewerId={viewerId} server={server} person={person} />
        </>
      )}
    </>
  );
}

function SignInSection({ viewerId, server, person }: PersonProps): ReactNode {
  const update = useUpdatePerson(viewerId, server.id, person.id);
  return (
    <section aria-labelledby="sign-in-heading" className="card">
      <h2 id="sign-in-heading">Sign-in</h2>
      <p>
        {person.disabled
          ? `${person.name} cannot sign in to ${server.name}.`
          : `${person.name} can sign in to ${server.name}. Disabling signs them out everywhere and keeps their user.`}
      </p>
      <ActionFailed
        summary={describePersonError(
          update.error,
          "The change could not be saved.",
        )}
      />
      {person.disabled ? (
        <button
          type="button"
          disabled={update.isPending}
          onClick={() => {
            update.mutate({ disabled: false });
          }}
        >
          {update.isPending ? "Enabling…" : `Enable ${person.name}`}
        </button>
      ) : (
        <ConfirmControls
          action="Disable"
          confirming="disabling"
          subject={person.name}
          busy={update.isPending}
          busyLabel="Disabling…"
          onConfirm={() => {
            update.mutate({ disabled: true });
          }}
        />
      )}
    </section>
  );
}

function AccessSection({ viewerId, server, person }: PersonProps): ReactNode {
  const libraries = usePeopleLibraries(viewerId, server.id);
  const update = useUpdatePerson(viewerId, server.id, person.id);
  return (
    <section aria-labelledby="access-heading" className="card">
      <h2 id="access-heading">Access</h2>
      {libraries.data === undefined ? (
        libraries.isError ? (
          <LoadFailed noun="libraries" onRetry={libraries.refetch} />
        ) : (
          <AsyncStatus>Loading libraries…</AsyncStatus>
        )
      ) : (
        <AccessForm
          person={person}
          libraries={libraries.data}
          pending={update.isPending}
          saved={update.isSuccess}
          failure={describePersonError(
            update.error,
            "The access could not be saved.",
          )}
          onSubmit={(change, onSaved) => {
            update.mutate(change, { onSuccess: onSaved });
          }}
        />
      )}
    </section>
  );
}

function ExpirySection({ viewerId, server, person }: PersonProps): ReactNode {
  const change = usePersonExpiry(viewerId, server.id, person.id);
  return (
    <section aria-labelledby="expiry-heading" className="card">
      <h2 id="expiry-heading">End of access</h2>
      <p>{expirySentence(person)}</p>
      <ExpiryForm
        // A saved or removed date starts the form again from what is stored.
        key={person.expiry?.expires_at ?? "none"}
        person={person}
        pending={change.isPending}
        failure={describePersonError(
          change.error,
          "The end date could not be saved.",
        )}
        onSet={(request) => {
          change.mutate(request);
        }}
        onClear={() => {
          change.mutate(null);
        }}
      />
      <p role="status">{change.isSuccess ? "End date saved." : ""}</p>
    </section>
  );
}

function expirySentence({ name, disabled, expiry }: Person): string {
  if (expiry === undefined) {
    return `${name}'s access has no end date.`;
  }
  const day = endLabel(expiry.expires_at);
  switch (expiry.state) {
    case "applied":
      return disabled
        ? `${name}'s access ended on ${day}. A new date does not enable them; use Enable above.`
        : `${name}'s access ended on ${day}, and they were enabled again since.`;
    case "skipped":
      return `${name} was an administrator on ${day}, so nothing was changed.`;
    case "scheduled":
      return expiry.last_error === undefined
        ? `${name}'s access ends ${day.includes(":") ? "at" : "after"} ${day}.`
        : `${name}'s access was to end on ${day}. Bloom keeps trying: ${expiry.last_error}.`;
  }
}

function PasswordSection({
  server,
  person,
}: Omit<PersonProps, "viewerId">): ReactNode {
  const reset = useCreatePasswordReset(server.id, person.id);
  const [link, setLink] = useState<PasswordResetLink>();
  const url =
    link === undefined ? "" : `${window.location.origin}${link.reset_path}`;
  return (
    <section aria-labelledby="password-heading" className="card">
      <h2 id="password-heading">Password</h2>
      <p>
        A reset link lets {person.name} choose a new password themselves. It
        works once within 24 hours, and a new link voids the one before.
      </p>
      <ActionFailed
        summary={describePersonError(
          reset.error,
          "The link could not be created.",
        )}
      />
      {link === undefined ? (
        <button
          type="button"
          disabled={reset.isPending}
          onClick={() => {
            reset.create(setLink);
          }}
        >
          {reset.isPending ? "Creating…" : "Create reset link"}
        </button>
      ) : (
        <OneTimeLink
          heading={`Reset link for ${person.name}`}
          link={url}
          onDismiss={() => {
            setLink(undefined);
          }}
        >
          <p>
            Send this only to {person.name}: whoever opens it can set the
            password. It is shown once.
          </p>
          <p>
            <code>{url}</code>
          </p>
        </OneTimeLink>
      )}
    </section>
  );
}

function DeleteSection({ viewerId, server, person }: PersonProps): ReactNode {
  const remove = useDeletePerson(viewerId, server.id, person.id);
  const navigate = useNavigate();
  return (
    <section aria-labelledby="delete-heading" className="card">
      <h2 id="delete-heading">Delete</h2>
      <DeletePerson
        name={person.name}
        serverName={server.name}
        pending={remove.isPending}
        failure={describePersonError(
          remove.error,
          "The person could not be deleted.",
        )}
        onDelete={() => {
          remove.mutate(undefined, {
            onSuccess: () => {
              void navigate("/admin/people", { replace: true });
            },
          });
        }}
      />
    </section>
  );
}
