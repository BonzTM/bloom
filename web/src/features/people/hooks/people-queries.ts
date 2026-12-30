import {
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import type { PeopleApi } from "../api/people-api.js";
import type {
  PeopleServer,
  PersonChange,
  PersonExpiryRequest,
} from "../api/people-schemas.js";
import { usePeopleApi } from "../people-context.js";

// Keys carry the viewer's account id so one administrator's cache is never
// served to another principal; `sessionScoped` lets sign-out drop them.
export const peopleKeys = {
  servers: (viewerId: string) => ["people", "servers", viewerId] as const,
  list: (viewerId: string, serverId: string) =>
    ["people", "list", viewerId, serverId] as const,
  libraries: (viewerId: string, serverId: string) =>
    ["people", "libraries", viewerId, serverId] as const,
};

const STALE_MS = 30_000;
const MAX_SERVER_PAGES = 20;

// Every server, however many pages that takes, up to a bound no real
// installation reaches.
async function allServers(
  api: PeopleApi,
  signal: AbortSignal,
): Promise<readonly PeopleServer[]> {
  const servers: PeopleServer[] = [];
  let cursor: string | undefined;
  for (let page = 0; page < MAX_SERVER_PAGES; page += 1) {
    const result = await api.servers(cursor, signal);
    servers.push(...result.items);
    if (result.next_cursor === "") {
      return servers;
    }
    cursor = result.next_cursor;
  }
  return servers;
}

export function usePeopleServers(viewerId: string) {
  const api = usePeopleApi();
  return useQuery({
    queryKey: peopleKeys.servers(viewerId),
    queryFn: ({ signal }) => allServers(api, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

function listOptions(api: PeopleApi, viewerId: string, serverId: string) {
  return {
    queryKey: peopleKeys.list(viewerId, serverId),
    queryFn: ({ signal }: { signal: AbortSignal }) =>
      api.list(serverId, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  };
}

// One query per server, in the servers' order, so each fails on its own.
export function useEveryonesQueries(
  viewerId: string,
  servers: readonly PeopleServer[],
) {
  const api = usePeopleApi();
  return useQueries({
    queries: servers.map((server) => listOptions(api, viewerId, server.id)),
  });
}

export function useServerPeople(viewerId: string, serverId: string) {
  const api = usePeopleApi();
  return useQuery(listOptions(api, viewerId, serverId));
}

export function usePeopleLibraries(viewerId: string, serverId: string) {
  const api = usePeopleApi();
  return useQuery({
    queryKey: peopleKeys.libraries(viewerId, serverId),
    queryFn: ({ signal }) => api.libraries(serverId, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

// Every change re-reads the server's people, so the page shows what the
// media server now says rather than what was asked of it.
function useRefreshPeople(viewerId: string, serverId: string) {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({
      queryKey: peopleKeys.list(viewerId, serverId),
    });
}

export function useUpdatePerson(
  viewerId: string,
  serverId: string,
  personId: string,
) {
  const api = usePeopleApi();
  const refresh = useRefreshPeople(viewerId, serverId);
  return useMutation({
    mutationFn: (change: PersonChange) =>
      api.update(serverId, personId, change),
    onSuccess: refresh,
  });
}

// Sets the end date, or removes it when called with null.
export function usePersonExpiry(
  viewerId: string,
  serverId: string,
  personId: string,
) {
  const api = usePeopleApi();
  const refresh = useRefreshPeople(viewerId, serverId);
  return useMutation({
    mutationFn: (request: PersonExpiryRequest | null) =>
      request === null
        ? api.clearExpiry(serverId, personId)
        : api.setExpiry(serverId, personId, request),
    onSuccess: refresh,
  });
}

export function useDeletePerson(
  viewerId: string,
  serverId: string,
  personId: string,
) {
  const api = usePeopleApi();
  const refresh = useRefreshPeople(viewerId, serverId);
  return useMutation({
    mutationFn: () => api.delete(serverId, personId),
    // Not awaited: the page leaves at once instead of showing the person gone.
    onSuccess: () => {
      void refresh();
    },
  });
}
