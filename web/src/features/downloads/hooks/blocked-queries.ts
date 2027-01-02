import {
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import type { Release } from "../../indexers/api/release-schemas.js";
import { useModuleNews } from "../../modules/hooks/modules-queries.js";
import type { BlockedRelease } from "../api/download-schemas.js";
import { useDownloadsApi } from "../downloads-context.js";
import { blockedKey, readBlocksAgain } from "./download-keys.js";

const firstPage: string | undefined = undefined;

export function useBlockedReleases(accountId: string) {
  const api = useDownloadsApi();
  const news = useModuleNews(accountId);
  return useInfiniteQuery({
    queryKey: blockedKey(accountId),
    staleTime: 0,
    queryFn: async ({ pageParam, signal }) => {
      try {
        return await api.blocked(pageParam, signal);
      } catch (error) {
        news(error);
        throw error;
      }
    },
    initialPageParam: firstPage,
    getNextPageParam: (page) =>
      page.next_cursor === "" ? undefined : page.next_cursor,
    meta: { sessionScoped: true },
  });
}

export function useUnblock(accountId: string) {
  const api = useDownloadsApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id }: BlockedRelease) => api.unblock(id),
    networkMode: "always", // As useChange explains.
    onError: news,
    onSettled: () => readBlocksAgain(queryClient, accountId),
  });
}

// Blocks a result of a search, before anybody sends it.
export function useBlockFound(accountId: string) {
  const api = useDownloadsApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id }: Pick<Release, "id">) => api.blockFound(id),
    networkMode: "always", // As useChange explains.
    onError: news,
    onSettled: () => readBlocksAgain(queryClient, accountId),
  });
}
