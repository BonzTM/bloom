import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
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
import type {
  MediaKind,
  MediaRequest,
} from "../features/requests/api/requests-schemas.js";
import { CollectionLink } from "../features/requests/components/collection-link.js";
import { RelatedRow } from "../features/requests/components/related-row.js";
import { describeSearchError } from "../features/requests/components/request-errors.js";
import { RequestForm } from "../features/requests/components/request-form.js";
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
  statusLabel,
  titleWithYear,
} from "../features/requests/components/request-format.js";
import {
  useCreateRequest,
  useMovie,
  useRequestProfiles,
  useSeries,
  useTitleRatings,
} from "../features/requests/hooks/requests-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { NotifyMe } from "../features/notifications/components/notify-me.js";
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
  const profiles = useRequestProfiles(accountId);
  const create = useCreateRequest(accountId);
  const requestRef = useRef<HTMLDivElement>(null);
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
    kind === "series" ? series.data?.seasons : undefined;
  const detail = title.data;
  return (
    <article className="title-page">
      <TitleHero
        title={detail}
        details={detail.details}
        actions={
          <>
            {canFollow ? (
              <NotifyMe
                accountId={accountId}
                providerId={providerId}
                title={titleWithYear(detail)}
                subscribed={detail.subscribed}
              />
            ) : null}
            <TrailerLink trailerKey={detail.details.trailer_youtube_key} />
            <button
              type="button"
              className="btn-primary"
              onClick={() => {
                // Focusing the request panel also scrolls it into view.
                requestRef.current?.focus();
              }}
            >
              Request<span className="visually-hidden"> {detail.title}</span>
            </button>
          </>
        }
      />
      <div className="title-content">
        <TitleSummary title={detail} details={detail.details} />
        <TitleFacts
          title={detail}
          details={detail.details}
          ratings={ratings.data}
        />
      </div>
      <div className="title-body" ref={requestRef} tabIndex={-1}>
        <RequestSection
          title={detail}
          seasons={seasons}
          profiles={profiles}
          create={create}
        />
      </div>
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
// series names its creators first, the way Seerr does.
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
      <CollectionLink collection={details.collection} />
    </div>
  );
}

function Overview({ title }: Readonly<{ title: MetadataTitle }>): ReactNode {
  if (title.overview === "") {
    return <p className="row-detail">No overview is available.</p>;
  }
  return <p className="title-overview">{title.overview}</p>;
}

type RequestSectionProps = Readonly<{
  title: MetadataTitle;
  seasons: readonly MetadataSeason[] | undefined;
  profiles: ReturnType<typeof useRequestProfiles>;
  create: ReturnType<typeof useCreateRequest>;
}>;

function RequestSection({
  title,
  seasons,
  profiles,
  create,
}: RequestSectionProps): ReactNode {
  const [created, setCreated] = useState<MediaRequest | null>(null);
  const doneRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (created !== null) {
      doneRef.current?.focus();
    }
  }, [created]);
  if (created !== null) {
    return (
      <section aria-labelledby="requested-heading" className="card">
        <h2 id="requested-heading" ref={doneRef} tabIndex={-1}>
          Requested {titleWithYear(created)}
        </h2>
        <p>
          Status: {statusLabel(created.status)}.{" "}
          <Link to="/requests">See your requests.</Link>
        </p>
      </section>
    );
  }
  if (profiles.status === "pending") {
    return <AsyncStatus>Loading request profiles…</AsyncStatus>;
  }
  if (profiles.status === "error" && profiles.data === undefined) {
    return (
      <>
        <AsyncStatus kind="alert">
          The request profiles could not be loaded, so nothing can be requested
          yet.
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
    );
  }
  return (
    <section aria-labelledby="request-heading" className="card panel">
      <h2 id="request-heading">
        Request this {kindLabel(title.kind).toLowerCase()}
      </h2>
      <RequestForm
        title={title}
        seasons={seasons}
        profiles={profiles.data.pages.flatMap((page) => page.items)}
        pending={create.isPending}
        serverError={create.error}
        onSubmit={(input) => {
          create.mutate(input, {
            onSuccess: (request) => {
              setCreated(request);
            },
          });
        }}
      />
    </section>
  );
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
        <Link to="/requests">Back to requests</Link>
      </p>
    </>
  );
}
