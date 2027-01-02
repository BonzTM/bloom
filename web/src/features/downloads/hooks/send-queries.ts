import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useModuleNews } from "../../modules/hooks/modules-queries.js";
import { ApiError } from "../../../lib/api/errors.js";
import type { Release } from "../../indexers/api/release-schemas.js";
import type { Download, DownloadTarget } from "../api/download-schemas.js";
import { useDownloadsApi } from "../downloads-context.js";
import { downloadsKey, readBlocksAgain } from "./download-keys.js";

// The clients that a release can go to, only for somebody who may send.
export function useDownloadTargets(accountId: string, maySend: boolean) {
  const api = useDownloadsApi();
  const news = useModuleNews(accountId);
  return useQuery({
    queryKey: ["downloaders", "targets", accountId],
    enabled: maySend,
    queryFn: async ({ signal }) => {
      try {
        return await api.targets(signal);
      } catch (error) {
        news(error);
        throw error;
      }
    },
    staleTime: 0,
    meta: { sessionScoped: true },
  });
}

export type Sent = Readonly<{ download: Download; isNew: boolean }>;

type Send = Readonly<{
  release: Pick<Release, "id" | "protocol">;
  target: DownloadTarget;
}>;

// Sends one release at a time. What came of each stays, so that a row goes on to say it
// after the next one was sent.
export function useSendRelease(accountId: string) {
  const api = useDownloadsApi();
  const news = useModuleNews(accountId);
  const queryClient = useQueryClient();
  const [sent, setSent] = useState<Readonly<Record<string, Sent>>>({});
  const [last, setLast] = useState<Readonly<Record<string, string>>>({});
  const mutation = useMutation({
    mutationFn: ({ release, target }: Send) => api.send(release.id, target.id),
    networkMode: "always", // As useChange explains.
    onMutate: ({ release, target }) => {
      // What came of an earlier send says nothing about this one.
      setSent((before) =>
        Object.fromEntries(
          Object.entries(before).filter(([id]) => id !== release.id),
        ),
      );
      setLast((before) => ({ ...before, [release.protocol]: target.id }));
    },
    onSuccess: (answer, { release }) => {
      setSent((before) => ({ ...before, [release.id]: answer }));
    },
    onError: news,
    onSettled: (_answer, error) => {
      if (error instanceof ApiError && error.code === "release_blocked") {
        void readBlocksAgain(queryClient, accountId); // So the row says it too.
        return;
      }
      void queryClient.invalidateQueries({ queryKey: downloadsKey(accountId) });
    },
  });
  return { ...mutation, sent, last };
}
