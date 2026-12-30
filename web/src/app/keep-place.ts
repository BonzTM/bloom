import type { Location } from "react-router-dom";

// Navigation options for a change that only refines the open page, such as a
// filter: the page neither scrolls to the top nor moves focus away from the
// control that made the change.
export const KEEP_PLACE = {
  preventScrollReset: true,
  state: { keepFocus: true },
} as const;

export function keepsFocus(location: Pick<Location, "state">): boolean {
  const state: unknown = location.state;
  return (
    typeof state === "object" &&
    state !== null &&
    "keepFocus" in state &&
    state.keepFocus === true
  );
}
