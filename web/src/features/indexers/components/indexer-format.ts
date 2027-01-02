import type { IndexerProtocol, IndexerSite } from "../api/indexer-schemas.js";

const PROTOCOLS: Readonly<Record<IndexerProtocol, string>> = {
  newznab: "Usenet (Newznab)",
  torznab: "Torrents (Torznab)",
};

export function protocolLabel(protocol: IndexerProtocol): string {
  return PROTOCOLS[protocol];
}

const MEDIA: Readonly<Record<string, string>> = {
  movies: "Movies",
  series: "Series",
  music: "Music",
  books: "Books",
  games: "Games",
};

export function mediaText({
  media_kinds,
}: Pick<IndexerSite, "media_kinds">): string {
  return media_kinds.length === 0
    ? "The site does not say"
    : media_kinds.map((kind) => MEDIA[kind] ?? kind).join(", ");
}

export function limitText(limit: number | undefined, noun: string): string {
  return limit === undefined
    ? `No limit for ${noun}`
    : `${limit.toLocaleString("en")} ${noun}`;
}
