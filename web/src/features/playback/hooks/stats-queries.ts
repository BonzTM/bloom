import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type {
  StatsParams,
  StatsTitleKind,
  StatsTitleOrder,
} from "../api/stats-schemas.js";
import { usePlaybackApi } from "../playback-context.js";

// Keys carry the account id and every parameter the report was computed
// for; the `sessionScoped` meta flag lets the session owner drop these
// entries on sign-out.
export const statsKeys = {
  all: ["stats"] as const,
  report: (
    accountId: string,
    report: string,
    params: StatsParams,
    extra = "",
  ) =>
    [
      "stats",
      report,
      accountId,
      params.range ?? params.days ?? `${params.from ?? ""}/${params.to ?? ""}`,
      params.mediaServerId ?? "",
      params.libraryId ?? "",
      params.timeZone,
      extra,
    ] as const,
};

const STALE_MS = 30_000;

export function useStatsOverview(accountId: string, params: StatsParams) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(accountId, "overview", params),
    queryFn: ({ signal }) => api.statsOverview(params, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useStatsDaily(accountId: string, params: StatsParams) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(accountId, "daily", params),
    queryFn: ({ signal }) => api.statsDaily(params, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useStatsConcurrency(accountId: string, params: StatsParams) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(accountId, "concurrency", params),
    queryFn: ({ signal }) => api.statsConcurrency(params, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useStatsPatterns(accountId: string, params: StatsParams) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(accountId, "patterns", params),
    queryFn: ({ signal }) => api.statsPatterns(params, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useStatsTitles(
  accountId: string,
  params: StatsParams,
  kind: StatsTitleKind,
  order: StatsTitleOrder = "plays",
) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(accountId, "titles", params, `${kind}/${order}`),
    queryFn: ({ signal }) => api.statsTitles(params, kind, order, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useStatsLibraries(
  accountId: string,
  params: StatsParams,
  enabled = true,
) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(accountId, "libraries", params),
    queryFn: ({ signal }) => api.statsLibraries(params, signal),
    enabled,
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useStatsUsers(accountId: string, params: StatsParams) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(accountId, "users", params),
    queryFn: ({ signal }) => api.statsUsers(params, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useStatsMe(accountId: string, params: StatsParams) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(accountId, "me", params),
    queryFn: ({ signal }) => api.statsMe(params, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useMediaServerUsers(
  accountId: string,
  mediaServerId: string | undefined,
) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: [
      "stats",
      "server-users",
      accountId,
      mediaServerId ?? "",
    ] as const,
    queryFn: ({ signal }) => api.mediaServerUsers(mediaServerId ?? "", signal),
    enabled: mediaServerId !== undefined,
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

// Linking changes what "me" resolves to, so every own-stats query is dropped.
export function useLinkMediaUser(accountId: string) {
  const api = usePlaybackApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { mediaServerId: string; mediaUserId: string }) =>
      api.linkMediaUser(accountId, input.mediaServerId, input.mediaUserId),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: statsKeys.all }),
  });
}

export function useMyMediaUsers(accountId: string) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: ["stats", "me", "media-users", accountId] as const,
    queryFn: ({ signal }) => api.myMediaUsers(signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useStatsUser(
  accountId: string,
  params: StatsParams,
  mediaServerId: string,
  mediaUserId: string,
) {
  const api = usePlaybackApi();
  return useQuery({
    queryKey: statsKeys.report(
      accountId,
      "user",
      params,
      `${mediaServerId}/${mediaUserId}`,
    ),
    queryFn: ({ signal }) =>
      api.statsUser(params, mediaServerId, mediaUserId, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}
