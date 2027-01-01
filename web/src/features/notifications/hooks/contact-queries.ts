import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { NotificationsApi } from "../api/notifications-api.js";
import { useNotificationsApi } from "../notifications-context.js";

function contactKey(accountId: string) {
  return ["notifications", "contact", accountId] as const;
}

export function useOwnContact(accountId: string) {
  const api = useNotificationsApi();
  return useQuery({
    queryKey: contactKey(accountId),
    queryFn: ({ signal }) => api.contact(signal),
    meta: { sessionScoped: true },
  });
}

// One change to the person's own contact, which is read again afterwards.
export function useContactChange(accountId: string) {
  const api = useNotificationsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (
      change: (api: NotificationsApi) => Promise<unknown>,
    ): Promise<void> => {
      await change(api);
    },
    // The change can carry an address or a code, so nothing keeps it.
    gcTime: 0,
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: contactKey(accountId) }),
  });
}
