import {
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { useCallback, useRef } from "react";
import type {
  IndexerSite,
  IndexerSiteInput,
  PictureAnswer,
} from "../api/indexer-schemas.js";
import { useModuleNews } from "../../modules/hooks/modules-queries.js";
import { useIndexersApi } from "../indexers-context.js";

const sitesKey = (accountId: string) =>
  ["indexers", "sites", accountId] as const;

const HEALTH_INTERVAL_MS = 30_000;

const firstPage: string | undefined = undefined;

// The sites are read only while the module is on.
export function useIndexerSites(accountId: string, moduleOn: boolean) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  return useInfiniteQuery({
    queryKey: sitesKey(accountId),
    enabled: moduleOn,
    // The module can have been off in between, so an earlier answer is never fresh.
    staleTime: 0,
    refetchInterval: HEALTH_INTERVAL_MS, // The state of a site changes by itself.
    queryFn: async ({ pageParam, signal }) => {
      try {
        return await api.list(pageParam, signal);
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

// Adds a site, or changes the given one. One form has one of these, so its state ends
// with the form. What it sends can hold a key: it waits in a ref until the request is
// built, and never becomes the variables of the mutation, which the cache keeps.
export function useSaveIndexerSite(
  accountId: string,
  site: IndexerSite | undefined,
  onSaved: (saved: IndexerSite) => void,
) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  const entered = useRef<IndexerSiteInput | null>(null);
  const mutation = useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: () => {
      const input = entered.current;
      entered.current = null;
      if (input === null) {
        throw new Error("a site was saved without its settings");
      }
      return site === undefined ? api.create(input) : api.update(site, input);
    },
    gcTime: 0,
    // Also for a form that was closed: the server can have saved the site.
    onError: news,
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: sitesKey(accountId) }),
  });
  const { mutate } = mutation;
  const save = useCallback(
    (input: IndexerSiteInput) => {
      entered.current = input;
      mutate(undefined, { onSuccess: onSaved });
    },
    [mutate, onSaved],
  );
  return { ...mutation, save };
}

export function useTestIndexerSite(accountId: string) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  return useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: ({
      site,
      confirmed = false,
      picture,
    }: Readonly<{
      site: IndexerSite;
      confirmed?: boolean;
      picture?: PictureAnswer;
    }>) => api.test(site.id, confirmed, picture),
    onError: news,
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: sitesKey(accountId) }),
  });
}

export function useRemoveIndexerSite(accountId: string) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  return useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: (site: IndexerSite) => api.remove(site.id),
    onError: news,
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: sitesKey(accountId) }),
  });
}

export function useRetrySiteUpdate(accountId: string) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  return useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: (site: IndexerSite) => api.retryUpdate(site.id),
    onError: news,
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: sitesKey(accountId) }),
  });
}

export function useSwitchIndexerSite(accountId: string) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  return useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: (site: IndexerSite) => api.switch(site.id, !site.enabled),
    onError: news,
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: sitesKey(accountId) }),
  });
}
