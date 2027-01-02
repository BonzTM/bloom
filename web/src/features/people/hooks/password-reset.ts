import { useMutation, useQuery } from "@tanstack/react-query";
import { useCallback, useRef } from "react";
import {
  RESET_CODE_PATTERN,
  type PasswordResetLink,
} from "../api/password-reset-schemas.js";
import { usePeopleApi } from "../people-context.js";

// Makes a one-time link. The link goes to the caller and nowhere else: the
// mutation resolves to nothing, so the cache never holds the code.
export function useCreatePasswordReset(serverId: string, personId: string) {
  const api = usePeopleApi();
  const { mutate, isPending, error } = useMutation({
    mutationFn: async (
      onCreated: (link: PasswordResetLink) => void,
    ): Promise<void> => {
      onCreated(await api.createPasswordReset(serverId, personId));
    },
    gcTime: 0,
  });
  return { create: mutate, isPending, error };
}

// Whose password a link sets. A 404 is final, and the answer is dropped as
// soon as nothing shows it: the code is the key.
export function usePasswordResetPreview(code: string) {
  const api = usePeopleApi();
  return useQuery({
    queryKey: ["people", "password-reset", code] as const,
    queryFn: ({ signal }) => api.previewPasswordReset(code, signal),
    enabled: RESET_CODE_PATTERN.test(code),
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: Number.POSITIVE_INFINITY,
    gcTime: 0,
  });
}

// Sets the new password. It waits in a ref only until the request is built,
// so it never becomes a mutation variable. A second call while one is in
// flight is dropped.
export function useRedeemPasswordReset(code: string, onDone: () => void) {
  const api = usePeopleApi();
  const pending = useRef<string | null>(null);
  const { mutate, isPending, error } = useMutation({
    networkMode: "always", // As useChange explains.
    mutationFn: () => {
      const password = pending.current;
      pending.current = null;
      if (password === null) {
        throw new Error("redeem called without a password");
      }
      return api.redeemPasswordReset(code, password);
    },
    gcTime: 0,
    onSuccess: onDone,
  });
  const redeem = useCallback(
    (password: string) => {
      if (pending.current !== null || isPending) {
        return;
      }
      pending.current = password;
      mutate();
    },
    [isPending, mutate],
  );
  return { redeem, isPending, error };
}
