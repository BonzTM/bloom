import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useChange } from "../../../lib/react/use-change.js";
import { useModuleNews } from "../../modules/hooks/modules-queries.js";
import { systemKeys } from "../../system/hooks/system-queries.js";
import type { IndexersApi } from "../api/indexers-api.js";
import { useIndexersApi } from "../indexers-context.js";

const helperKey = (accountId: string) =>
  ["indexers", "helper", accountId] as const;

// The helper that passes bot checks. Whether it works is in the list of connections.
export function useHelper(accountId: string) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  return useQuery({
    queryKey: helperKey(accountId),
    staleTime: 0,
    queryFn: async ({ signal }) => {
      try {
        return await api.helper(signal);
      } catch (error) {
        news(error);
        throw error;
      }
    },
    meta: { sessionScoped: true },
  });
}

// Another address, or no helper any more.
export function useHelperChange(accountId: string) {
  const queryClient = useQueryClient();
  const news = useModuleNews(accountId);
  const { mutate: send, ...change } = useChange(useIndexersApi(), () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: helperKey(accountId) }),
      queryClient.invalidateQueries({
        queryKey: systemKeys.connections(accountId),
      }),
    ]),
  );
  const mutate = (
    request: (api: IndexersApi) => Promise<void>,
    onSaved: () => void,
  ) => {
    send(
      async (api) => {
        try {
          await request(api);
        } catch (error) {
          news(error);
          throw error;
        }
      },
      { onSuccess: onSaved },
    );
  };
  return { ...change, mutate };
}
