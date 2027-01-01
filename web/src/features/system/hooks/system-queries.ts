import { useQuery } from "@tanstack/react-query";
import { useSystemApi } from "../system-context.js";

export const systemKeys = {
  all: ["system"] as const,
  version: () => ["system", "version"] as const,
  connections: (accountId: string) =>
    ["system", "connections", accountId] as const,
};

export function useVersion() {
  const api = useSystemApi();
  return useQuery({
    queryKey: systemKeys.version(),
    queryFn: ({ signal }) => api.version(signal),
    // The running binary's version never changes; refetch only on a new mount.
    staleTime: Number.POSITIVE_INFINITY,
  });
}

// Bloom checks each connection every 30 seconds, so a page that stays open
// shows a change soon after the server knows it.
const CONNECTIONS_REFRESH_MS = 15_000;

export function useConnections(accountId: string) {
  const api = useSystemApi();
  return useQuery({
    queryKey: systemKeys.connections(accountId),
    queryFn: ({ signal }) => api.connections(signal),
    refetchInterval: CONNECTIONS_REFRESH_MS,
    meta: { sessionScoped: true },
  });
}
