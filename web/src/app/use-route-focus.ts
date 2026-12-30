import { useEffect, type RefObject } from "react";
import { useLocation } from "react-router-dom";
import { keepsFocus } from "./keep-place.js";

// After client-side navigation the browser does not move focus, so keyboard
// and screen-reader users would be left wherever the previous page put them.
// Focusing the main region on every location change gives them a fresh start.
// Scrolling is left to the router, which restores the position on a return,
// and a change that only refines the open page keeps the focus it has.
export function useRouteFocus(main: RefObject<HTMLElement | null>): void {
  const location = useLocation();
  const keep = keepsFocus(location);
  useEffect(() => {
    if (!keep) {
      main.current?.focus({ preventScroll: true });
    }
  }, [location.key, keep, main]);
}
