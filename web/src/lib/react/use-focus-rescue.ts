import { useEffect, type RefObject } from "react";

// A deleted row, a closed form, or a finished confirmation takes the focused
// control with it, and the browser drops the focus to the top of the page.
// This hands it to the nearest thing around the control that is still there
// and can hold it: the table's region, or the page itself. A component that
// moves the focus on purpose does so before or after this and wins.
export function useFocusRescue(root: RefObject<HTMLElement | null>): void {
  useEffect(() => {
    const element = root.current;
    if (element === null) {
      return;
    }
    let path: readonly HTMLElement[] = [];
    function remember(event: FocusEvent): void {
      path = event.target instanceof Element ? holders(event.target) : [];
    }
    const observer = new MutationObserver(() => {
      const [last] = path;
      if (
        last === undefined ||
        last.isConnected ||
        document.activeElement !== document.body
      ) {
        return;
      }
      const next = path.find((candidate) => candidate.isConnected);
      path = [];
      (next ?? element).focus({ preventScroll: true });
    });
    element.addEventListener("focusin", remember);
    observer.observe(element, { childList: true, subtree: true });
    return () => {
      element.removeEventListener("focusin", remember);
      observer.disconnect();
    };
  }, [root]);
}

// The focused element first, then everything around it that takes focus.
function holders(target: Element): readonly HTMLElement[] {
  const found: HTMLElement[] = target instanceof HTMLElement ? [target] : [];
  let around = target.parentElement;
  while (around !== null) {
    if (around.hasAttribute("tabindex")) {
      found.push(around);
    }
    around = around.parentElement;
  }
  return found;
}
