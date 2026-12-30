import {
  useEffect,
  useEffectEvent,
  useRef,
  type ReactNode,
  type RefObject,
} from "react";
import type { MetadataDiscoverTitle } from "../api/metadata-schemas.js";
import { mergePages } from "./merge-pages.js";
import { TitleGrid } from "./title-grid.js";

// What the grid needs from an infinite query of discover pages.
export type TitlePages = Readonly<{
  data: Readonly<{
    pages: readonly Readonly<{ items: readonly MetadataDiscoverTitle[] }>[];
  }>;
  hasNextPage: boolean;
  isFetching: boolean;
  isFetchingNextPage: boolean;
  isFetchNextPageError: boolean;
  fetchNextPage: () => Promise<unknown>;
}>;

// Start loading well before the end is on screen, so scrolling rarely waits.
const LOOKAHEAD = "800px";

// A grid that grows as its end comes near. "Load more" is a real button at
// the end of the grid, so a keyboard or a screen reader never depends on
// scrolling, and a failed page is retried only when asked.
export function InfiniteTitles({
  label,
  query,
}: Readonly<{ label: string; query: TitlePages }>): ReactNode {
  const more = useRef<HTMLDivElement>(null);
  const titles = mergePages(query.data.pages);
  const canLoad =
    query.hasNextPage && !query.isFetching && !query.isFetchNextPageError;
  // The page count re-arms the observer: a page that did not push the end
  // out of view must not stop the loading.
  useNearEnd(more, canLoad, query.data.pages.length, () => {
    void query.fetchNextPage();
  });
  return (
    <>
      <TitleGrid label={label} titles={titles} />
      <p role="status" className="visually-hidden">
        {query.isFetchingNextPage
          ? "Loading more titles."
          : `${String(titles.length)} titles shown.`}
      </p>
      {query.isFetchNextPageError ? (
        <p role="alert">More {label.toLowerCase()} could not be loaded.</p>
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
