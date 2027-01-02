import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { ApiError } from "../../../lib/api/errors.js";
import { useSession } from "../../auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../../auth/permissions.js";
import type { Module } from "../api/modules-api.js";
import { useModulesApi } from "../modules-context.js";

const CHANGING_INTERVAL_MS = 2_000;
const WATCHING_INTERVAL_MS = 30_000;

export const modulesKey = (accountId: string) =>
  ["modules", accountId] as const;

// An older version of Bloom can leave a module on without one that it needs.
export function missingOf({ missing = [] }: Module): readonly string[] {
  return missing;
}

function works(module: Module): boolean {
  return module.enabled && missingOf(module).length === 0;
}

function isChanging(module: Module): boolean {
  return module.status === "starting" || module.status === "stopping";
}

// The modules with a switch. Another tab or person can switch them, so they are read
// again when the person comes back to this one, every few seconds while one starts or
// stops, and now and then on a page that depends on them.
export function useModules(
  accountId: string | undefined,
  { watched = false }: Readonly<{ watched?: boolean }> = {},
) {
  const api = useModulesApi();
  return useQuery({
    queryKey: modulesKey(accountId ?? ""),
    queryFn: ({ signal }) => api.list(signal),
    enabled: accountId !== undefined,
    refetchOnWindowFocus: "always",
    refetchInterval: (query) =>
      query.state.data?.some(isChanging) === true
        ? CHANGING_INTERVAL_MS
        : watched
          ? WATCHING_INTERVAL_MS
          : false,
    meta: { sessionScoped: true },
  });
}

export function isModuleOff(error: unknown): boolean {
  return error instanceof ApiError && error.code === "module_disabled";
}

// Whether a module works, for its own page. Until that is known, it counts as on.
export function useModuleOn(accountId: string, name: string): boolean {
  const modules = useModules(accountId, { watched: true });
  const module = modules.data?.find((one) => one.name === name);
  return module === undefined || works(module);
}

// Takes the error of each call to a module. That the module is off is news for the menu
// too, so the modules are read again.
export function useModuleNews(accountId: string): (error: unknown) => void {
  const queryClient = useQueryClient();
  return useCallback(
    (error) => {
      if (isModuleOff(error)) {
        void queryClient.invalidateQueries({ queryKey: modulesKey(accountId) });
      }
    },
    [accountId, queryClient],
  );
}

// The names of the modules that work, for the navigation. Only somebody who may
// switch them can read them, and only they have pages of a module so far.
export function useModulesOn(): readonly string[] {
  const session = useSession().data;
  const mayRead = hasPermission(
    session?.permissions ?? [],
    permissions.adminSettings,
  );
  const modules = useModules(mayRead ? session?.account.id : undefined);
  return (modules.data ?? []).filter(works).map((module) => module.name);
}

export function useSwitchModule(accountId: string) {
  const api = useModulesApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ name, enabled }: Pick<Module, "name" | "enabled">) =>
      api.switch(name, enabled),
    // What the pages of the module showed is no longer true.
    onSuccess: (module) => {
      queryClient.removeQueries({ queryKey: [module.name] });
    },
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: modulesKey(accountId) }),
  });
}
