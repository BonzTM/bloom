import { useEffect, useRef, useState, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import type {
  MetadataTitleDetail,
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
import { canRequest, canRequestSeason } from "./season-status.js";

type RequestPanelProps = Readonly<{
  title: MetadataTitleDetail;
  // Seasons a series can be asked for, without specials; undefined for a movie.
  seasons: readonly MetadataSeason[] | undefined;
  accountId: string;
  profiles: ReturnType<typeof useRequestProfiles>;
  create: ReturnType<typeof useCreateRequest>;
  // The control that follows a title someone already asked for.
  follow: ReactNode;
}>;

// The profiles that can still do something for the title, in the same terms
// the server uses to accept or refuse a request.
export function usableProfiles(
  title: Pick<
    MetadataTitleDetail,
    "kind" | "availability" | "claimed_profile_ids"
  >,
  seasons: readonly MetadataSeason[] | undefined,
  profiles: readonly RequestProfile[],
): readonly RequestProfile[] {
  return profiles.filter((profile) => {
    if (!profile.kinds.includes(title.kind)) {
      return false;
    }
    return seasons === undefined
      ? canRequest(profile, {
          held: title.availability === "available",
          claimed: title.claimed_profile_ids ?? [],
        })
      : seasons.some((season) => canRequestSeason(profile, season));
  });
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
  if (
    profiles.status === "pending" ||
    (profiles.hasNextPage && !profiles.isError)
  ) {
    return <AsyncStatus>Loading request profiles…</AsyncStatus>;
  }
  // A list that is missing a page could start with the wrong profile. A failed
  // refresh of a complete list keeps the form.
  if (profiles.data === undefined || profiles.hasNextPage) {
    return <ProfilesFailed onRetry={profiles.refetch} />;
  }
  const all = profiles.data.pages.flatMap((page) => page.items);
  const usable = usableProfiles(title, seasons, all);
  const accepted = all.some((profile) => profile.kinds.includes(title.kind));
  const state = panelState(title, seasons, usable);
  return (
    <section aria-labelledby="request-heading" className="card panel">
      <h2 id="request-heading">
        {state === "missing"
          ? `Request this ${kindLabel(title.kind).toLowerCase()}`
          : PANEL_HEADINGS[state]}
      </h2>
      {state === "missing" ? null : (
        <NotNeeded
          title={title}
          state={state}
          more={usable.length > 0}
          follow={follow}
        />
      )}
      {usable.length === 0 ? (
        <NoForm title={title} seasons={seasons} accepted={accepted} />
      ) : (
        <RequestForm
          key={usable.map((profile: RequestProfile) => profile.id).join()}
          title={title}
          seasons={seasons}
          profiles={usable}
          anime={title.details.anime ?? false}
          allowance={allowance.data}
          primary={title.watch_links.length === 0}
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

type PanelState = "missing" | "held" | "requested";

const PANEL_HEADINGS: Readonly<Record<"held" | "requested", string>> = {
  held: "In the library",
  requested: "Already requested",
};

// What the panel leads with. A movie someone asked for stays "requested"
// even when another profile could ask as well; a series is judged by whether
// an ordinary profile still has a season to ask for.
function panelState(
  title: MetadataTitleDetail,
  seasons: readonly MetadataSeason[] | undefined,
  usable: readonly RequestProfile[],
): PanelState {
  if (title.availability === "available") {
    return "held";
  }
  if (seasons === undefined) {
    return title.availability === "none" ? "missing" : "requested";
  }
  const onItsWay = seasons.some((season) => season.requested !== "none");
  return onItsWay && usable.every((profile) => profile.separate_copy)
    ? "requested"
    : "missing";
}

function NotNeeded({
  title,
  state,
  more,
  follow,
}: Readonly<{
  title: MetadataTitleDetail;
  state: "held" | "requested";
  more: boolean;
  follow: ReactNode;
}>): ReactNode {
  if (state === "held") {
    return (
      <p>
        {title.kind === "movie"
          ? "This movie is ready to watch, so it needs no request."
          : "Every aired episode is ready to watch, so nothing is missing."}
        {more ? " You can still ask for a separate copy." : ""}
      </p>
    );
  }
  return (
    <>
      <p>
        What is missing is already on its way.
        {more ? " You can still ask through another profile." : ""}
      </p>
      {follow}
    </>
  );
}

function NoForm({
  title,
  seasons,
  accepted,
}: Readonly<{
  title: MetadataTitleDetail;
  seasons: readonly MetadataSeason[] | undefined;
  accepted: boolean;
}>): ReactNode {
  return (
    <>
      {accepted || title.availability === "available" ? null : (
        <p role="status">
          No request profile accepts{" "}
          {title.kind === "movie" ? "movies" : "series"} yet, so this title
          cannot be requested. Ask an administrator to add one.
        </p>
      )}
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
