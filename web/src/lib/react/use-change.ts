import {
  useMutation,
  type MutateOptions,
  type UseMutationResult,
} from "@tanstack/react-query";
import { useCallback, useRef } from "react";

type Change<Api, Result> = (api: Api) => Promise<Result>;

export type ChangeResult<Api, Result> = Omit<
  UseMutationResult<Result, Error, void>,
  "mutate" | "mutateAsync"
> &
  Readonly<{
    mutate: (
      change: Change<Api, Result>,
      options?: MutateOptions<Result>,
    ) => void;
  }>;

// One change through an API. The change can hold what a person entered, such as a
// password, so it never becomes a variable of the mutation: it sits in a ref only until
// the request begins. Otherwise it would stay for as long as the page is open.
export function useChange<Api, Result>(
  api: Api,
  onSettled: () => Promise<unknown>,
): ChangeResult<Api, Result> {
  const pending = useRef<Change<Api, Result> | null>(null);
  const mutation = useMutation<Result>({
    mutationFn: () => {
      const change = pending.current;
      pending.current = null;
      if (change === null) {
        throw new Error("a change was sent without its content");
      }
      return change(api);
    },
    gcTime: 0,
    onSettled,
  });
  const { mutate: send } = mutation;
  const mutate = useCallback(
    (change: Change<Api, Result>, options?: MutateOptions<Result>) => {
      pending.current = change;
      send(undefined, options);
    },
    [send],
  );
  return { ...mutation, mutate };
}
