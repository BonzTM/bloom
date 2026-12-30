import { useId, type ReactNode, type SyntheticEvent } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import type { MetadataTitle } from "../api/metadata-schemas.js";
import type { RequestProfile } from "../api/requests-schemas.js";
import {
  isDone,
  type FilmOutcome,
  type FilmOutcomes,
} from "../hooks/request-many.js";
import type { useRequestProfiles } from "../hooks/requests-queries.js";
import { MyRequestsLink } from "./my-requests-link.js";
import { describeCreateError } from "./request-errors.js";
import { titleWithYear } from "./request-format.js";

type RequestMissingProps = Readonly<{
  films: readonly MetadataTitle[];
  profiles: ReturnType<typeof useRequestProfiles>;
  outcomes: FilmOutcomes;
  running: boolean;
  onStart: (films: readonly MetadataTitle[], profileId: string) => void;
}>;

// The body of the drawer that requests a collection's missing films: what
// will be asked for, then how each film went.
export function RequestMissing({
  films,
  profiles,
  outcomes,
  running,
  onStart,
}: RequestMissingProps): ReactNode {
  const id = useId();
  if (profiles.data === undefined) {
    return (
      <div className="request-missing">
        {profiles.status === "error" ? (
          <>
            <AsyncStatus kind="alert">
              The request profiles could not be loaded.
            </AsyncStatus>
            <button
              type="button"
              onClick={() => {
                void profiles.refetch();
              }}
            >
              Retry
            </button>
          </>
        ) : (
          <AsyncStatus>Loading request profiles…</AsyncStatus>
        )}
      </div>
    );
  }
  const choices = profiles.data.pages
    .flatMap((page) => page.items)
    .filter((profile) => profile.kinds.includes("movie"));
  const left = films.filter((film) => !isDone(outcomes[film.provider_id]));
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const profile = new FormData(event.currentTarget).get("profile_id");
    if (typeof profile === "string" && profile !== "" && !running) {
      onStart(left, profile);
    }
  }
  return (
    <form
      className="request-missing"
      aria-label="Request missing films"
      aria-busy={running}
      onSubmit={handleSubmit}
    >
      <ul className="film-outcomes" aria-label="Missing films">
        {films.map((film) => (
          <li key={film.provider_id}>
            <span>{titleWithYear(film)}</span>
            <Outcome outcome={outcomes[film.provider_id]} />
          </li>
        ))}
      </ul>
      <p role="status">{summary(films, outcomes, running)}</p>
      {choices.length === 0 ? (
        <p>
          No request profile accepts movies yet. Ask an administrator to add
          one.
        </p>
      ) : left.length === 0 ? (
        <MyRequestsLink />
      ) : (
        <>
          <ProfileChoice id={`${id}-profile`} choices={choices} />
          <button type="submit" className="btn-primary" aria-disabled={running}>
            {running ? "Requesting…" : submitLabel(left.length, outcomes)}
          </button>
        </>
      )}
    </form>
  );
}

function ProfileChoice({
  id,
  choices,
}: Readonly<{
  id: string;
  choices: readonly RequestProfile[];
}>): ReactNode {
  return (
    <div>
      <label htmlFor={id}>Profile</label>
      <select
        id={id}
        name="profile_id"
        required
        defaultValue={choices.length === 1 ? choices[0]?.id : ""}
      >
        {choices.length === 1 ? null : (
          <option value="">Choose a profile</option>
        )}
        {choices.map((profile) => (
          <option key={profile.id} value={profile.id}>
            {profile.name}
          </option>
        ))}
      </select>
    </div>
  );
}

function submitLabel(count: number, outcomes: FilmOutcomes): string {
  const films = count === 1 ? "1 film" : `${String(count)} films`;
  return Object.keys(outcomes).length === 0
    ? `Request ${films}`
    : `Try ${films} again`;
}

function Outcome({
  outcome,
}: Readonly<{ outcome: FilmOutcome | undefined }>): ReactNode {
  switch (outcome?.status) {
    case undefined:
      return null;
    case "waiting":
      return <span className="badge badge-neutral">Waiting</span>;
    case "sending":
      return <span className="badge badge-neutral">Requesting…</span>;
    case "requested":
      return <span className="badge badge-success">Requested</span>;
    case "already":
      return <span className="badge badge-success">Already requested</span>;
    case "held":
      return <span className="badge badge-success">In the library</span>;
    case "skipped":
      return <span className="badge badge-neutral">Not sent</span>;
    case "failed":
      return (
        <span className="film-failure">
          {describeCreateError(outcome.error) ?? "The request failed."}
        </span>
      );
  }
}

export function summary(
  films: readonly Pick<MetadataTitle, "provider_id">[],
  outcomes: FilmOutcomes,
  running: boolean,
): string {
  const settled = films.filter(
    (film) => outcomes[film.provider_id] !== undefined,
  );
  if (settled.length === 0) {
    return "";
  }
  const done = settled.filter((film) =>
    isDone(outcomes[film.provider_id]),
  ).length;
  const total = String(films.length);
  if (running) {
    return `Requesting: ${String(done)} of ${total} done.`;
  }
  const failed = films.length - done;
  const held = settled.filter(
    (film) => outcomes[film.provider_id]?.status === "held",
  ).length;
  const requested = done - held;
  const parts = [
    failed + held === 0
      ? `All ${total} requested.`
      : `${String(requested)} of ${total} requested.`,
    held === 0 ? "" : `${String(held)} already in the library.`,
    failed === 0 ? "" : `${String(failed)} not requested.`,
  ];
  return parts.filter((part) => part !== "").join(" ");
}
