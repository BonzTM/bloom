import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useChange } from "../../../lib/react/use-change.js";
import type { IndexersApi } from "../api/indexers-api.js";
import type { DefinitionState } from "../api/indexer-schemas.js";
import { useModuleNews } from "../../modules/hooks/modules-queries.js";
import { useIndexersApi } from "../indexers-context.js";

const LOADING_INTERVAL_MS = 3_000;
const WAITING_INTERVAL_MS = 30_000;

// How long until the page asks again, or false when nothing is on its way.
export function readAgainAfter({
  loading,
  looking,
  failure,
}: DefinitionState): number | false {
  if (failure !== undefined) {
    return WAITING_INTERVAL_MS;
  }
  return loading || looking === true ? LOADING_INTERVAL_MS : false;
}

const definitionsKey = (accountId: string) =>
  ["indexers", "definitions", accountId] as const;

// The definitions, read again while a download is under way or waits for its next try.
export function useDefinitions(accountId: string) {
  const api = useIndexersApi();
  const news = useModuleNews(accountId);
  return useQuery({
    queryKey: definitionsKey(accountId),
    staleTime: 0,
    queryFn: async ({ signal }) => {
      try {
        return await api.definitions(signal);
      } catch (error) {
        news(error);
        throw error;
      }
    },
    refetchInterval: ({ state: { data } }) =>
      data === undefined ? false : readAgainAfter(data),
    meta: { sessionScoped: true },
  });
}

// Another source, or a file. The cache keeps neither what was entered nor the file.
export function useDefinitionChange(accountId: string) {
  const queryClient = useQueryClient();
  const queryKey = definitionsKey(accountId);
  const news = useModuleNews(accountId);
  const { mutate: send, ...change } = useChange(useIndexersApi(), nothingMore);
  const mutate = (
    request: (api: IndexersApi) => Promise<DefinitionState>,
    onSaved?: (state: DefinitionState) => void,
  ) => {
    send(
      async (api) => {
        try {
          const state = await request(api);
          // An older read must not replace the state after the change.
          await queryClient.cancelQueries({ queryKey });
          queryClient.setQueryData(queryKey, state);
        } catch (error) {
          news(error);
          // Only the answer can be lost, and then the change is stored.
          void queryClient.invalidateQueries({ queryKey });
          throw error;
        }
      },
      {
        onSuccess: () => {
          const state = queryClient.getQueryData<DefinitionState>(queryKey);
          if (state !== undefined) {
            onSaved?.(state);
          }
        },
      },
    );
  };
  return { ...change, mutate };
}

const nothingMore = () => Promise.resolve();
