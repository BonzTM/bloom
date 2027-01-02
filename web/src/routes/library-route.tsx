import type { ReactNode } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import { BarChart } from "../components/charts/bar-chart.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { ItemTiles } from "../features/catalog/components/item-tiles.js";
import { LibraryGrowth } from "../features/catalog/components/library-growth.js";
import {
  LibraryControls,
  SORT_LABELS,
  StaleWindowSelect,
} from "../features/catalog/components/library-controls.js";
import {
  libraryFallbackName,
  namedLibrary,
  useWatchedLibraries,
} from "../features/catalog/components/watched-libraries.js";
import {
  catalogItemsParams,
  libraryViewParams,
  readLibraryView,
  type LibraryView,
} from "../features/catalog/components/library-view.js";
import {
  useCatalogItems,
  useCatalogSummary,
  useLibraries,
  useLibraryGenres,
  useRecentItems,
  useStaleItems,
} from "../features/catalog/hooks/catalog-queries.js";
import { ReportFailed } from "../features/playback/components/stats-panels.js";
import { Pager } from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { NotFoundRoute } from "./not-found-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

const WINDOW_DAYS = 30;

// One library: recently added, its titles (searchable and sortable), genres,
// and what nobody has played in a while.
export default function LibraryRoute(): ReactNode {
  const { serverId = "", libraryId = "" } = useParams();
  const session = useSession();
  const accountId = session.data?.account.id;
  if (serverId === "" || libraryId === "") {
    return <NotFoundRoute />;
  }
  if (accountId === undefined) {
    return null;
  }
  return (
    <LibraryPage
      key={`${accountId}/${serverId}/${libraryId}`}
      accountId={accountId}
      canListLibraries={hasPermission(
        session.data?.permissions ?? [],
        permissions.adminSettings,
      )}
      serverId={serverId}
      libraryId={libraryId}
    />
  );
}

type LibraryPageProps = Readonly<{
  accountId: string;
  canListLibraries: boolean;
  serverId: string;
  libraryId: string;
}>;

function LibraryPage({
  accountId,
  canListLibraries,
  serverId,
  libraryId,
}: LibraryPageProps): ReactNode {
  const [params, setParams] = useSearchParams();
  const view = readLibraryView(params);
  const change = (patch: Partial<LibraryView>): void => {
    setParams(libraryViewParams({ ...view, ...patch }), { replace: true });
  };
  const libraries = useLibraries(
    accountId,
    canListLibraries ? serverId : undefined,
  );
  const watched = useWatchedLibraries(accountId, serverId, !canListLibraries);
  const items = useCatalogItems(
    accountId,
    serverId,
    libraryId,
    catalogItemsParams(view),
  );
  const summary = useCatalogSummary(accountId, serverId, WINDOW_DAYS);
  const recent = useRecentItems(accountId, serverId, libraryId);
  const genres = useLibraryGenres(accountId, serverId, libraryId, WINDOW_DAYS);
  const stale = useStaleItems(accountId, serverId, libraryId, view.stale);
  const named = canListLibraries ? libraries : watched;
  const known = canListLibraries
    ? libraries.data &&
      (libraries.data.find((library) => library.id === libraryId)?.name ??
        libraryFallbackName(libraryId))
    : watched.data &&
      namedLibrary(watched.data.items, serverId, libraryId).name;
  const name = known ?? "Library";
  const types =
    summary.data?.find((library) => library.library_id === libraryId)?.types ??
    [];
  usePageTitle(pageTitle(name));
  const denial = accessDenial(items.error) ?? accessDenial(libraries.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(items.errorUpdatedAt, libraries.errorUpdatedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <p>
        <Link to="/admin/libraries">Back to libraries</Link>
      </p>
      <h1>{name}</h1>
      {named.status === "error" && named.data === undefined ? (
        <ReportFailed
          what="The name of this library"
          onRetry={() => named.refetch()}
        />
      ) : null}
      <section aria-labelledby="recent-heading" className="card library-recent">
        <h2 id="recent-heading">Recently added</h2>
        {recent.status === "pending" ? (
          <AsyncStatus>Loading recently added…</AsyncStatus>
        ) : recent.status === "error" ? (
          <ReportFailed what="Recently added" onRetry={recent.refetch} />
        ) : (
          <ItemTiles
            title="Newest items"
            items={recent.data}
            empty="Nothing has been added since the catalog was walked."
          />
        )}
      </section>
      <section aria-labelledby="items-heading" className="card">
        <h2 id="items-heading">Browse {known ?? "this library"}</h2>
        <LibraryControls view={view} types={types} onChange={change} />
        {items.status === "pending" ? (
          <AsyncStatus>Loading items…</AsyncStatus>
        ) : items.status === "error" && items.data === undefined ? (
          <ReportFailed what="The items" onRetry={items.refetch} />
        ) : (
          <>
            <ItemTiles
              title={`Items by ${SORT_LABELS[view.sort].toLowerCase()}`}
              items={items.data.pages.flatMap((page) => page.items)}
              empty={emptyItems(view)}
              lastPlayed={view.sort === "last_played"}
            />
            <Pager
              noun="items"
              hasMore={items.hasNextPage}
              loading={items.isFetchingNextPage}
              failed={items.isFetchNextPageError}
              onMore={items.fetchNextPage}
            />
          </>
        )}
      </section>
      <LibraryGrowth
        accountId={accountId}
        serverId={serverId}
        libraryId={libraryId}
      />
      <section aria-labelledby="genres-heading" className="card">
        <h2 id="genres-heading">Genres</h2>
        {genres.status === "pending" ? (
          <AsyncStatus>Loading genres…</AsyncStatus>
        ) : genres.status === "error" ? (
          <ReportFailed what="Genres" onRetry={genres.refetch} />
        ) : (
          <div className="chart-grid">
            <BarChart
              title="Items by genre"
              labelHeading="Genre"
              valueHeading="Items"
              points={genres.data.map((g) => ({
                label: g.genre,
                value: g.items,
              }))}
            />
            <BarChart
              title="Plays by genre"
              labelHeading="Genre"
              valueHeading="Plays"
              points={genres.data.map((g) => ({
                label: g.genre,
                value: g.plays,
              }))}
            />
          </div>
        )}
      </section>
      <section aria-labelledby="stale-heading" className="card">
        <h2 id="stale-heading">Not played in {String(view.stale)} days</h2>
        <p className="section-intro">
          A series counts as played when any of its episodes was.
        </p>
        <StaleWindowSelect
          days={view.stale}
          onChange={(stale) => {
            change({ stale });
          }}
        />
        {stale.status === "pending" ? (
          <AsyncStatus>Loading stale items…</AsyncStatus>
        ) : stale.status === "error" && stale.data === undefined ? (
          <ReportFailed what="Stale items" onRetry={stale.refetch} />
        ) : (
          <>
            <ItemTiles
              title="Never or long unplayed"
              items={stale.data.pages.flatMap((page) => page.items)}
              empty={`Every title here was played in the last ${String(view.stale)} days.`}
              lastPlayed
            />
            <Pager
              noun="stale items"
              hasMore={stale.hasNextPage}
              loading={stale.isFetchingNextPage}
              failed={stale.isFetchNextPageError}
              onMore={stale.fetchNextPage}
            />
          </>
        )}
      </section>
    </>
  );
}

function emptyItems(view: LibraryView): string {
  if (view.name !== "") {
    return `Nothing here has “${view.name}” in its name.`;
  }
  if (view.removed) {
    return "Nothing has been removed from this library.";
  }
  return view.type === ""
    ? "This library has no titles in the catalog yet."
    : "This library has no items of this type.";
}
