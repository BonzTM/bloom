import type { MetadataDiscoverTitle } from "../api/metadata-schemas.js";

// The titles of every loaded page, each once. TMDB's popularity order shifts
// between page requests, so a title can return on the next page.
export function mergePages<
  T extends Pick<MetadataDiscoverTitle, "kind" | "provider_id">,
>(pages: readonly Readonly<{ items: readonly T[] }>[]): readonly T[] {
  const titles = new Map<string, T>();
  for (const title of pages.flatMap((page) => page.items)) {
    const key = `${title.kind}-${title.provider_id}`;
    if (!titles.has(key)) {
      titles.set(key, title);
    }
  }
  return [...titles.values()];
}
