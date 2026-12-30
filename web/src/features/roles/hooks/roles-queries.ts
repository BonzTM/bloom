import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { ApiError } from "../../../lib/api/errors.js";
import type { RequestQuota, RequestQuotaInput } from "../api/quota-schemas.js";
import type { QuotaScope } from "../api/roles-api.js";
import type { Role, RoleInput, RolesPage } from "../api/roles-schemas.js";
import { useRolesApi } from "../roles-context.js";

// Keys carry the account id: what one principal may see must never be served
// from another's cache. The `sessionScoped` meta flag lets the session owner
// drop these entries on sign-out.
export const rolesKeys = {
  all: ["roles"] as const,
  list: (accountId: string) => ["roles", "list", accountId] as const,
  // Every role, for choosing one.
  every: (accountId: string) => ["roles", "every", accountId] as const,
  catalog: () => ["roles", "permission-catalog"] as const,
  quota: (accountId: string, scope: QuotaScope, id: string) =>
    ["roles", "quota", accountId, scope, id] as const,
};

const firstPage: string | undefined = undefined;

// Every page of roles fetched so far for the signed-in account. Pages are
// appended as the person asks for more; an empty `next_cursor` from the
// server ends the list. Without an account there is nothing to fetch.
export function useRoles(accountId: string | undefined) {
  const api = useRolesApi();
  return useInfiniteQuery({
    queryKey: rolesKeys.list(accountId ?? ""),
    queryFn: ({ pageParam, signal }) => api.list(pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: nextCursor,
    enabled: accountId !== undefined,
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

// A role's or an account's request quota, read only while something shows it. A 404 is the
// answer "no quota", not a failure, so it resolves to null.
export function useQuota(accountId: string, scope: QuotaScope, id: string) {
  const api = useRolesApi();
  return useQuery({
    queryKey: rolesKeys.quota(accountId, scope, id),
    queryFn: async ({ signal }): Promise<RequestQuota | null> => {
      try {
        return await api.quota(scope, id, signal);
      } catch (error: unknown) {
        if (error instanceof ApiError && error.status === 404) {
          return null;
        }
        throw error;
      }
    },
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

export function useSetQuota(accountId: string, scope: QuotaScope, id: string) {
  const api = useRolesApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: RequestQuotaInput) => api.setQuota(scope, id, input),
    onSuccess: (quota) => {
      queryClient.setQueryData(rolesKeys.quota(accountId, scope, id), quota);
    },
  });
}

export function useRemoveQuota(
  accountId: string,
  scope: QuotaScope,
  id: string,
) {
  const api = useRolesApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.removeQuota(scope, id),
    onSuccess: () => {
      queryClient.setQueryData(rolesKeys.quota(accountId, scope, id), null);
    },
  });
}

function nextCursor(lastPage: RolesPage): string | undefined {
  return lastPage.next_cursor === "" ? undefined : lastPage.next_cursor;
}

const MAX_ROLE_PAGES = 4;

// Every role, for a list to choose from. The server holds at most 100.
export function useEveryRole(accountId: string) {
  const api = useRolesApi();
  return useQuery({
    queryKey: rolesKeys.every(accountId),
    queryFn: async ({ signal }): Promise<readonly Role[]> => {
      const roles: Role[] = [];
      let cursor: string | undefined;
      for (let page = 0; page < MAX_ROLE_PAGES; page += 1) {
        const answer = await api.list(cursor, signal);
        roles.push(...answer.items);
        cursor = nextCursor(answer);
        if (cursor === undefined) {
          break;
        }
      }
      return roles;
    },
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

export function usePermissionCatalog() {
  const api = useRolesApi();
  return useQuery({
    queryKey: rolesKeys.catalog(),
    queryFn: ({ signal }) => api.permissionCatalog(signal),
    staleTime: Number.POSITIVE_INFINITY,
  });
}

// A role change can alter what the signed-in person may do, so the session is
// read again with the roles and the accounts that show them.
function useRoleChange<Input, Result>(
  change: (
    api: ReturnType<typeof useRolesApi>,
    input: Input,
  ) => Promise<Result>,
) {
  const api = useRolesApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: Input) => change(api, input),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: rolesKeys.all }),
        queryClient.invalidateQueries({ queryKey: ["accounts"] }),
        queryClient.invalidateQueries({ queryKey: ["auth", "session"] }),
      ]),
  });
}

type SavedRole = Readonly<{ id: string | undefined; input: RoleInput }>;

// Creates a role, or replaces the one with the id.
export function useSaveRole() {
  return useRoleChange((api, { id, input }: SavedRole) =>
    id === undefined ? api.create(input) : api.update(id, input),
  );
}

export function useDeleteRole() {
  return useRoleChange((api, roleId: string) => api.remove(roleId));
}
