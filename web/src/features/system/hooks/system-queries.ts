import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryFunctionContext,
} from "@tanstack/react-query";
import { accessDenial } from "../../../lib/api/errors.js";
import type { BackupConfirmation } from "../api/system-schemas.js";
import { useSystemApi } from "../system-context.js";

export const systemKeys = {
  all: ["system"] as const,
  version: () => ["system", "version"] as const,
  connections: (accountId: string) =>
    ["system", "connections", accountId] as const,
  alerts: (accountId: string) => ["system", "alerts", accountId] as const,
  backupSchedule: (accountId: string) =>
    ["system", "backup-schedule", accountId] as const,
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
export const REFRESH_MS = 15_000;

// A failed refresh keeps the last answer. Without the session or the permission
// for it, that answer is no longer for this person, so it is dropped.
function droppedOnDenial<Data>(read: (signal: AbortSignal) => Promise<Data>) {
  return async ({
    client,
    queryKey,
    signal,
  }: QueryFunctionContext): Promise<Data> => {
    try {
      return await read(signal);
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
  };
}

export function useConnections(accountId: string) {
  const api = useSystemApi();
  return useQuery({
    queryKey: systemKeys.connections(accountId),
    queryFn: droppedOnDenial((signal) => api.connections(signal)),
    refetchInterval: REFRESH_MS,
    meta: { sessionScoped: true },
  });
}

export function useAlerts(accountId: string) {
  const api = useSystemApi();
  return useQuery({
    queryKey: systemKeys.alerts(accountId),
    queryFn: droppedOnDenial((signal) => api.alerts(signal)),
    refetchInterval: REFRESH_MS,
    meta: { sessionScoped: true },
  });
}

export function useBackupSchedule(accountId: string) {
  const api = useSystemApi();
  return useQuery({
    queryKey: systemKeys.backupSchedule(accountId),
    queryFn: droppedOnDenial((signal) => api.backupSchedule(signal)),
    refetchInterval: REFRESH_MS,
    meta: { sessionScoped: true },
  });
}

export function useConfirmBackupDirectory(accountId: string) {
  const api = useSystemApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (seen: BackupConfirmation) => api.confirmBackupDirectory(seen),
    onSuccess: (schedule) => {
      queryClient.setQueryData(systemKeys.backupSchedule(accountId), schedule);
    },
    // The state can have changed since the person saw it.
    onError: () =>
      queryClient.invalidateQueries({
        queryKey: systemKeys.backupSchedule(accountId),
      }),
  });
}
