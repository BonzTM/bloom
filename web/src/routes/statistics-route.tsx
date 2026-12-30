import { useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import type { StatsParams } from "../features/playback/api/stats-schemas.js";
import {
  browserTimeZone,
  MetricSwitch,
  StatsControls,
  type LibraryFilter,
} from "../features/playback/components/stats-controls.js";
import {
  ConcurrencyChart,
  MusicList,
  TranscodeReasons,
} from "../features/playback/components/stats-streams.js";
import {
  DEFAULT_WINDOW,
  windowParams,
  type StatsMetric,
} from "../features/playback/components/stats-window.js";
import {
  BreakdownCharts,
  DailyCharts,
  LibrariesChart,
  PatternCharts,
  ReportFailed,
  TitleCharts,
  TotalsCards,
  UsersChart,
} from "../features/playback/components/stats-panels.js";
import { useMediaServers } from "../features/media-servers/hooks/media-servers-queries.js";
import {
  useStatsConcurrency,
  useStatsDaily,
  useStatsLibraries,
  useStatsOverview,
  useStatsPatterns,
  useStatsTitles,
} from "../features/playback/hooks/stats-queries.js";
import { TitleTiles } from "../features/playback/components/title-tiles.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function StatisticsRoute(): ReactNode {
  usePageTitle(pageTitle("Statistics"));
  const session = useSession();
  const accountId = session.data?.account.id;
  const canListServers =
    session.data !== undefined &&
    session.data !== null &&
    hasPermission(session.data.permissions, permissions.adminSettings);
  if (accountId === undefined) {
    return null;
  }
  return (
    <StatisticsPage
      key={accountId}
      accountId={accountId}
      canListServers={canListServers}
    />
  );
}

