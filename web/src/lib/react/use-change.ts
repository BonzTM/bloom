import {
  useMutation,
  type MutateOptions,
  type UseMutationResult,
} from "@tanstack/react-query";
import { useCallback, useRef } from "react";

type Change<Api> = (api: Api) => Promise<unknown>;

export type ChangeResult<Api> = Omit<
  UseMutationResult,
  "mutate" | "mutateAsync"
> &
  Readonly<{
    mutate: (change: Change<Api>, options?: MutateOptions) => void;
  }>;

// One change through an API. The change can hold what a person entered, such as a
// password, and the answer can hold an address or a new key. A mutation keeps its
// variables and its data for as long as the page is open, so it gets neither: the change
// sits in a ref only until the request begins, and a caller that needs the answer takes it
// inside the change.
export function useChange<Api>(
  api: Api,
  onSettled: () => Promise<unknown>,
): ChangeResult<Api> {
  const pending = useRef<Change<Api> | null>(null);
  const mutation = useMutation({
    mutationFn: async (): Promise<void> => {
      const change = pending.current;
      pending.current = null;
      if (change === null) {
        throw new Error("a change was sent without its content");
      }
      await change(api);
    },
    // Without a network, a mutation would wait, and the ref with it. So the request begins
    // at once and fails. Each mutation that reads a ref needs this.
    networkMode: "always",
    gcTime: 0,
    onSettled,
  });
  const { mutate: send } = mutation;
  const mutate = useCallback(
    (change: Change<Api>, options?: MutateOptions) => {
      pending.current = change;
      send(undefined, options);
    },
    [send],
  );
  return { ...mutation, mutate };
}
