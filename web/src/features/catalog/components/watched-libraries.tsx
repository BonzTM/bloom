import type { ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import type {
  StatsLibrary,
  StatsParams,
  StatsUser,
} from "../../playback/api/stats-schemas.js";
import { browserTimeZone } from "../../playback/components/stats-controls.js";
import { ReportFailed } from "../../playback/components/stats-panels.js";
import {
  useStatsLibraries,
  useStatsUsers,
} from "../../playback/hooks/stats-queries.js";
import type { CatalogLibrarySummary, Library } from "../api/catalog-schemas.js";
import { useCatalogSummary } from "../hooks/catalog-queries.js";
import { LibraryCards } from "./library-cards.js";

// The media servers and the names of their libraries belong to the settings.
// An account that may only read statistics gets both from what was watched.

function allTime(mediaServerId?: string): StatsParams {
  return {
    range: "all",
    timeZone: browserTimeZone(),
    ...(mediaServerId === undefined ? {} : { mediaServerId }),
  };
}

// A library whose name nobody knows, such as one that was removed.
export function libraryFallbackName(libraryId: string): string {
  return `Library ${libraryId.slice(0, 8)}`;
}

// A library that nobody has watched has no name here, only its ID.
export function namedLibrary(
  watched: readonly StatsLibrary[],
  serverId: string,
  libraryId: string,
): Library {
  const known = watched.find(
    (item) =>
      item.media_server_id === serverId && item.library_id === libraryId,
  );
  const name = known?.library_name ?? "";
  return {
    id: libraryId,
    name: name === "" ? libraryFallbackName(libraryId) : name,
    type: "",
  };
}

export function useWatchedLibraries(
  accountId: string,
  serverId: string,
  enabled: boolean,
) {
  return useStatsLibraries(accountId, allTime(serverId), enabled);
}

export function useWatchedServers(accountId: string) {
  return {
    libraries: useStatsLibraries(accountId, allTime()),
    users: useStatsUsers(accountId, allTime()),
  };
}

export function WatchedLibraries({
  accountId,
  libraries,
  users,
  windowDays,
}: Readonly<{
  accountId: string;
  libraries: readonly StatsLibrary[];
  users: readonly StatsUser[];
  windowDays: number;
}>): ReactNode {
  const watched = libraries.filter((item) => item.library_id !== "");
  // Both reports are needed: each one lists only the most active entries.
  const serverIds = [
    ...new Set([...users, ...libraries].map((item) => item.media_server_id)),
  ];
  return (
    <>
      <p>
        The libraries of a media server are listed once somebody has watched
        something on it.
      </p>
      {serverIds.map((serverId) => (
        <WatchedServer
          key={serverId}
          accountId={accountId}
          serverId={serverId}
          serverName={
            users.find((user) => user.media_server_id === serverId)
              ?.media_server_name ?? "Media server"
          }
          watched={watched}
          windowDays={windowDays}
        />
      ))}
    </>
  );
}

function WatchedServer({
  accountId,
  serverId,
  serverName,
  watched,
  windowDays,
}: Readonly<{
  accountId: string;
  serverId: string;
  serverName: string;
  watched: readonly StatsLibrary[];
  windowDays: number;
}>): ReactNode {
  const summary = useCatalogSummary(accountId, serverId, windowDays);
  const headingId = `libraries-${serverId}`;
  return (
    <section aria-labelledby={headingId} className="card">
      <h2 id={headingId}>{serverName}</h2>
      {summary.status === "pending" ? (
        <AsyncStatus>Loading libraries…</AsyncStatus>
      ) : summary.status === "error" ? (
        <ReportFailed what="The catalog" onRetry={summary.refetch} />
      ) : (
        <LibraryCards
          serverId={serverId}
          serverName={serverName}
          libraries={librariesOf(summary.data, watched, serverId)}
          summaries={summary.data}
        />
      )}
    </section>
  );
}

// The catalog lists every library that holds something, watched or not.
function librariesOf(
  summaries: readonly CatalogLibrarySummary[],
  watched: readonly StatsLibrary[],
  serverId: string,
): readonly Library[] {
  return summaries
    .map((summary) => namedLibrary(watched, serverId, summary.library_id))
    .sort((a, b) => a.name.localeCompare(b.name));
}
