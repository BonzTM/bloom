import {
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { useRef } from "react";
import { useModuleNews } from "../../modules/hooks/modules-queries.js";
import { REFRESH_MS, systemKeys } from "../../system/hooks/system-queries.js";
import type {
  DownloadClient,
  DownloadClientInput,
} from "../api/download-client-schemas.js";
import { useDownloadClientsApi } from "../download-clients-context.js";

// The first part is the name of the module, so a switch of it forgets the list.
const clientsKey = (accountId: string) =>
  ["downloaders", "clients", accountId] as const;

const firstPage: string | undefined = undefined;

// The clients are read only while the module works.
export function useDownloadClients(accountId: string, moduleOn: boolean) {
  const api = useDownloadClientsApi();
  const news = useModuleNews(accountId);
  return useInfiniteQuery({
    queryKey: clientsKey(accountId),
    enabled: moduleOn,
    // The module can have been off in between, so an earlier answer is never fresh.
    staleTime: 0,
    // A check can find a refused login while the page is open.
    refetchInterval: REFRESH_MS,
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

// What the table shows about the clients, and their state.
function useRefreshClients(accountId: string): () => Promise<unknown> {
  const queryClient = useQueryClient();
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: clientsKey(accountId) }),
      queryClient.invalidateQueries({
        queryKey: systemKeys.connections(accountId),
      }),
    ]);
}

// Hands over what somebody entered once. It can hold a password, so it waits in a ref
// until the request is built, and never becomes the variables of a mutation, which the
// cache keeps.
function useEntered() {
  const entered = useRef<DownloadClientInput | null>(null);
  return {
    enter: (input: DownloadClientInput) => {
      entered.current = input;
    },
    take: (): DownloadClientInput => {
      const input = entered.current;
      entered.current = null;
      if (input === null) {
        throw new Error("a client was sent without its settings");
      }
      return input;
    },
  };
}

// Adds a client, or changes the given one. One form has one of these, so its state ends
// with the form.
export function useSaveDownloadClient(
  accountId: string,
  client: DownloadClient | undefined,
  onSaved: (saved: DownloadClient) => void,
) {
  const api = useDownloadClientsApi();
  const refresh = useRefreshClients(accountId);
  const { enter, take } = useEntered();
  const mutation = useMutation({
    mutationFn: () => {
      const input = take();
      return client === undefined
        ? api.create(input)
        : api.update(client, input);
    },
    gcTime: 0,
    // Also for a form that was closed: the server can have saved the client. The list also
    // tells when the module is off.
    onSettled: refresh,
  });
  const save = (input: DownloadClientInput) => {
    enter(input);
    mutation.mutate(undefined, { onSuccess: onSaved });
  };
  return { ...mutation, save };
}

// Asks a client for its categories. Only the server has a stored password, so without an
// entered one it asks with the stored settings.
export function useReadCategories(
  accountId: string,
  client: DownloadClient | undefined,
) {
  const api = useDownloadClientsApi();
  const refresh = useRefreshClients(accountId);
  const { enter, take } = useEntered();
  const mutation = useMutation({
    mutationFn: () => {
      const input = take();
      return client !== undefined && input.credential === undefined
        ? api.test(client.id)
        : api.check(input);
    },
    gcTime: 0,
    // The stored login can be refused, or work again.
    onSettled: refresh,
  });
  const read = (input: DownloadClientInput) => {
    enter(input);
    mutation.mutate();
  };
  return { ...mutation, read };
}

export function useTestDownloadClient(accountId: string) {
  const api = useDownloadClientsApi();
  const refresh = useRefreshClients(accountId);
  return useMutation({
    mutationFn: (client: DownloadClient) => api.test(client.id),
    onSettled: refresh,
  });
}

export function useRemoveDownloadClient(accountId: string) {
  const api = useDownloadClientsApi();
  const refresh = useRefreshClients(accountId);
  return useMutation({
    mutationFn: (client: DownloadClient) => api.remove(client.id),
    onSettled: refresh,
  });
}
