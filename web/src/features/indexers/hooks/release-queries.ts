import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { ApiError } from "../../../lib/api/errors.js";
import {
  isModuleOff,
  useModuleNews,
} from "../../modules/hooks/modules-queries.js";
import type { DownloadedFile } from "../../../lib/api/http-client.js";
import type {
  Release,
  ReleaseQuery,
  ReleaseSearch,
} from "../api/release-schemas.js";
import { useIndexersApi } from "../indexers-context.js";

const RUNNING_INTERVAL_MS = 1_000;
const RETRY_INTERVAL_MS = 3_000;
const EXPIRED_INTERVAL_MS = 60_000;

// Every search of this account with its results.
export const searchesKey = (accountId: string) =>
  ["indexers", "search", accountId] as const;

const searchKey = (accountId: string, id: string) =>
  [...searchesKey(accountId), id] as const;

// Whether asking again cannot help: the search is gone, or the person may not see it. A
// lost connection, a busy server, or a module that is off for a moment passes.
function isFinal(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.status !== undefined &&
    error.status < 500 &&
    error.status !== 429 &&
    !isModuleOff(error)
  );
}

// How long until the search is read again. One that has ended stays the same until its
// results are deleted, which the server decides: the clock of this computer can be wrong.
function nextLook(
  search: ReleaseSearch | undefined,
  error: unknown,
): number | false {
  if (isFinal(error)) {
    return false;
  }
  if (search?.finished === true) {
    const left = Date.parse(search.expires_at) - Date.now();
    return left > 0 ? left + RUNNING_INTERVAL_MS : EXPIRED_INTERVAL_MS;
  }
  return error === null ? RUNNING_INTERVAL_MS : RETRY_INTERVAL_MS;
}

// One search, read again while it runs. Nothing here starts one.
export function useReleaseSearch(accountId: string, id: string | undefined) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  return useQuery({
    queryKey: searchKey(accountId, id ?? ""),
    enabled: id !== undefined,
    queryFn: async ({ signal }) => {
      try {
        return await api.search(id ?? "", signal);
      } catch (error) {
        news(error);
        throw error;
      }
    },
    retry: false,
    staleTime: 0,
    refetchInterval: ({ state }) => nextLook(state.data, state.error),
    // A page that was open over night has results that are gone.
    refetchOnWindowFocus: "always",
    meta: { sessionScoped: true },
  });
}

const firstPage: string | undefined = undefined;

// What the sites found so far. A new number of results is a new list, and the old one
// stays on the screen until it is there.
export function useReleases(accountId: string, search: ReleaseSearch) {
  const api = useIndexersApi();
  return useInfiniteQuery({
    queryKey: [...searchKey(accountId, search.id), "results", search.found],
    enabled: search.found > 0,
    queryFn: ({ pageParam, signal }) =>
      api.releases(search.id, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: (page) =>
      page.next_cursor === "" ? undefined : page.next_cursor,
    placeholderData: keepPreviousData,
    staleTime: Infinity,
    meta: { sessionScoped: true },
  });
}

export function useStartReleaseSearch(accountId: string) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (query: ReleaseQuery) => api.startSearch(query),
    networkMode: "always", // As useChange explains.
    onError: news,
    onSuccess: (search) => {
      queryClient.setQueryData(searchKey(accountId, search.id), search);
    },
  });
}

// Saves one file at a time. The list of the results stays as it is.
export function useSaveRelease(
  accountId: string,
  onFile: (file: DownloadedFile) => void,
) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  return useMutation({
    mutationFn: async ({ id }: Pick<Release, "id">) => {
      const answer = await api.saveFile(id);
      if ("magnet" in answer) {
        return answer.magnet;
      }
      onFile(answer); // The file itself stays out of the cache.
      return undefined;
    },
    networkMode: "always", // As useChange explains.
    onError: news,
  });
}
