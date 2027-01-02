import { useState, type ReactNode } from "react";
import { Link, useParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import { ModalDialog } from "../components/modal-dialog.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import {
  PROVIDER_ID_PATTERN,
  type MetadataDetails,
  type MetadataSeason,
  type MetadataTitle,
} from "../features/requests/api/metadata-schemas.js";
import type { MediaKind } from "../features/requests/api/requests-schemas.js";
import { FindReleases } from "../features/indexers/components/find-releases.js";
import { WatchLinks } from "../features/media-servers/components/watch-links.js";
import { CollectionLink } from "../features/requests/components/collection-link.js";
import { RelatedRow } from "../features/requests/components/related-row.js";
import { describeSearchError } from "../features/requests/components/request-errors.js";
import {
  RequestPanel,
  usableProfiles,
} from "../features/requests/components/request-panel.js";
import {
  CastRow,
  CrewGrid,
  KeywordChips,
} from "../features/requests/components/title-credits.js";
import { TitleFacts } from "../features/requests/components/title-facts.js";
import {
  TitleHero,
  TrailerLink,
} from "../features/requests/components/title-hero.js";
import {
  kindLabel,
  titleWithYear,
} from "../features/requests/components/request-format.js";
import {
  useCreateRequest,
  useHeldSeasons,
  useMovie,
  useAllRequestProfiles,
  useSeries,
  useTitleRatings,
} from "../features/requests/hooks/requests-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { NotifyMe } from "../features/notifications/components/notify-me.js";
import { ReportProblem } from "../features/reports/components/report-problem.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { NotFoundRoute } from "./not-found-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

const KINDS: Readonly<Record<string, MediaKind>> = {
  movies: "movie",
  series: "series",
};

// One title from the metadata provider, with the form to request it.
export default function TitleRoute(): ReactNode {
  const { kind: segment = "", id = "" } = useParams();
  const session = useSession();
  const accountId = session.data?.account.id;
  const kind = KINDS[segment];
  if (kind === undefined || !PROVIDER_ID_PATTERN.test(id)) {
    return <NotFoundRoute />;
  }
  if (accountId === undefined) {
    return null;
  }
  return (
    <TitlePage
      key={`${accountId}/${kind}/${id}`}
      accountId={accountId}
      kind={kind}
      providerId={id}
      canFollow={hasPermission(
        session.data?.permissions ?? [],
        permissions.notificationsManageOwn,
      )}
    />
  );
}

type TitlePageProps = Readonly<{
  accountId: string;
  kind: MediaKind;
  providerId: string;
  // Following a title needs notifications.manage.own.
  canFollow: boolean;
}>;

