import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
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

export function useSetSignupHelp(accountId: string, serverId: string) {
  const api = useMediaServersApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (text: string) => api.setSignupHelp(serverId, text),
    onSuccess: async (stored) => {
      queryClient.setQueryData(
        signupHelpKeys.server(accountId, serverId),
        stored,
      );
      await queryClient.invalidateQueries({ queryKey: signupHelpKeys.allOwn });
    },
  });
}

// The texts of the servers that the signed-in person is linked to. The account
// menu asks on every page, so the answer is kept for a while.
export function useOwnSignupHelp(accountId: string | undefined) {
  const api = useMediaServersApi();
  return useQuery({
    queryKey: signupHelpKeys.own(accountId ?? ""),
    queryFn: ({ signal }) => api.ownSignupHelp(signal),
    enabled: accountId !== undefined,
    staleTime: 5 * 60_000,
    meta: { sessionScoped: true },
  });
}
