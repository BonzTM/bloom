import { useEffect, useRef, useState, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import type {
  MetadataDiscoverTitle,
  MetadataSeason,
} from "../api/metadata-schemas.js";
import type { MediaRequest, RequestProfile } from "../api/requests-schemas.js";
import {
  useRequestAllowance,
  type useCreateRequest,
  type useRequestProfiles,
} from "../hooks/requests-queries.js";
import { MyRequestsLink } from "./my-requests-link.js";
import { RequestForm } from "./request-form.js";
import { kindLabel, statusLabel, titleWithYear } from "./request-format.js";
import { SeasonList } from "./season-list.js";
import { isRequestable } from "./season-status.js";

type RequestPanelProps = Readonly<{
  title: MetadataDiscoverTitle;
  // Seasons a series can be asked for, without specials; undefined for a movie.
  seasons: readonly MetadataSeason[] | undefined;
  accountId: string;
  profiles: ReturnType<typeof useRequestProfiles>;
  create: ReturnType<typeof useCreateRequest>;
  // The control that follows a title someone already asked for.
  follow: ReactNode;
}>;

// Whether an ordinary profile can still do something for the title.
export function needsRequest(
  title: MetadataDiscoverTitle,
  seasons: readonly MetadataSeason[] | undefined,
): boolean {
  return seasons === undefined
    ? title.availability === "none"
    : seasons.length === 0 || seasons.some(isRequestable);
}

// What a person can do about a title: ask for what is missing, follow what is
// already on its way, or read that nothing is needed.
export function RequestPanel({
  title,
  seasons,
  accountId,
  profiles,
  create,
  follow,
}: RequestPanelProps): ReactNode {
  const [created, setCreated] = useState<MediaRequest | null>(null);
  const allowance = useRequestAllowance(accountId);
  if (created !== null) {
    return <Requested request={created} />;
  }
  if (profiles.status === "pending") {
    return <AsyncStatus>Loading request profiles…</AsyncStatus>;
  }
  if (profiles.status === "error" && profiles.data === undefined) {
    return <ProfilesFailed onRetry={profiles.refetch} />;
  }
  const accepting = profiles.data.pages
    .flatMap((page) => page.items)
    .filter((profile) => profile.kinds.includes(title.kind));
  const needed = needsRequest(title, seasons);
  const usable = needed
    ? accepting
    : accepting.filter((profile) => profile.separate_copy);
  return (
    <section aria-labelledby="request-heading" className="card panel">
      <h2 id="request-heading">{panelHeading(title, needed)}</h2>
      {needed ? null : (
        <NotNeeded title={title} separate={usable.length > 0} follow={follow} />
      )}
      {usable.length === 0 ? (
        <NoForm title={title} seasons={seasons} needed={needed} />
      ) : (
        <RequestForm
          key={usable.map((profile: RequestProfile) => profile.id).join()}
          title={title}
          seasons={seasons}
          profiles={usable}
          allowance={allowance.data}
          pending={create.isPending}
          serverError={create.error}
          onSubmit={(input) => {
            create.mutate(input, { onSuccess: setCreated });
          }}
        />
      )}
    </section>
  );
}

function panelHeading(title: MetadataDiscoverTitle, needed: boolean): string {
  if (needed) {
    return `Request this ${kindLabel(title.kind).toLowerCase()}`;
  }
  return title.availability === "available"
    ? "In the library"
    : "Already requested";
}

function NotNeeded({
  title,
  separate,
  follow,
}: Readonly<{
  title: MetadataDiscoverTitle;
  separate: boolean;
  follow: ReactNode;
}>): ReactNode {
  const held = title.availability === "available";
  return (
    <>
      <p>
        {held
          ? title.kind === "movie"
            ? "This movie is ready to watch, so it needs no request."
            : "Every aired episode is ready to watch, so nothing is missing."
          : "What is missing is already on its way, so it needs no second request."}
        {separate ? " You can still ask for a separate copy." : ""}
      </p>
      {held ? null : follow}
    </>
  );
}

function NoForm({
  title,
  seasons,
  needed,
}: Readonly<{
  title: MetadataDiscoverTitle;
  seasons: readonly MetadataSeason[] | undefined;
  needed: boolean;
}>): ReactNode {
  return (
    <>
      {needed ? (
        <p role="status">
          No request profile accepts{" "}
          {title.kind === "movie" ? "movies" : "series"} yet, so this title
          cannot be requested. Ask an administrator to add one.
        </p>
      ) : null}
      {seasons === undefined || seasons.length === 0 ? null : (
        <SeasonList seasons={seasons} />
      )}
    </>
  );
}

function Requested({
  request,
}: Readonly<{ request: MediaRequest }>): ReactNode {
  const doneRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    doneRef.current?.focus();
  }, []);
  return (
    <section aria-labelledby="requested-heading" className="card">
      <h2 id="requested-heading" ref={doneRef} tabIndex={-1}>
        Requested {titleWithYear(request)}
      </h2>
      <p>
        Status: {statusLabel(request.status)}. <MyRequestsLink />
      </p>
    </section>
  );
}

function ProfilesFailed({
  onRetry,
}: Readonly<{ onRetry: () => Promise<unknown> }>): ReactNode {
  return (
    <>
      <AsyncStatus kind="alert">
        The request profiles could not be loaded, so nothing can be requested
        yet.
      </AsyncStatus>
      <button
        type="button"
        onClick={() => {
          void onRetry();
        }}
      >
        Retry
      </button>
    </>
  );
}