function TitlePage({
  accountId,
  kind,
  providerId,
  canFollow,
}: TitlePageProps): ReactNode {
  const movie = useMovie(accountId, providerId, kind === "movie");
  const series = useSeries(accountId, providerId, kind === "series");
  const title = kind === "movie" ? movie : series;
  // Outside scores load after the title and never block or fail the page.
  const ratings = useTitleRatings(
    accountId,
    kind,
    providerId,
    title.status === "success",
  );
  const profiles = useAllRequestProfiles(accountId);
  const create = useCreateRequest(accountId);
  const [requestOpen, setRequestOpen] = useState(false);
  const inLibrary =
    title.data?.availability === "available" ||
    title.data?.availability === "partial";
  // The availability of a series does not count its specials, but a person can
  // report a problem with one.
  const specials = useHeldSeasons(
    accountId,
    providerId,
    kind === "series" && title.status === "success" && !inLibrary,
  );
  usePageTitle(pageTitle(title.data?.title ?? kindLabel(kind)));
  const denial =
    accessDenial(title.error) ??
    accessDenial(profiles.error) ??
    accessDenial(create.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(title.errorUpdatedAt, profiles.errorUpdatedAt, create.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (title.status === "pending") {
    return <AsyncStatus>Loading the title…</AsyncStatus>;
  }
  if (title.status === "error") {
    return <TitleFailed error={title.error} onRetry={title.refetch} />;
  }
  const seasons: readonly MetadataSeason[] | undefined =
    kind === "series"
      ? series.data?.seasons.filter((season) => season.number >= 1)
      : undefined;
  const detail = title.data;
  const held = detail.availability === "available";
  const profilesFailed =
    profiles.status === "error" || (profiles.hasNextPage && profiles.isError);
  const allProfiles =
    profiles.data === undefined
      ? undefined
      : profiles.data.pages.flatMap((page) => page.items);
  const acceptsKind =
    allProfiles === undefined
      ? true
      : allProfiles.some((profile) => profile.kinds.includes(detail.kind));
  // While profiles are loading, a non-held title assumes a request is possible
  // to avoid layout shifts. If loading profiles fails, or no profile accepts
  // this kind yet for an unavailable title, keep the Request button reachable
  // so the modal can offer retry or explain why requesting is unavailable.
  const requestable = profilesFailed
    ? true
    : allProfiles === undefined
      ? !held
      : (!acceptsKind && detail.availability === "none") ||
        usableProfiles(detail, seasons, allProfiles).length > 0;
  // Following a held title only makes sense to stop.
  const follow =
    canFollow && (!held || detail.subscribed) ? (
      <NotifyMe
        accountId={accountId}
        providerId={providerId}
        kind={kind}
        title={titleWithYear(detail)}
        subscribed={detail.subscribed}
      />
    ) : null;
  const closeRequestModal = (): void => {
    setRequestOpen(false);
    create.reset();
  };
  return (
    <article className="title-page">
      <TitleHero
        title={detail}
        seasons={seasons}
        details={detail.details}
        actions={
          <>
            <WatchLinks links={detail.watch_links} />
            {requestable ? (
              <button
                type="button"
                className={
                  detail.watch_links.length === 0 ? "btn-primary" : undefined
                }
                aria-haspopup="dialog"
                onClick={() => {
                  create.reset();
                  setRequestOpen(true);
                }}
              >
                Request<span className="visually-hidden"> {detail.title}</span>
              </button>
            ) : seasons !== undefined && seasons.length > 0 ? (
              <button
                type="button"
                aria-haspopup="dialog"
                onClick={() => {
                  setRequestOpen(true);
                }}
              >
                Seasons
                <span className="visually-hidden"> of {detail.title}</span>
              </button>
            ) : detail.availability === "requested" ||
              detail.availability === "processing" ? (
              <button type="button" disabled>
                {detail.availability === "processing"
                  ? "Processing"
                  : "Already requested"}
              </button>
            ) : null}
            {follow}
            <FindReleases
              kind={kind}
              providerId={providerId}
              title={detail.title}
            />
            <TrailerLink trailerKey={detail.details.trailer_youtube_key} />
            {inLibrary || (specials.data ?? []).length > 0 ? (
              <ReportProblem
                accountId={accountId}
                kind={kind}
                providerId={providerId}
                title={titleWithYear(detail)}
              />
            ) : null}
          </>
        }
      />
      <div className="title-content">
        <TitleSummary title={detail} details={detail.details} />
        <div className="title-aside">
          <CollectionLink collection={detail.details.collection} />
          <TitleFacts
            title={detail}
            details={detail.details}
            ratings={ratings.data}
          />
        </div>
      </div>
      {requestOpen ? (
        <ModalDialog
          title={
            requestable
              ? `Request ${titleWithYear(detail)}`
              : `Seasons of ${titleWithYear(detail)}`
          }
          closeLabel={
            requestable ? "Close request dialog" : "Close seasons dialog"
          }
          onClose={closeRequestModal}
        >
          <RequestPanel
            title={detail}
            seasons={seasons}
            accountId={accountId}
            profiles={profiles}
            create={create}
            follow={null}
            onDone={closeRequestModal}
          />
        </ModalDialog>
      ) : null}
      <CastRow cast={detail.details.cast} />
      <RelatedRow
        title="Recommendations"
        items={detail.details.recommendations}
      />
      <RelatedRow title="Similar titles" items={detail.details.similar} />
    </article>
  );
}

type TitleSummaryProps = Readonly<{
  title: MetadataTitle;
  details: MetadataDetails;
}>;

// The tagline, overview, key crew, and keywords beside the facts card. A
// series names its creators first.
function TitleSummary({ title, details }: TitleSummaryProps): ReactNode {
  const creators = details.series?.creators ?? [];
  return (
    <div className="title-main">
      {details.tagline === "" ? null : (
        <p className="title-tagline">{details.tagline}</p>
      )}
      <section aria-labelledby="overview-heading">
        <h2 id="overview-heading">Overview</h2>
        <Overview title={title} />
      </section>
      <CrewGrid crew={[...creators, ...details.crew]} title={title} />
      <KeywordChips kind={title.kind} details={details} />
    </div>
  );
}

function Overview({ title }: Readonly<{ title: MetadataTitle }>): ReactNode {
  if (title.overview === "") {
    return <p className="row-detail">No overview is available.</p>;
  }
  return <p className="title-overview">{title.overview}</p>;
}

function TitleFailed({
  error,
  onRetry,
}: Readonly<{ error: unknown; onRetry: () => Promise<unknown> }>): ReactNode {
  return (
    <>
      <h1>Title unavailable</h1>
      <AsyncStatus kind="alert">{describeSearchError(error)}</AsyncStatus>
      <p>
        <button
          type="button"
          onClick={() => {
            void onRetry();
          }}
        >
          Retry
        </button>{" "}
        <Link to="/">Back to discover</Link>
      </p>
    </>
  );
}
