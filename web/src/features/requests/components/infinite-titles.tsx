import type { ReactNode } from "react";
import type { MetadataDiscoverTitle } from "../api/metadata-schemas.js";
import { LoadMore, type GrowingList } from "./load-more.js";
import { mergePages } from "./merge-pages.js";
import { TitleGrid } from "./title-grid.js";

// An infinite query of discover pages.
export type TitlePages = GrowingList &
  Readonly<{
    data: Readonly<{
      pages: readonly Readonly<{ items: readonly MetadataDiscoverTitle[] }>[];
    }>;
  }>;

// A grid of titles that grows as its end comes near.
export function InfiniteTitles({
  label,
  query,
}: Readonly<{ label: string; query: TitlePages }>): ReactNode {
  const titles = mergePages(query.data.pages);
  return (
    <>
      <TitleGrid label={label} titles={titles} />
      <p role="status" className="visually-hidden">
        {query.isFetchingNextPage
          ? "Loading more titles."
          : `${String(titles.length)} titles shown.`}
      </p>
      <LoadMore noun={label.toLowerCase()} query={query} />
    </>
  );
}
