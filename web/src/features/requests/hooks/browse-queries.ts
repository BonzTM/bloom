import { notificationsKeys } from "../../notifications/hooks/notifications-queries.js";
import {
  useInfiniteQuery,
  useQuery,
  type QueryClient,
} from "@tanstack/react-query";
import {
  browseParams,
  type BrowseFilter,
  type FilterNameKind,
} from "../api/browse-schemas.js";
import type { MetadataDiscoverResponse } from "../api/metadata-schemas.js";
import type { MediaKind } from "../api/requests-schemas.js";
import { daysOf } from "../components/calendar-month.js";
import { useRequestsApi } from "../requests-context.js";

const firstPage: string | undefined = undefined;
const DAY = 24 * 60 * 60_000;

// A long list is kept while a title from it is open, so coming back shows
// every page already loaded at the same scroll position. The server answers
// from its cache for as long, so nothing newer is missed.
const BROWSE_STALE_MS = 15 * 60_000;
const BROWSE_KEPT_MS = 30 * 60_000;

// Pages of filtered titles. The request state on each title is the
// caller's own, so the key carries the account.
export function useBrowseTitles(
  accountId: string,
  kind: MediaKind,
  filter: BrowseFilter,
) {
  const api = useRequestsApi();
  return useInfiniteQuery({
    queryKey: [
      "requests",
      "browse",
      accountId,
      kind,
      browseParams(filter).toString(),
    ],
    queryFn: ({ pageParam, signal }) =>
      api.browse(kind, filter, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: (page: MetadataDiscoverResponse) =>
      page.next_cursor === "" ? undefined : page.next_cursor,
    staleTime: BROWSE_STALE_MS,
    gcTime: BROWSE_KEPT_MS,
    meta: { sessionScoped: true },
  });
}

export function useWatchRegions(accountId: string) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: ["requests", "watch-regions", accountId],
    queryFn: ({ signal }) => api.watchRegions(signal),
    staleTime: DAY,
    meta: { sessionScoped: true },
  });
}

// The streaming services of a region; the server's own region when none is
// given.
export function useWatchProviders(
  accountId: string,
  kind: MediaKind,
  region: string | undefined,
  enabled = true,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: ["requests", "watch-providers", accountId, kind, region ?? ""],
    queryFn: ({ signal }) => api.watchProviders(kind, region, signal),
    enabled,
    staleTime: DAY,
    meta: { sessionScoped: true },
  });
}

// The name behind a studio, network, or keyword identifier in an address.
export function useFilterName(
  accountId: string,
  kind: FilterNameKind,
  id: number | undefined,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: ["requests", "filter-name", accountId, kind, id ?? 0],
    queryFn: ({ signal }) => api.filterName(kind, id ?? 0, signal),
    enabled: id !== undefined,
    retry: false,
    staleTime: DAY,
    meta: { sessionScoped: true },
  });
}

export function usePerson(accountId: string, id: number) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: ["requests", "person", accountId, id],
    queryFn: ({ signal }) => api.person(id, signal),
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

export function useCollection(accountId: string, id: number) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: ["requests", "collection", accountId, id],
    queryFn: ({ signal }) => api.collection(id, signal),
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

// Every answer that shows what became of a title or a request.
const STATE_LISTS = [
  "list",
  "allowance",
  "requesters",
  "title",
  "discover",
  "browse",
  "search",
  "suggestions",
  "person",
  "collection",
] as const;

// A new request changes the mark on its title wherever that title is listed.
// Pages in view refresh now and the rest when they are next opened, showing
// what they had meanwhile, so a long list keeps its place.
export async function invalidateRequestStates(
  queryClient: QueryClient,
  accountId: string,
): Promise<void> {
  await Promise.all([
    ...STATE_LISTS.map((list) =>
      queryClient.invalidateQueries({
        queryKey: ["requests", list, accountId],
      }),
    ),
    queryClient.invalidateQueries({
      queryKey: notificationsKeys.followed(accountId),
    }),
  ]);
}

// One month of release dates. Bloom reads new titles every minute and the others
// once a day.
export function useCalendar(accountId: string, month: string) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: ["requests", "calendar", accountId, month],
    queryFn: ({ signal }) => {
      const days = daysOf(month);
      return api.calendar(`${month}-01`, days.at(-1) ?? `${month}-01`, signal);
    },
    staleTime: 60_000,
    meta: { sessionScoped: true },
  });
}

// The steps of the requests for a title. Bloom checks a title that waits every few
// minutes, so an open page follows along.
export function useTitleTrail(
  accountId: string,
  kind: MediaKind,
  providerId: string,
) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: ["requests", "trail", accountId, kind, providerId],
    queryFn: ({ signal }) => api.titleTrail(kind, providerId, signal),
    staleTime: 0,
    refetchInterval: 60_000,
    refetchIntervalInBackground: false,
    meta: { sessionScoped: true },
  });
}