function StatisticsPage({
  accountId,
  canListServers,
}: Readonly<{ accountId: string; canListServers: boolean }>): ReactNode {
  const [window, setWindow] = useState(DEFAULT_WINDOW);
  const [serverId, setServerId] = useState<string | undefined>(undefined);
  const [library, setLibrary] = useState<LibraryFilter | undefined>(undefined);
  const timeZone = useMemo(() => browserTimeZone(), []);
  const params: StatsParams = useMemo(
    () => ({
      ...windowParams(window),
      timeZone,
      ...(library === undefined
        ? serverId === undefined
          ? {}
          : { mediaServerId: serverId }
        : { mediaServerId: library.serverId, libraryId: library.id }),
    }),
    [window, library, serverId, timeZone],
  );
  // The library ranking is never filtered by library: it is the list the
  // filter chooses from and shows how the chosen one compares.
  const libraryParams: StatsParams = useMemo(
    () => ({
      ...windowParams(window),
      timeZone,
      ...(serverId === undefined ? {} : { mediaServerId: serverId }),
    }),
    [window, serverId, timeZone],
  );
  const overview = useStatsOverview(accountId, params);
  const daily = useStatsDaily(accountId, params);
  const concurrency = useStatsConcurrency(accountId, params);
  const patterns = useStatsPatterns(accountId, params);
  const [metric, setMetric] = useState<StatsMetric>("plays");
  const libraries = useStatsLibraries(accountId, libraryParams);
  const popularMovies = useStatsTitles(
    accountId,
    params,
    "movie",
    "unique_users",
  );
  const popularSeries = useStatsTitles(
    accountId,
    params,
    "series",
    "unique_users",
  );
  const servers = useMediaServers(canListServers ? accountId : undefined);
  const denial =
    accessDenial(overview.error) ??
    accessDenial(daily.error) ??
    accessDenial(patterns.error) ??
    accessDenial(concurrency.error) ??
    accessDenial(libraries.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(
      overview.errorUpdatedAt,
      daily.errorUpdatedAt,
      patterns.errorUpdatedAt,
      concurrency.errorUpdatedAt,
      libraries.errorUpdatedAt,
    ),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  const serverOptions = (servers.data?.pages ?? []).flatMap((page) =>
    page.items.map((s) => ({ id: s.id, name: s.name })),
  );
  const libraryChoices = (libraries.data?.items ?? [])
    .filter((item) => item.library_id !== "")
    .map((item) => ({
      serverId: item.media_server_id,
      id: item.library_id,
      name: item.library_name,
    }));
  return (
    <>
      <h1>Statistics</h1>
      <p className="page-intro">
        What people watch, who watches most, and when. A play is one recorded
        watch; watch time is the time a session was actually playing.{" "}
        <Link to="/admin/playback">See what is playing now.</Link>
      </p>
      <StatsControls
        window={window}
        onWindowChange={setWindow}
        servers={serverOptions}
        serverId={serverId}
        onServerChange={(id) => {
          setServerId(id);
          setLibrary(undefined);
        }}
        libraries={libraryChoices}
        library={library}
        onLibraryChange={(next) => {
          setLibrary(next);
          if (next !== undefined) {
            setServerId(next.serverId);
          }
        }}
        timeZone={timeZone}
      />
      {denial === "unauthenticated" ? (
        <AsyncStatus kind="alert">
          Statistics could not be loaded because your sign-in could not be
          confirmed.
        </AsyncStatus>
      ) : (
        <>
          <section aria-labelledby="totals-heading" className="card">
            <h2 id="totals-heading">Totals</h2>
            {overview.status === "pending" ? (
              <AsyncStatus>Loading totals…</AsyncStatus>
            ) : overview.status === "error" ? (
              <ReportFailed what="Totals" onRetry={overview.refetch} />
            ) : (
              <>
                <TotalsCards totals={overview.data.totals} />
                <TitleCharts titles={overview.data.titles} />
                <MusicList titles={overview.data.titles} linked />
                <UsersChart users={overview.data.users} />
                <BreakdownCharts
                  clients={overview.data.clients}
                  devices={overview.data.devices}
                  playMethods={overview.data.play_methods}
                />
                <TranscodeReasons
                  reasons={overview.data.transcode_reasons}
                  history={{
                    window: overview.data.window,
                    libraryId: library?.id,
                  }}
                />
              </>
            )}
          </section>
          <section aria-labelledby="popular-heading" className="card">
            <h2 id="popular-heading">Most popular</h2>
            <p className="section-intro">
              Ranked by how many different people watched, not by how often.
            </p>
            <PopularTiles kind="movie" query={popularMovies} />
            <PopularTiles kind="series" query={popularSeries} />
          </section>
          <section aria-labelledby="libraries-heading" className="card">
            <h2 id="libraries-heading">Libraries</h2>
            {libraries.status === "pending" ? (
              <AsyncStatus>Loading libraries…</AsyncStatus>
            ) : libraries.status === "error" ? (
              <ReportFailed what="Libraries" onRetry={libraries.refetch} />
            ) : (
              <LibrariesChart libraries={libraries.data.items} />
            )}
          </section>
          <section aria-labelledby="daily-heading" className="card">
            <div className="section-head">
              <h2 id="daily-heading">Over time</h2>
              <MetricSwitch metric={metric} onChange={setMetric} />
            </div>
            <div className="chart-grid">
              <div>
                {" "}
                {daily.status === "pending" ? (
                  <AsyncStatus>Loading the daily series…</AsyncStatus>
                ) : daily.status === "error" ? (
                  <ReportFailed
                    what="The daily series"
                    onRetry={daily.refetch}
                  />
                ) : (
                  <DailyCharts
                    items={daily.data.items}
                    metric={metric}
                    bucket={daily.data.window.bucket}
                  />
                )}
              </div>
              <div>
                {" "}
                {concurrency.status === "pending" ? (
                  <AsyncStatus>Loading simultaneous streams…</AsyncStatus>
                ) : concurrency.status === "error" ? (
                  <ReportFailed
                    what="Simultaneous streams"
                    onRetry={concurrency.refetch}
                  />
                ) : (
                  <ConcurrencyChart report={concurrency.data} />
                )}
              </div>
            </div>
          </section>
          <section aria-labelledby="patterns-heading" className="card">
            <h2 id="patterns-heading">When people watch</h2>
            {patterns.status === "pending" ? (
              <AsyncStatus>Loading patterns…</AsyncStatus>
            ) : patterns.status === "error" ? (
              <ReportFailed what="Patterns" onRetry={patterns.refetch} />
            ) : (
              <PatternCharts patterns={patterns.data} metric={metric} />
            )}
          </section>
        </>
      )}
    </>
  );
}

function PopularTiles({
  kind,
  query,
}: Readonly<{
  kind: "movie" | "series";
  query: ReturnType<typeof useStatsTitles>;
}>): ReactNode {
  const title =
    kind === "movie" ? "Most popular movies" : "Most popular series";
  if (query.status === "pending") {
    return <AsyncStatus>Loading {title.toLowerCase()}…</AsyncStatus>;
  }
  if (query.status === "error") {
    return <ReportFailed what={title} onRetry={query.refetch} />;
  }
  return (
    <TitleTiles title={title} titles={query.data.items} metric="unique_users" />
  );
}
