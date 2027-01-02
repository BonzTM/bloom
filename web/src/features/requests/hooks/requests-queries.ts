import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useCallback, useEffect, useRef } from "react";
import type {
  DownloadManagersPage,
  RegisterDownloadManagerRequest,
  RegisteredDownloadManager,
} from "../api/download-manager-schemas.js";
import type {
  CreateMediaRequest,
  DiscoverSource,
  MetadataDiscoverResponse,
} from "../api/metadata-schemas.js";
import type {
  MetadataKeyProvider,
  RequestsFilter,
} from "../api/requests-api.js";
import type { MediaKind } from "../api/requests-schemas.js";
import type {
  MediaRequestsPage,
  MetadataKeyRequest,
  RequestDecision,
  RequestProfileInput,
  RequestProfilesPage,
} from "../api/requests-schemas.js";
import { useRequestsApi } from "../requests-context.js";
import { invalidateRequestStates } from "./browse-queries.js";

// Keys carry the account id: what one principal may see must never be served
// from another's cache. The `sessionScoped` meta flag lets the session owner
// drop these entries on sign-out.
export const requestsKeys = {
  all: ["requests"] as const,
  profiles: (accountId: string) => ["requests", "profiles", accountId] as const,
  list: (accountId: string, filter: RequestsFilter) =>
    [
      "requests",
      "list",
      accountId,
      filter.status ?? "",
      filter.requesterId ?? "",
      filter.kind ?? "",
      filter.sort ?? "newest",
    ] as const,
  requesters: (accountId: string) =>
    ["requests", "requesters", accountId] as const,
  allowance: (accountId: string) =>
    ["requests", "allowance", accountId] as const,
  key: (accountId: string, provider: MetadataKeyProvider) =>
    ["requests", `${provider}-key`, accountId] as const,
  ratings: (accountId: string, kind: MediaKind, providerId: string) =>
    ["requests", "ratings", accountId, kind, providerId] as const,
  managers: (accountId: string) => ["requests", "managers", accountId] as const,
  managerOptions: (accountId: string, managerId: string) =>
    ["requests", "manager-options", accountId, managerId] as const,
  progress: (accountId: string, requestId: string) =>
    ["requests", "progress", accountId, requestId] as const,
  discover: (accountId: string, source: DiscoverSource) =>
    ["requests", "discover", accountId, source] as const,
  genres: (accountId: string, kind: MediaKind) =>
    ["requests", "genres", accountId, kind] as const,
  title: (accountId: string, kind: MediaKind, providerId: string) =>
    ["requests", "title", accountId, kind, providerId] as const,
};

const firstPage: string | undefined = undefined;

export function useRequestProfiles(accountId: string, enabled = true) {
  const api = useRequestsApi();
  return useInfiniteQuery({
    queryKey: requestsKeys.profiles(accountId),
    queryFn: ({ pageParam, signal }) => api.listProfiles(pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: (page: RequestProfilesPage) => nextCursor(page),
    staleTime: 30_000,
    enabled,
    meta: { sessionScoped: true },
  });
}

// Every profile, for a page that picks one. Until the last page is there, the
// right profile can still be missing.
export function useAllRequestProfiles(accountId: string) {
  const profiles = useRequestProfiles(accountId);
  const { fetchNextPage, hasNextPage, isFetching, isError } = profiles;
  useEffect(() => {
    if (hasNextPage && !isFetching && !isError) {
      void fetchNextPage();
    }
  }, [fetchNextPage, hasNextPage, isFetching, isError]);
  return profiles;
}

export function useSaveProfile(accountId: string) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (variables: {
      id: string | undefined;
      input: RequestProfileInput;
    }) =>
      variables.id === undefined
        ? api.createProfile(variables.input)
        : api.updateProfile(variables.id, variables.input),
    onSuccess: () => invalidateProfiles(queryClient, accountId),
  });
}

export function useRemoveProfile(accountId: string) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.removeProfile(id),
    onSuccess: () => invalidateProfiles(queryClient, accountId),
  });
}

export function useRequests(
  accountId: string,
  filter: RequestsFilter,
  enabled = true,
) {
  const api = useRequestsApi();
  return useInfiniteQuery({
    queryKey: requestsKeys.list(accountId, filter),
    queryFn: ({ pageParam, signal }) =>
      api.listRequests(filter, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: (page: MediaRequestsPage) => nextCursor(page),
    enabled,
    staleTime: 15_000,
    // While a download runs, the first page is read again now and then so a
    // finished one changes state. The interval stops in a hidden tab, and a
    // longer list waits for the reader instead of re-reading every page.
    refetchInterval: ({ state }) =>
      state.data?.pages.length === 1 &&
      state.data.pages[0]?.items.some(
        (item) => item.status === "processing",
      ) === true
        ? LIST_REFRESH_MS
        : false,
    meta: { sessionScoped: true },
  });
}

const LIST_REFRESH_MS = 60_000;
const PROGRESS_REFRESH_MS = 15_000;
const PROGRESS_RETRY_MS = 60_000;

// Accounts to filter by; reading them needs requests.approve.
export function useRequesters(accountId: string) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.requesters(accountId),
    queryFn: ({ signal }) => api.requesters(signal),
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

// What the account may still request. It only informs: the server decides,
// so a failure leaves the form without the hint.
export function useRequestAllowance(accountId: string) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.allowance(accountId),
    queryFn: ({ signal }) => api.allowance(signal),
    staleTime: 30_000,
    retry: false,
    meta: { sessionScoped: true },
  });
}

