import {
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import type { MediaKind } from "../../requests/api/requests-schemas.js";
import { useNotificationsApi } from "../notifications-context.js";
import { notificationsKeys } from "./notifications-queries.js";

const firstPage: string | undefined = undefined;

// The titles the account follows, newest first.
export function useFollowedTitles(accountId: string) {
  const api = useNotificationsApi();
  return useInfiniteQuery({
    queryKey: notificationsKeys.followed(accountId),
    queryFn: ({ pageParam, signal }) => api.followed(pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: (page) =>
      page.next_cursor === "" ? undefined : page.next_cursor,
    staleTime: 30_000,
    meta: { sessionScoped: true },
  });
}

// What a person can do with an entry: keep only some of what it can mean, or
// stop following. Without a kind, stopping covers both.
export type FollowChange = Readonly<{
  providerId: string;
  title: string;
}> &
  (
    | Readonly<{ keep: readonly MediaKind[] }>
    | Readonly<{ stop: MediaKind | undefined }>
  );

export function useChangeFollow(accountId: string) {
  const api = useNotificationsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (change: FollowChange) =>
      "keep" in change
        ? api.chooseKinds(change.providerId, change.keep)
        : api.unsubscribe(change.providerId, change.stop),
    // A title page shows whether its title is followed, so it is re-read too.
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({
          queryKey: notificationsKeys.followed(accountId),
        }),
        queryClient.invalidateQueries({
          queryKey: ["requests", "title", accountId],
        }),
      ]),
  });
}
