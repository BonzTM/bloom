import { useState, type ReactNode } from "react";
import { useParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import type { MetadataCollection } from "../features/requests/api/collection-schemas.js";
import { readEntityId } from "../features/requests/api/person-schemas.js";
import { backdropUrl, Poster } from "../features/requests/components/poster.js";
import { describeSearchError } from "../features/requests/components/request-errors.js";
import { RequestMissing } from "../features/requests/components/request-missing.js";
import { SideDrawer } from "../features/requests/components/side-drawer.js";
import { titleMark } from "../features/requests/components/title-card.js";
import { TitleGrid } from "../features/requests/components/title-grid.js";
import { useCollection } from "../features/requests/hooks/browse-queries.js";
import { useRequestMany } from "../features/requests/hooks/request-many.js";
import { useRequestProfiles } from "../features/requests/hooks/requests-queries.js";
import { accessDenial, ApiError } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { NotFoundRoute } from "./not-found-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// Every film of a collection in release order, and one action to request
// the ones nobody has asked for yet.
export default function CollectionRoute(): ReactNode {
  const id = readEntityId(useParams().id ?? "");
  const accountId = useSession().data?.account.id;
  if (id === undefined) {
    return <NotFoundRoute />;
  }
  return accountId === undefined ? null : (
    <CollectionPage
      key={`${accountId}-${String(id)}`}
      accountId={accountId}
      id={id}
    />
  );
}

function CollectionPage({
  accountId,
  id,
}: Readonly<{ accountId: string; id: number }>): ReactNode {
  const collection = useCollection(accountId, id);
  const missing =
    collection.error instanceof ApiError && collection.error.status === 404;
  usePageTitle(
    pageTitle(
      collection.data?.name ?? (missing ? "Page not found" : "Collection"),
    ),
  );
  const denial = accessDenial(collection.error);
  useSessionRecheck(denial !== undefined, collection.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (collection.status === "pending") {
    return <AsyncStatus>Loading the collection…</AsyncStatus>;
  }
  if (collection.data === undefined) {
    if (missing) {
      return <NotFoundRoute />;
    }
    return (
      <>
        <h1>Collection unavailable</h1>
        <AsyncStatus kind="alert">
          {describeSearchError(collection.error)}
        </AsyncStatus>
        <button
          type="button"
          onClick={() => {
            void collection.refetch();
          }}
        >
          Retry
        </button>
      </>
    );
  }
  return <CollectionView accountId={accountId} collection={collection.data} />;
}

function CollectionView({
  accountId,
  collection,
}: Readonly<{
  accountId: string;
  collection: MetadataCollection;
}>): ReactNode {
  const backdrop = backdropUrl(collection.backdrop_path);
  return (
    <article className="title-page">
      <header
        className={
          backdrop === undefined ? "title-hero" : "title-hero has-backdrop"
        }
        style={
          backdrop === undefined
            ? undefined
            : { backgroundImage: `url("${backdrop}")` }
        }
      >
        <div className="title-hero-inner">
          <div className="title-poster">
            <Poster
              posterPath={collection.poster_path}
              title={collection.name}
              size="w500"
            />
          </div>
          <div className="title-heading">
            <h1>{collection.name}</h1>
            <p className="title-genres">{filmCount(collection.parts.length)}</p>
          </div>
          <div className="title-actions">
            <MissingFilms accountId={accountId} collection={collection} />
          </div>
        </div>
      </header>
      {collection.overview === "" ? null : (
        <p className="title-overview">{collection.overview}</p>
      )}
      <section aria-labelledby="collection-films">
        <h2 id="collection-films">Films</h2>
        {collection.parts.length === 0 ? (
          <p>TMDB lists no films in this collection yet.</p>
        ) : (
          <TitleGrid label="Films" titles={collection.parts} />
        )}
      </section>
    </article>
  );
}

function filmCount(count: number): string {
  return count === 1 ? "1 film" : `${String(count)} films`;
}

// The progress lives here and not in the drawer, so closing the drawer
// neither stops the requests nor forgets how they went. The films stay the
// ones the drawer opened with while their states refresh behind it.
function MissingFilms({
  accountId,
  collection,
}: Readonly<{
  accountId: string;
  collection: MetadataCollection;
}>): ReactNode {
  const missing = collection.parts.filter(
    (film) => titleMark(film.request_state) === undefined,
  );
  const profiles = useRequestProfiles(accountId);
  const { outcomes, running, start } = useRequestMany(accountId);
  const [films, setFilms] = useState<typeof missing>();
  if (missing.length === 0 && films === undefined && !running) {
    return null;
  }
  return (
    <>
      <button
        type="button"
        className="btn-primary"
        aria-haspopup="dialog"
        onClick={() => {
          setFilms((current) =>
            running && current !== undefined ? current : missing,
          );
        }}
      >
        {running
          ? "Requesting films…"
          : `Request ${missingLabel(missing.length)}`}
      </button>
      {films === undefined ? null : (
        <SideDrawer
          title="Request missing films"
          onClose={() => {
            setFilms(undefined);
          }}
        >
          <RequestMissing
            films={films}
            profiles={profiles}
            outcomes={outcomes}
            running={running}
            onStart={(wanted, profileId) => {
              void start(wanted, profileId);
            }}
          />
        </SideDrawer>
      )}
    </>
  );
}

function missingLabel(count: number): string {
  return count === 1 ? "1 missing film" : `${String(count)} missing films`;
}
