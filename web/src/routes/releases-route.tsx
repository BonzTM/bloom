import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  Link,
  useLocation,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";
import { KEEP_PLACE } from "../app/keep-place.js";
import { AsyncStatus } from "../components/async-status.js";
import { EmptyState, PageHead } from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import {
  NoClientFor,
  ReleaseActions,
} from "../features/downloads/components/send-release.js";
import { useBlockFound } from "../features/downloads/hooks/blocked-queries.js";
import {
  useDownloadTargets,
  useSendRelease,
} from "../features/downloads/hooks/send-queries.js";
import type {
  Release,
  ReleaseQuery,
  ReleaseSearch,
} from "../features/indexers/api/release-schemas.js";
import {
  describeQuery,
  summaryText,
  titleQuery,
} from "../features/indexers/components/release-format.js";
import { ReleaseSearchForm } from "../features/indexers/components/release-search-form.js";
import { ReleasesTable } from "../features/indexers/components/releases-table.js";
import { keepFile } from "../features/indexers/components/save-release.js";
import { SearchedSites } from "../features/indexers/components/searched-sites.js";
import {
  useReleases,
  useReleaseSearch,
  useSaveRelease,
  useStartReleaseSearch,
} from "../features/indexers/hooks/release-queries.js";
import {
  isModuleOff,
  useModuleOn,
  useModulesOn,
} from "../features/modules/hooks/modules-queries.js";
import { PROVIDER_ID_PATTERN } from "../features/requests/api/metadata-schemas.js";
import {
  ActionFailed,
  LoadFailed,
  Pager,
  SignInNotConfirmed,
} from "../features/requests/components/list-states.js";
import {
  useMovie,
  useSeries,
} from "../features/requests/hooks/requests-queries.js";
import { describeAuthorityError } from "../lib/api/authority-errors.js";
import { accessDenial, ApiError } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// Finds releases at all sites at once. A search has its own address, so a reload shows it
// again and starts nothing.
export default function ReleasesRoute(): ReactNode {
  usePageTitle(pageTitle("Find releases"));
  const session = useSession().data;
  return session === undefined || session === null ? null : (
    <ReleasesPage
      key={session.account.id}
      accountId={session.account.id}
      mayChangeSites={hasPermission(
        session.permissions,
        permissions.adminSettings,
      )}
      mayManage={hasPermission(
        session.permissions,
        permissions.downloadsManage,
      )}
    />
  );
}

type PageProps = Readonly<{ accountId: string; mayChangeSites: boolean }>;

// How to send a result. The targets are missing until they are there, and for somebody who
// may not send.
type Sending = Readonly<{
  targets: ReturnType<typeof useDownloadTargets>;
  send: ReturnType<typeof useSendRelease>;
  block: ReturnType<typeof useBlockFound>;
}>;

function useSending(
  accountId: string,
  mayManage: boolean,
): Readonly<{ sending: Sending | undefined; lost: string | undefined }> {
  const maySend = useModulesOn().includes("downloaders") && mayManage;
  const targets = useDownloadTargets(accountId, maySend);
  const send = useSendRelease(accountId);
  const block = useBlockFound(accountId);
  const sendDenial = accessDenial(send.error);
  const blockDenial = accessDenial(block.error);
  useSessionRecheck(
    sendDenial !== undefined || blockDenial !== undefined,
    Math.max(send.submittedAt, block.submittedAt),
  );
  return {
    sending: maySend ? { targets, send, block } : undefined,
    // The button goes with the permission, so its row cannot say why.
    lost:
      sendDenial === "forbidden"
        ? "You may not send releases any more. Nothing was sent."
        : blockDenial === "forbidden"
          ? "You may not block releases any more. Nothing was blocked."
          : undefined,
  };
}

