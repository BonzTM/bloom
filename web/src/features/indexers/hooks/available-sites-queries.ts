import { useQuery } from "@tanstack/react-query";
import { useModuleNews } from "../../modules/hooks/modules-queries.js";
import type { IndexersApi } from "../api/indexers-api.js";
import { useIndexersApi } from "../indexers-context.js";

// The list and the fields can change with every new set, so an earlier answer is never
// used. A form that is open keeps its fields all the same: they never load again while
// somebody fills them in, unless that person asks for it.
function useIndexersQuery<Data>(
  accountId: string,
  key: readonly string[],
  read: (api: IndexersApi, signal: AbortSignal) => Promise<Data>,
) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  return useQuery({
    queryKey: ["indexers", ...key, accountId],
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    queryFn: async ({ signal }) => {
      try {
        return await read(api, signal);
      } catch (error) {
        news(error);
        throw error;
      }
    },
    meta: { sessionScoped: true },
  });
}

export function useAvailableSites(accountId: string) {
  return useIndexersQuery(accountId, ["available-sites"], (api, signal) =>
    api.availableSites(signal),
  );
}

export function useSiteForm(
  accountId: string,
  of: Readonly<{ definitionId: string } | { siteId: string }>,
) {
  const key = "siteId" in of ? ["stored", of.siteId] : ["new", of.definitionId];
  return useIndexersQuery(accountId, ["site-form", ...key], (api, signal) =>
    api.siteForm(of, signal),
  );
}
