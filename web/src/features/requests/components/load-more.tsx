import {
  useEffect,
  useEffectEvent,
  useRef,
  type ReactNode,
  type RefObject,
} from "react";

// What growing a list needs from an infinite query.
export type GrowingList = Readonly<{
  data: Readonly<{ pages: readonly unknown[] }>;
  hasNextPage: boolean;
  isFetching: boolean;
  isFetchingNextPage: boolean;
  isFetchNextPageError: boolean;
  fetchNextPage: () => Promise<unknown>;
}>;

// Start loading well before the end is on screen, so scrolling rarely waits.
const LOOKAHEAD = "800px";

// The end of a list that grows as it comes near. "Load more" is a real
// button, so a keyboard or a screen reader never depends on scrolling, and a
// failed page is retried only when asked.
export function LoadMore({
  noun,
  query,
}: Readonly<{ noun: string; query: GrowingList }>): ReactNode {
  const more = useRef<HTMLDivElement>(null);
  const canLoad =
    query.hasNextPage && !query.isFetching && !query.isFetchNextPageError;
  // The page count re-arms the observer: a page that did not push the end
  // out of view must not stop the loading.
  useNearEnd(more, canLoad, query.data.pages.length, () => {
    void query.fetchNextPage();
  });
  return (
    <>
      {query.isFetchNextPageError ? (
        <p role="alert">More {noun} could not be loaded.</p>
      ) : null}
      {query.hasNextPage ? (
        <div className="browse-more" ref={more}>
          {/* Kept enabled while it works, so it never drops the focus. */}
          <button
            type="button"
            aria-disabled={query.isFetchingNextPage}
            onClick={() => {
              if (!query.isFetching) {
                void query.fetchNextPage();
              }
            }}
          >
            {query.isFetchingNextPage ? "Loading…" : "Load more"}
          </button>
        </div>
      ) : null}
    </>
  );
}

function useNearEnd(
  target: RefObject<HTMLElement | null>,
  active: boolean,
  pages: number,
  onNear: () => void,
): void {
  const near = useEffectEvent(onNear);
  useEffect(() => {
    const element = target.current;
    if (
      !active ||
      element === null ||
      typeof IntersectionObserver === "undefined"
    ) {
      return undefined;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          observer.disconnect();
          near();
        }
      },
      { rootMargin: `0px 0px ${LOOKAHEAD} 0px` },
    );
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [target, active, pages]);
}
