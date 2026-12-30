import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";
import type { HistoryFilter } from "../api/playback-api.js";
import type {
  ActivityFilter,
  ActivityPage,
  HistoryPage,
  TimelinePage,
  Watch,
} from "../api/playback-schemas.js";
import { usePlaybackApi } from "../playback-context.js";

// Keys carry the account id: what one principal may see must never be served
// from another's cache. The `sessionScoped` meta flag lets the session owner
// drop these entries on sign-out.
export const playbackKeys = {
  all: ["playback"] as const,
  now: (accountId: string) => ["playback", "now", accountId] as const,
  history: (accountId: string, mediaServerId: string | undefined) =>
    ["playback", "history", accountId, mediaServerId ?? ""] as const,
  positions: (accountId: string, watchId: string) =>
    ["playback", "positions", accountId, watchId] as const,
  watch: (accountId: string, watchId: string) =>
    ["playback", "watch", accountId, watchId] as const,
  activity: (accountId: string, filter: ActivityFilter) =>
    ["playback", "activity", accountId, filter] as const,
  timeline: (
    accountId: string,
    serverId: string,
    mediaUserId: string,
    gapSeconds: number,
  ) =>
    [
      "playback",
      "timeline",
      accountId,
      serverId,
      mediaUserId,
      gapSeconds,
    ] as const,
};

// Live watches are short-lived by nature, so they are re-read on a fixed
// cadence while the page is open; nothing here is worth keeping stale.
export const NOW_PLAYING_REFRESH_MS = 10_000;

const firstPage: string | undefined = undefined;

export function useWatch(accountId: string, watchId: string) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: playbackKeys.watch(accountId, watchId),
    queryFn: ({ signal }) => api.watch(watchId, signal),
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

export function useWatchPositions(accountId: string, watchId: string) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: playbackKeys.positions(accountId, watchId),
    queryFn: ({ signal }) => api.positions(watchId, signal),
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

export function useNowPlaying(accountId: string) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: playbackKeys.now(accountId),
    queryFn: ({ signal }) => api.now(signal),
    staleTime: NOW_PLAYING_REFRESH_MS / 2,
    refetchInterval: NOW_PLAYING_REFRESH_MS,
    meta: { sessionScoped: true },
  });
}

// A deleted watch is part of every list, total, and catalog count, so all of
// them are read again.
export function useDeleteWatches() {
  const api = usePlaybackApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (watchIds: readonly string[]) => api.deleteWatches(watchIds),
    // Not awaited: the page of a deleted watch leaves before its reads run
    // again and find nothing.
    onSuccess: () => {
      for (const area of ["playback", "stats", "catalog"]) {
        void queryClient.invalidateQueries({ queryKey: [area] });
      }
    },
  });
}

// Neither command is retried: a second one could reach whatever the player
// started in the meantime. The list is read again so a stopped stream goes as
// soon as the server has noticed.
export function useStopWatch(accountId: string) {
  const api = usePlaybackApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (watchId: string) => api.stopWatch(watchId),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: playbackKeys.now(accountId) }),
  });
}

export function useMessageWatch() {
  const api = usePlaybackApi();
  return useMutation({
    mutationFn: (input: Readonly<{ watchId: string; text: string }>) =>
      api.messageWatch(input.watchId, input.text),
  });
}

// Every page of closed watches fetched so far for the signed-in account and
// the chosen server filter.
export function usePlaybackHistory(accountId: string, filter: HistoryFilter) {
  const api = usePlaybackApi();
  return useInfiniteQuery({
    queryKey: playbackKeys.history(accountId, filter.mediaServerId),
    queryFn: ({ pageParam, signal }) => api.history(filter, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: nextCursor,
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

function nextCursor(lastPage: HistoryPage): string | undefined {
  return lastPage.next_cursor === "" ? undefined : lastPage.next_cursor;
}

// Every page of activity fetched so far for the signed-in account and the
// filter; the filter is part of the key so each combination has its own pages.
export function useActivity(accountId: string, filter: ActivityFilter) {
  const api = usePlaybackApi();
  return useInfiniteQuery({
    queryKey: playbackKeys.activity(accountId, filter),
    queryFn: ({ pageParam, signal }) => api.activity(filter, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: nextActivityCursor,
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

export function useTimeline(
  accountId: string,
  serverId: string,
  mediaUserId: string,
  gapSeconds: number,
) {
  const api = usePlaybackApi();
  return useInfiniteQuery({
    queryKey: playbackKeys.timeline(
      accountId,
      serverId,
      mediaUserId,
      gapSeconds,
    ),
    queryFn: ({ pageParam, signal }) =>
      api.timeline(serverId, mediaUserId, gapSeconds, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: nextTimelineCursor,
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

function nextActivityCursor(lastPage: ActivityPage): string | undefined {
  return lastPage.next_cursor === "" ? undefined : lastPage.next_cursor;
}

function nextTimelineCursor(lastPage: TimelinePage): string | undefined {
  return lastPage.next_cursor === "" ? undefined : lastPage.next_cursor;
}

// The watch a person arrived from, if any list this account has loaded
// (playing now, history, activity) still holds it. Nothing is fetched here;
// the page shows it while the watch's own read is on its way, or when that
// read is not available.
export function useKnownWatch(
  accountId: string,
  id: string,
): Watch | undefined {
  const queryClient = useQueryClient();
  const entries = queryClient.getQueriesData({
    queryKey: ["playback"],
  });
  for (const [key, data] of entries) {
    if (key[2] !== accountId) {
      continue;
    }
    const found = watchesIn(data).find((watch) => watch.id === id);
    if (found !== undefined) {
      return found;
    }
  }
  return undefined;
}

function watchesIn(data: unknown): readonly Watch[] {
  if (data === null || typeof data !== "object") {
    return [];
  }
  if ("pages" in data) {
    const pages = (data as InfiniteData<{ items: readonly Watch[] }>).pages;
    return pages.flatMap((page) => page.items);
  }
  if ("items" in data && Array.isArray(data.items)) {
    const items = (data as { items: readonly Watch[] }).items;
    return items.filter(
      (item) => typeof item.id === "string" && "started_at" in item,
    );
  }
  return [];
}
