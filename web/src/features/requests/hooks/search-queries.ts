import {
  keepPreviousData,
  useInfiniteQuery,
  useQuery,
} from "@tanstack/react-query";
import type {
  MetadataSearchResponse,
  SearchKind,
} from "../api/search-schemas.js";
import { useRequestsApi } from "../requests-context.js";

const firstPage: string | undefined = undefined;

function searchKey(
  accountId: string,
  query: string,
  kind: SearchKind | undefined,
) {
  return ["requests", "search", accountId, query, kind ?? ""] as const;
}

// Pages of matches. Nothing is sent for an empty query, and typing on
// cancels the request for what was typed before.
export function useSearchPages(
  accountId: string,
  query: string,
  kind: SearchKind | undefined,
) {
  const api = useRequestsApi();
  return useInfiniteQuery({
    queryKey: searchKey(accountId, query, kind),
    queryFn: ({ pageParam, signal }) =>
      api.search(query, kind, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: (page: MetadataSearchResponse) =>
      page.next_cursor === "" ? undefined : page.next_cursor,
    enabled: query !== "",
    staleTime: 5 * 60_000,
    meta: { sessionScoped: true },
  });
}

// The first matches for the top bar's list. The previous ones stay while the
// next load, so the list does not blink at every letter.
export function useSearchSuggestions(accountId: string, query: string) {
  const api = useRequestsApi();
  return useQuery({
    queryKey: ["requests", "suggestions", accountId, query],
    queryFn: ({ signal }) => api.search(query, undefined, undefined, signal),
    enabled: query !== "",
    placeholderData: keepPreviousData,
    retry: false,
    staleTime: 5 * 60_000,
    meta: { sessionScoped: true },
  });
}
