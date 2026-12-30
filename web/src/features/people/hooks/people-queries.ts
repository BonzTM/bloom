import { useQueries, useQuery } from "@tanstack/react-query";
import type { PeopleApi } from "../api/people-api.js";
import type { PeopleServer } from "../api/people-schemas.js";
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
