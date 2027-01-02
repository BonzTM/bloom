import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useRef } from "react";
import { useMediaServersApi } from "../media-servers-context.js";

const signupHelpKeys = {
  server: (accountId: string, serverId: string) =>
    ["signup-help", "server", accountId, serverId] as const,
  allOwn: ["signup-help", "own"] as const,
  own: (accountId: string) => ["signup-help", "own", accountId] as const,
};

// One server's text, for the people who write it.
export function useSignupHelp(accountId: string, serverId: string) {
  const api = useMediaServersApi();
  return useQuery({
    queryKey: signupHelpKeys.server(accountId, serverId),
    queryFn: ({ signal }) => api.signupHelp(serverId, signal),
    meta: { sessionScoped: true },
  });
}

// Stores one server's text. Signing out empties only the query cache, so the text
// never becomes part of the mutation: it sits in a ref until the request is built,
// and the answer goes straight to the query. A call while one is in flight is
// dropped.
export function useSetSignupHelp(accountId: string, serverId: string) {
  const api = useMediaServersApi();
  const queryClient = useQueryClient();
  const pending = useRef<string | null>(null);
  const inFlight = useRef(false);
  const { mutate, reset, isPending, isSuccess, isError, error } = useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: async () => {
      const text = pending.current;
      pending.current = null;
      if (text === null) {
        throw new Error("save called without a text");
      }
      queryClient.setQueryData(
        signupHelpKeys.server(accountId, serverId),
        await api.setSignupHelp(serverId, text),
      );
    },
    gcTime: 0,
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: signupHelpKeys.allOwn }),
    onSettled: () => {
      inFlight.current = false;
    },
  });
  const save = useCallback(
    (text: string) => {
      if (inFlight.current) {
        return;
      }
      inFlight.current = true;
      pending.current = text;
      mutate();
    },
    [mutate],
  );
  return { save, reset, isPending, isSuccess, isError, error };
}

// The texts of the servers that the signed-in person is linked to. The account
// menu is on every page, so for its link the answer is kept for a while. The page
// that shows the texts asks each time it opens: a link can be gone by then.
export function useOwnSignupHelp(
  accountId: string | undefined,
  { askAgain = false }: Readonly<{ askAgain?: boolean }> = {},
) {
  const api = useMediaServersApi();
  return useQuery({
    queryKey: signupHelpKeys.own(accountId ?? ""),
    queryFn: ({ signal }) => api.ownSignupHelp(signal),
    enabled: accountId !== undefined,
    staleTime: 5 * 60_000,
    refetchOnMount: askAgain ? "always" : true,
    meta: { sessionScoped: true },
  });
}
