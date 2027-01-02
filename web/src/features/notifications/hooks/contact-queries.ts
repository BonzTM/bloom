import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useChange } from "../../../lib/react/use-change.js";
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
  const queryClient = useQueryClient();
  return useChange<NotificationsApi, unknown>(useNotificationsApi(), () =>
    queryClient.invalidateQueries({ queryKey: contactKey(accountId) }),
  );
}
