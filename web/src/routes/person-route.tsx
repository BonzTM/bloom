import { useId, useState, type ReactNode } from "react";
import { useParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import {
  readEntityId,
  type MetadataPerson,
} from "../features/requests/api/person-schemas.js";
import { formatReleaseDay } from "../features/requests/components/detail-format.js";
import { Filmography } from "../features/requests/components/filmography.js";
import { PosterRow } from "../features/requests/components/poster-row.js";
import { ProfilePhoto } from "../features/requests/components/profile-photo.js";
import { describeSearchError } from "../features/requests/components/request-errors.js";
import { usePerson } from "../features/requests/hooks/browse-queries.js";
import { accessDenial, ApiError } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { NotFoundRoute } from "./not-found-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// An actor or crew member: who they are and everything they worked on.
export default function PersonRoute(): ReactNode {
  const id = readEntityId(useParams().id ?? "");
  const accountId = useSession().data?.account.id;
  if (id === undefined) {
    return <NotFoundRoute />;
  }
  return accountId === undefined ? null : (
    <PersonPage
      key={`${accountId}-${String(id)}`}
      accountId={accountId}
      id={id}
    />
  );
}

function PersonPage({
  accountId,
  id,
}: Readonly<{ accountId: string; id: number }>): ReactNode {
  const person = usePerson(accountId, id);
  const missing =
    person.error instanceof ApiError && person.error.status === 404;
  usePageTitle(
    pageTitle(person.data?.name ?? (missing ? "Page not found" : "Person")),
  );
  const denial = accessDenial(person.error);
  useSessionRecheck(denial !== undefined, person.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (person.status === "pending") {
    return <AsyncStatus>Loading the person…</AsyncStatus>;
  }
  if (person.data === undefined) {
    if (missing) {
      return <NotFoundRoute />;
    }
    return (
      <>
        <h1>Person unavailable</h1>
        <AsyncStatus kind="alert">
          {describeSearchError(person.error)}
        </AsyncStatus>
        <button
          type="button"
          onClick={() => {
            void person.refetch();
          }}
        >
          Retry
        </button>
      </>
    );
  }
  return <PersonProfile person={person.data} />;
}

function PersonProfile({
  person,
}: Readonly<{ person: MetadataPerson }>): ReactNode {
  return (
    <article className="person-page">
      <header className="person-head">
        <ProfilePhoto path={person.profile_path} size="h632" />
        <div>
          <h1>{person.name}</h1>
          <PersonFacts person={person} />
          <Biography text={person.biography} />
        </div>
      </header>
      {person.known_for.length === 0 ? null : (
        <PosterRow title="Known for" titles={person.known_for} />
      )}
      <Filmography credits={person.credits} />
    </article>
  );
}

function PersonFacts({
  person,
}: Readonly<{ person: MetadataPerson }>): ReactNode {
  const facts = [
    person.known_for_department,
    person.birthday === undefined
      ? ""
      : `Born ${formatReleaseDay(person.birthday)}`,
    person.deathday === undefined
      ? ""
      : `Died ${formatReleaseDay(person.deathday)}`,
    person.birthplace,
  ].filter((fact) => fact !== "");
  return facts.length === 0 ? null : (
    <ul className="person-facts" aria-label="Facts">
      {facts.map((fact) => (
        <li key={fact}>{fact}</li>
      ))}
    </ul>
  );
}

// About four lines on a wide screen; a longer text is folded so the titles
// stay near the top.
const LONG_BIOGRAPHY = 600;

function Biography({ text }: Readonly<{ text: string }>): ReactNode {
  const id = useId();
  const [open, setOpen] = useState(false);
  if (text === "") {
    return <p className="row-detail">No biography is available.</p>;
  }
  const long = text.length > LONG_BIOGRAPHY;
  return (
    <>
      <p
        id={id}
        className={
          long && !open ? "person-biography folded" : "person-biography"
        }
      >
        {text}
      </p>
      {long ? (
        <button
          type="button"
          className="btn-ghost"
          aria-expanded={open}
          aria-controls={id}
          onClick={() => {
            setOpen(!open);
          }}
        >
          {open ? "Show less" : "Show more"}
          <span className="visually-hidden"> of the biography</span>
        </button>
      ) : null}
    </>
  );
}