function ReleasesPage({
  accountId,
  mayChangeSites,
  mayManage,
}: PageProps & Readonly<{ mayManage: boolean }>): ReactNode {
  const { sending, lost } = useSending(accountId, mayManage);
  const { id } = useParams();
  const navigate = useNavigate();
  const moduleOn = useModuleOn(accountId, "indexers");
  const search = useReleaseSearch(accountId, moduleOn ? id : undefined);
  const [startedId, setStartedId] = useState<string>();
  const start = useStartReleaseSearch(accountId);
  const stillHere = useStillHere();
  const startSearch = (query: ReleaseQuery): void => {
    const isHere = stillHere();
    // These callbacks end with the page, and the check is for the other addresses of it. A
    // late answer never takes somebody away from where they went.
    start.mutate(query, {
      onSuccess: ({ id: next }) => {
        if (isHere()) {
          setStartedId(next);
          void navigate(`/releases/${next}`, KEEP_PLACE);
        }
      },
    });
  };
  // What was refused while the module was off says nothing about now.
  const { reset: forgetStart } = start;
  useEffect(() => {
    if (moduleOn) {
      forgetStart();
    }
  }, [moduleOn, forgetStart]);
  const titled = useTitleFromLink(accountId, id === undefined);
  const from =
    id === undefined || isGone(search.error)
      ? titled.query
      : search.data?.query;
  const denial = accessDenial(search.error) ?? accessDenial(start.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(search.errorUpdatedAt, start.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (!moduleOn || isModuleOff(search.error)) {
    return <SearchIsOff mayChange={mayChangeSites} />;
  }
  return (
    <>
      <PageHead
        title="Find releases"
        intro={
          sending === undefined
            ? "Asks every site that is on. Save a file to give it to your download client."
            : "Asks every site that is on. Send a release to your download client, or save its file."
        }
      />
      <section className="card" aria-label="What to look for">
        {titled.loading ? (
          <AsyncStatus>Loading the title…</AsyncStatus>
        ) : (
          <>
            {titled.failed ? (
              <p role="alert">
                The title could not be loaded. Search for its name instead.
              </p>
            ) : null}
            <ReleaseSearchForm
              key={`${id ?? "new"}/${from === undefined ? "" : JSON.stringify(from)}`}
              from={from}
              pending={start.isPending}
              failure={describeStartError(start.error)}
              onSearch={startSearch}
            />
          </>
        )}
      </section>
      {id === undefined ? null : (
        <SearchOutcome
          key={id}
          accountId={accountId}
          search={search}
          unconfirmed={denial === "unauthenticated"}
          mayChangeSites={mayChangeSites}
          takesFocus={startedId === id}
          sending={sending}
          lostSending={lost}
        />
      )}
    </>
  );
}

// The title that a title page names in the link, with the IDs that the sites know.
function useTitleFromLink(
  accountId: string,
  wanted: boolean,
): Readonly<{
  query: ReleaseQuery | undefined;
  loading: boolean;
  failed: boolean;
}> {
  const [parameters] = useSearchParams();
  const named = (kind: string): string => {
    const value = parameters.get(kind) ?? "";
    return wanted && PROVIDER_ID_PATTERN.test(value) ? value : "";
  };
  const movieId = named("movie");
  const seriesId = movieId === "" ? named("series") : "";
  const movie = useMovie(accountId, movieId, movieId !== "");
  const series = useSeries(accountId, seriesId, seriesId !== "");
  if (movieId === "" && seriesId === "") {
    return { query: undefined, loading: false, failed: false };
  }
  const title = movieId === "" ? series : movie;
  return {
    query: title.data === undefined ? undefined : titleQuery(title.data),
    loading: title.isPending,
    failed: title.isError && title.data === undefined,
  };
}

// Whether there is no such search for this account. It can be one of somebody else who
// used this browser before.
function isGone(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    (error.code === "not_found" || error.code === "validation_failed")
  );
}

// Remembers an address, to ask later whether the page is still there.
function useStillHere(): () => () => boolean {
  const { key } = useLocation();
  const current = useRef(key);
  useEffect(() => {
    current.current = key;
  }, [key]);
  return () => {
    const then = current.current;
    return () => current.current === then;
  };
}

function describeStartError(error: unknown): string | undefined {
  if (error instanceof ApiError) {
    if (error.code === "too_many_searches") {
      return "Three of your searches still run. Wait until one has ended.";
    }
    if (isModuleOff(error)) {
      return "Indexers is off, so no search started.";
    }
    if (error.code === "validation_failed") {
      return "Bloom cannot search for this. Check what you entered.";
    }
  }
  return describeAuthorityError(error, "The search did not start. Try again.");
}

function SearchOutcome({
  accountId,
  search,
  unconfirmed,
  mayChangeSites,
  takesFocus,
  sending,
  lostSending,
}: PageProps &
  Readonly<{
    search: ReturnType<typeof useReleaseSearch>;
    unconfirmed: boolean;
    takesFocus: boolean;
    sending: Sending | undefined;
    lostSending: string | undefined;
  }>): ReactNode {
  const heading = useRef<HTMLHeadingElement>(null);
  // The form that had the focus is a new one now. A reload leaves the focus alone.
  useEffect(() => {
    if (takesFocus) {
      heading.current?.focus();
    }
  }, [takesFocus]);
  const code = search.error instanceof ApiError ? search.error.code : undefined;
  return (
    <section className="card" aria-labelledby="release-results">
      <h2 id="release-results" tabIndex={-1} ref={heading}>
        {search.data === undefined || isGone(search.error)
          ? "Results"
          : `Results for ${describeQuery(search.data.query) || "this title"}`}
      </h2>
      {code === "search_expired" ? (
        <p>These results are gone. Bloom deletes them after 24 hours.</p>
      ) : isGone(search.error) ? (
        <p>There is no such search of yours.</p>
      ) : unconfirmed ? (
        <SignInNotConfirmed noun="results" onRetry={search.refetch} />
      ) : search.data === undefined ? (
        search.isError ? (
          <LoadFailed noun="results" onRetry={search.refetch} />
        ) : (
          <AsyncStatus>Loading the search…</AsyncStatus>
        )
      ) : (
        <>
          <ActionFailed summary={lostSending} />
          <Found
            accountId={accountId}
            search={search.data}
            lost={search.isError && !search.data.finished}
            mayChangeSites={mayChangeSites}
            sending={sending}
          />
        </>
      )}
    </section>
  );
}

function Found({
  accountId,
  search,
  lost,
  mayChangeSites,
  sending,
}: PageProps &
  Readonly<{
    search: ReleaseSearch;
    lost: boolean;
    sending: Sending | undefined;
  }>): ReactNode {
  const releases = useReleases(accountId, search);
  const save = useSaveRelease(accountId, keepFile);
  useSessionRecheck(accessDenial(save.error) !== undefined, save.submittedAt);
  const items = releases.data?.pages.flatMap((page) => page.items) ?? [];
  const summary = summaryText(search);
  return (
    <>
      <p>{summary}</p>
      {/* Heard once at the end, and not with each site. */}
      <p role="status" className="visually-hidden">
        {search.finished ? `The search has ended. ${summary}` : ""}
      </p>
      {lost ? (
        <p role="alert">
          Bloom does not answer at the moment. The search goes on, and this page
          tries again.
        </p>
      ) : null}
      {search.finished && search.sites.length === 0 && mayChangeSites ? (
        <p>
          <Link to="/admin/indexers">Open Indexers</Link>
        </p>
      ) : null}
      <SearchedSites sites={search.sites} mayChangeSites={mayChangeSites} />
      {search.found === 0 ? null : items.length > 0 ? (
        <>
          <SendingNotice
            sending={sending}
            releases={items}
            mayAdd={mayChangeSites}
          />
          <ReleasesTable
            releases={items}
            save={save}
            send={sendCell(sending)}
          />
        </>
      ) : releases.isError ? (
        <LoadFailed noun="releases" onRetry={releases.refetch} />
      ) : (
        <AsyncStatus>Loading the releases…</AsyncStatus>
      )}
      <Pager
        noun="releases"
        hasMore={search.finished && releases.hasNextPage}
        loading={releases.isFetchingNextPage}
        failed={releases.isFetchNextPageError}
        refreshing={releases.isPlaceholderData}
        onMore={releases.fetchNextPage}
      />
    </>
  );
}

function sendCell(
  sending: Sending | undefined,
): ((release: Release) => ReactNode) | undefined {
  const targets = sending?.targets.data;
  return sending === undefined || targets === undefined || targets.length === 0
    ? undefined
    : (release) => (
        <ReleaseActions
          release={release}
          targets={targets}
          send={sending.send}
          block={sending.block}
        />
      );
}

// Why there is no button to send, where somebody would look for one.
function SendingNotice({
  sending,
  releases,
  mayAdd,
}: Readonly<{
  sending: Sending | undefined;
  releases: readonly Release[];
  mayAdd: boolean;
}>): ReactNode {
  const targets = sending?.targets;
  if (targets === undefined) {
    return null;
  }
  if (targets.data === undefined) {
    return targets.isError ? (
      <LoadFailed noun="download clients" onRetry={targets.refetch} />
    ) : null;
  }
  return (
    <NoClientFor releases={releases} targets={targets.data} mayAdd={mayAdd} />
  );
}

function SearchIsOff({
  mayChange,
}: Readonly<{ mayChange: boolean }>): ReactNode {
  return (
    <>
      <PageHead title="Find releases" />
      <EmptyState
        action={
          mayChange ? (
            <Link to="/admin/modules" className="btn btn-primary">
              Open Modules
            </Link>
          ) : undefined
        }
      >
        Indexers is off, so Bloom asks no site.
      </EmptyState>
    </>
  );
}
