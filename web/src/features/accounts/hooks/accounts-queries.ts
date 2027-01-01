import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useAccountsApi } from "../accounts-context.js";
import type { AccountsApi } from "../api/accounts-api.js";
import type { AdminAccountsPage } from "../api/accounts-schemas.js";

// Keys carry the viewer's account id so one administrator's cache is never
// served to another principal; `sessionScoped` lets sign-out drop them.
export const accountKeys = {
  all: ["accounts"] as const,
  list: (viewerId: string, search: string) =>
    ["accounts", "list", viewerId, search] as const,
  account: (viewerId: string, accountId: string) =>
    ["accounts", "account", viewerId, accountId] as const,
  discord: (viewerId: string, accountId: string) =>
    ["accounts", "discord", viewerId, accountId] as const,
  own: (viewerId: string) => ["accounts", "own", viewerId] as const,
  sessions: (viewerId: string) => ["accounts", "sessions", viewerId] as const,
  apiKeys: (viewerId: string, accountId: string | undefined) =>
    ["accounts", "api-keys", viewerId, accountId ?? "own"] as const,
};

const STALE_MS = 30_000;

function nextCursor(page: AdminAccountsPage): string | undefined {
  return page.next_cursor === "" ? undefined : page.next_cursor;
}

const firstPage: string | undefined = undefined;

export function useAccounts(viewerId: string, search: string) {
  const api = useAccountsApi();
  return useInfiniteQuery({
    queryKey: accountKeys.list(viewerId, search),
    queryFn: ({ pageParam, signal }) => api.list(search, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: nextCursor,
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useAccount(viewerId: string, accountId: string) {
  const api = useAccountsApi();
  return useQuery({
    queryKey: accountKeys.account(viewerId, accountId),
    queryFn: ({ signal }) => api.get(accountId, signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useAccountDiscordID(viewerId: string, accountId: string) {
  const api = useAccountsApi();
  return useQuery({
    queryKey: accountKeys.discord(viewerId, accountId),
    queryFn: ({ signal }) => api.discordID(accountId, signal),
    meta: { sessionScoped: true },
  });
}

export function useOwnAccount(viewerId: string) {
  const api = useAccountsApi();
  return useQuery({
    queryKey: accountKeys.own(viewerId),
    queryFn: ({ signal }) => api.own(signal),
    staleTime: STALE_MS,
    meta: { sessionScoped: true },
  });
}

export function useOwnSessions(viewerId: string) {
  const api = useAccountsApi();
  return useQuery({
    queryKey: accountKeys.sessions(viewerId),
    queryFn: ({ signal }) => api.sessions(signal),
    meta: { sessionScoped: true },
  });
}

export function useApiKeys(viewerId: string, accountId: string | undefined) {
  const api = useAccountsApi();
  return useQuery({
    queryKey: accountKeys.apiKeys(viewerId, accountId),
    queryFn: ({ signal }) => api.apiKeys(accountId, signal),
    meta: { sessionScoped: true },
  });
}

// One change to accounts. Every account query is read again afterwards, and so
// is the session: a change may concern the signed-in person. A failure is read
// again too, because it often means that what is shown is out of date.
export function useAccountChange<Result = void>() {
  const api = useAccountsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (change: (api: AccountsApi) => Promise<Result>) => change(api),
    // The change may carry a password, so nothing keeps it afterwards.
    gcTime: 0,
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: accountKeys.all }),
        queryClient.invalidateQueries({ queryKey: ["auth", "session"] }),
        // The help of a media server follows the link to it.
        queryClient.invalidateQueries({ queryKey: ["signup-help"] }),
      ]),
  });
}
