import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";
import { useModuleNews } from "../../modules/hooks/modules-queries.js";
import type {
  Download,
  DownloadsPage,
  DownloadView,
  RemovalChoice,
} from "../api/download-schemas.js";
import { useDownloadsApi } from "../downloads-context.js";
import { downloadsKey, readBlocksAgain } from "./download-keys.js";

const MOVING_MS = 5_000;
const RESTING_MS = 10_000;
const LONG_LIST_MS = 30_000;

// How soon to read again. This asks only Bloom: how often Bloom asks the clients does not
// depend on who looks. Each page of a long list is a read of its own, so it comes less often.
export function nextRead(
  data: InfiniteData<DownloadsPage> | undefined,
): number {
  const [first, second] = data?.pages ?? [];
  if (second !== undefined) {
    return LONG_LIST_MS;
  }
  return first?.items.some(isMoving) === true ? MOVING_MS : RESTING_MS;
}

function isMoving({ phase, job, client, removal }: Download): boolean {
  return (
    removal?.state === "running" ||
    phase === "waiting" ||
    phase === "sending" ||
    (phase === "following" &&
      !client.removed &&
      job?.state !== "finished" &&
      job?.state !== "failed")
  );
}

const firstPage: string | undefined = undefined;

export function useDownloads(
  accountId: string,
  view: DownloadView,
  moduleOn: boolean,
) {
  const api = useDownloadsApi();
  const news = useModuleNews(accountId);
  return useInfiniteQuery({
    queryKey: [...downloadsKey(accountId), view],
    enabled: moduleOn,
    staleTime: 0,
    queryFn: async ({ pageParam, signal }) => {
      try {
        return await api.list(view, pageParam, signal);
      } catch (error) {
        news(error);
        throw error;
      }
    },
    initialPageParam: firstPage,
    getNextPageParam: (page) =>
      page.next_cursor === "" ? undefined : page.next_cursor,
    refetchInterval: ({ state }) => nextRead(state.data),
    meta: { sessionScoped: true },
  });
}

// What a removal would mean, asked each time, because the job goes on.
export function useRemovalPlan(accountId: string, id: string) {
  const api = useDownloadsApi();
  return useQuery({
    queryKey: ["downloaders", "removal", accountId, id],
    queryFn: ({ signal }) => api.removalPlan(id, signal),
    staleTime: 0,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    meta: { sessionScoped: true },
  });
}

export type DownloadAction = Readonly<{ download: Download }> &
  (
    | Readonly<{
        kind: "give-up" | "send-again" | "handled" | "retry" | "block";
      }>
    | Readonly<{ kind: "remove"; choice: RemovalChoice }>
  );

// Does what a person chose for one download. A refusal can mean that it has changed, so
// every view is read again in any case.
export function useDownloadAction(accountId: string) {
  const api = useDownloadsApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (action: DownloadAction): Promise<Download> => {
      const { id } = action.download;
      switch (action.kind) {
        case "give-up":
          return api.giveUp(id);
        case "send-again":
          return api.sendAgain(id);
        case "handled":
          return api.handled(id);
        case "remove":
          return api.remove(id, action.choice);
        case "retry":
          return api.retry(id);
        case "block":
          await api.block(id); // It answers with the block, and not with the download.
          return action.download;
      }
    },
    networkMode: "always", // As useChange explains.
    onError: news,
    onSettled: (_data, _error, { kind }) =>
      kind === "block"
        ? readBlocksAgain(queryClient, accountId)
        : queryClient.invalidateQueries({ queryKey: downloadsKey(accountId) }),
  });
}