// Taking a request back or removing its record changes the lists, the quota,
// and what every title shows, so the whole family is read again.
export function useCloseRequest(accountId: string) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, verb }: ClosingAction): Promise<void> => {
      await (verb === "cancel" ? api.cancel(id) : api.removeRequest(id));
    },
    onSuccess: () => invalidateRequestStates(queryClient, accountId),
  });
}

export type ClosingAction = Readonly<{ id: string; verb: "cancel" | "delete" }>;

export type Decision = Readonly<{
  id: string;
  verb: "approve" | "decline" | "close";
  decision: RequestDecision;
}>;

// Approve, decline, or close. Ids and reasons are not secrets, so they may be
// mutation variables; a success makes every request list stale.
export function useDecideRequest(accountId: string) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, verb, decision }: Decision) => api[verb](id, decision),
    onSuccess: () => invalidateRequestStates(queryClient, accountId),
  });
}

export function useMetadataKeyPresence(
  accountId: string,
  provider: MetadataKeyProvider,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.key(accountId, provider),
    queryFn: ({ signal }) => api.keyPresence(provider, signal),
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

// Store a provider key. The key never becomes a mutation variable: it sits in
// a ref only until the request is built. A second call while one is in
// flight is dropped.
export function useSetMetadataKey(
  accountId: string,
  provider: MetadataKeyProvider,
) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  const pending = useRef<MetadataKeyRequest | null>(null);
  const inFlight = useRef(false);
  const mutation = useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: () => {
      const input = pending.current;
      pending.current = null;
      if (input === null) {
        throw new Error("setKey called without input");
      }
      return api.setKey(provider, input);
    },
    gcTime: 0,
    onSuccess: (presence) => {
      queryClient.setQueryData(requestsKeys.key(accountId, provider), presence);
    },
    onSettled: () => {
      pending.current = null;
      inFlight.current = false;
    },
  });
  const { mutate, reset } = mutation;
  // The guard is synchronous: a second call while one is in flight is dropped
  // before it can overwrite the key the first call has not yet read.
  const setKey = useCallback(
    (input: MetadataKeyRequest, callbacks: SetKeyCallbacks = {}) => {
      if (inFlight.current) {
        return;
      }
      inFlight.current = true;
      pending.current = input;
      mutate(undefined, {
        onSuccess: () => {
          callbacks.onSuccess?.();
        },
      });
    },
    [mutate],
  );
  return {
    setKey,
    isPending: mutation.isPending,
    error: mutation.error,
    submittedAt: mutation.submittedAt,
    reset,
  };
}

type SetKeyCallbacks = Readonly<{ onSuccess?: () => void }>;

export function useRemoveMetadataKey(
  accountId: string,
  provider: MetadataKeyProvider,
) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.removeKey(provider),
    onSuccess: () => {
      queryClient.setQueryData(requestsKeys.key(accountId, provider), {
        configured: false,
      });
    },
  });
}

export function useDownloadManagers(accountId: string, enabled = true) {
  const api = useRequestsApi();
  return useInfiniteQuery({
    queryKey: requestsKeys.managers(accountId),
    queryFn: ({ pageParam, signal }) => api.listManagers(pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: (page: DownloadManagersPage) => nextCursor(page),
    enabled,
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

type RegisterCallbacks = Readonly<{
  onSuccess?: (result: RegisteredDownloadManager) => void;
}>;

// Register an instance. The API key never becomes a mutation variable: it
// sits in a ref only until the request is built. A second call while one
// is in flight is dropped.
export function useRegisterDownloadManager(accountId: string) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  const pending = useRef<RegisterDownloadManagerRequest | null>(null);
  const inFlight = useRef(false);
  const mutation = useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: () => {
      const input = pending.current;
      pending.current = null;
      if (input === null) {
        throw new Error("registerManager called without input");
      }
      return api.registerManager(input);
    },
    gcTime: 0,
    // The list is refreshed whichever way it ends: a probe that outlives
    // the browser's wait still registers the instance on the server.
    onSettled: () => {
      pending.current = null;
      inFlight.current = false;
      void queryClient.invalidateQueries({
        queryKey: requestsKeys.managers(accountId),
      });
    },
  });
  const { mutate, reset } = mutation;
  const register = useCallback(
    (
      input: RegisterDownloadManagerRequest,
      callbacks: RegisterCallbacks = {},
    ) => {
      if (inFlight.current) {
        return;
      }
      inFlight.current = true;
      pending.current = input;
      mutate(undefined, {
        onSuccess: (result) => {
          callbacks.onSuccess?.(result);
        },
      });
    },
    [mutate],
  );
  return {
    register,
    isPending: mutation.isPending,
    error: mutation.error,
    submittedAt: mutation.submittedAt,
    reset,
  };
}

export function useRemoveDownloadManager(accountId: string) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.removeManager(id),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: requestsKeys.managers(accountId),
      }),
  });
}

