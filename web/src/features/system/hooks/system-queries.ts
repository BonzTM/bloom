import { useQuery } from "@tanstack/react-query";
import { accessDenial } from "../../../lib/api/errors.js";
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

// A failed refresh keeps the last answer. Without the session or the permission
// for it, that answer is no longer for this person, so it is dropped.
export function useConnections(accountId: string) {
  const api = useSystemApi();
  return useQuery({
    queryKey: systemKeys.connections(accountId),
    queryFn: async ({ client, queryKey, signal }) => {
      try {
        return await api.connections(signal);
      } catch (error) {
        if (accessDenial(error) !== undefined) {
          client.getQueryCache().find({ queryKey, exact: true })?.setState({
            data: undefined,
            dataUpdatedAt: 0,
            status: "pending",
          });
        }
        throw error;
      }
    },
    refetchInterval: CONNECTIONS_REFRESH_MS,
    meta: { sessionScoped: true },
  });
}
