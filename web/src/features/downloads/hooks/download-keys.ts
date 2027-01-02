import type { QueryClient } from "@tanstack/react-query";
import { searchesKey } from "../../indexers/hooks/release-queries.js";

// The first part is the name of the module, so a switch of it forgets the list.
export const downloadsKey = (accountId: string) =>
  ["downloaders", "downloads", accountId] as const;

export const blockedKey = (accountId: string) =>
  ["downloaders", "blocked", accountId] as const;

// A block is in three places: its own list, each download of the release, and the results.
export async function readBlocksAgain(
  queryClient: QueryClient,
  accountId: string,
): Promise<void> {
  await Promise.all(
    [blockedKey, downloadsKey, searchesKey].map((key) =>
      queryClient.invalidateQueries({ queryKey: key(accountId) }),
    ),
  );
}