// The quality profiles, root folders, and tags one instance offers.
export function useDownloadManagerOptions(
  accountId: string,
  managerId: string | undefined,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.managerOptions(accountId, managerId ?? ""),
    queryFn: ({ signal }) => api.managerOptions(managerId ?? "", signal),
    enabled: managerId !== undefined,
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

// Live queue state for one processing request, read while it is shown. A live
// row reads it again on an interval that stops in a hidden tab and slows down
// while the manager does not answer.
export function useRequestProgress(
  accountId: string,
  requestId: string,
  live = false,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.progress(accountId, requestId),
    queryFn: ({ signal }) => api.progress(requestId, signal),
    staleTime: 10_000,
    gcTime: 30_000,
    refetchInterval: ({ state }) => {
      if (!live) {
        return false;
      }
      return state.status === "error" ? PROGRESS_RETRY_MS : PROGRESS_REFRESH_MS;
    },
    refetchIntervalInBackground: false,
    retry: false,
    meta: { sessionScoped: true },
  });
}

const firstDiscoverPage: string | undefined = undefined;

// Pages of one discover row for the signed-in account. The request state on
// each title is the caller's own, so the key carries the account.
export function useDiscover(
  accountId: string,
  source: DiscoverSource,
  enabled: boolean,
) {
  const api = useRequestsApi();
  return useInfiniteQuery({
    queryKey: requestsKeys.discover(accountId, source),
    queryFn: ({ pageParam, signal }) => api.discover(source, pageParam, signal),
    initialPageParam: firstDiscoverPage,
    getNextPageParam: (page: MetadataDiscoverResponse) =>
      page.next_cursor === "" ? undefined : page.next_cursor,
    enabled,
    staleTime: 5 * 60_000,
    meta: { sessionScoped: true },
  });
}

// TMDB's genres change rarely; the server caches them for a day.
export function useGenres(
  accountId: string,
  kind: MediaKind,
  enabled: boolean,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.genres(accountId, kind),
    queryFn: ({ signal }) => api.genres(kind, signal),
    enabled,
    staleTime: 60 * 60_000,
    meta: { sessionScoped: true },
  });
}

export function useMovie(
  accountId: string,
  providerId: string,
  enabled = true,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.title(accountId, "movie", providerId),
    queryFn: ({ signal }) => api.movie(providerId, signal),
    enabled,
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

export function useSeries(
  accountId: string,
  providerId: string,
  enabled = true,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.title(accountId, "series", providerId),
    queryFn: ({ signal }) => api.series(providerId, signal),
    enabled,
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

// The seasons that the library has something of, with the specials, which nobody
// requests.
export function useHeldSeasons(
  accountId: string,
  providerId: string,
  enabled: boolean,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: [
      ...requestsKeys.title(accountId, "series", providerId),
      "specials",
    ],
    queryFn: ({ signal }) => api.series(providerId, signal, true),
    select: (series) =>
      series.seasons.filter((season) => season.episodes_available > 0),
    enabled,
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

// The outside scores of a title. They are optional decoration, so a failure
// is not retried and the page shows the title without them.
export function useTitleRatings(
  accountId: string,
  kind: MediaKind,
  providerId: string,
  enabled = true,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: requestsKeys.ratings(accountId, kind, providerId),
    queryFn: ({ signal }) => api.ratings(kind, providerId, signal),
    enabled,
    retry: false,
    staleTime: 60 * 60_000,
    meta: { sessionScoped: true },
  });
}

// Create a request. The input is not secret, so it may be a mutation
// variable; a success makes every list that shows request states stale.
export function useCreateRequest(accountId: string) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateMediaRequest) => api.create(input),
    onSuccess: () => invalidateRequestStates(queryClient, accountId),
  });
}

function invalidateProfiles(
  queryClient: ReturnType<typeof useQueryClient>,
  accountId: string,
): Promise<void> {
  return queryClient.invalidateQueries({
    queryKey: requestsKeys.profiles(accountId),
  });
}

function nextCursor(page: { next_cursor: string }): string | undefined {
  return page.next_cursor === "" ? undefined : page.next_cursor;
}
