import {
  catalogOrderSchema,
  catalogSortSchema,
  type CatalogItemsParams,
  type CatalogOrder,
  type CatalogSort,
} from "../api/catalog-schemas.js";

export const STALE_WINDOWS = [30, 90, 180, 365] as const;
export type StaleWindow = (typeof STALE_WINDOWS)[number];

// "" is the default: top-level titles only. "all" adds what sits below them.
export const ALL_ITEMS = "all";

// The longest search in UTF-16 units that always fits the server's 200 bytes.
export const MAX_NAME_SEARCH = 60;
const MAX_ITEM_TYPE = 500;

// How a library page is filtered. It lives in the address, so a view can be
// shared and the back button returns to it.
export type LibraryView = Readonly<{
  type: string;
  name: string;
  removed: boolean;
  sort: CatalogSort;
  order: CatalogOrder;
  stale: StaleWindow;
}>;

export function naturalOrder(sort: CatalogSort): CatalogOrder {
  return sort === "name" ? "asc" : "desc";
}

export function readLibraryView(params: URLSearchParams): LibraryView {
  const sort = catalogSortSchema.safeParse(params.get("sort"));
  const sorted = sort.success ? sort.data : "name";
  const order = catalogOrderSchema.safeParse(params.get("order"));
  const stale = Number(params.get("stale"));
  return {
    type: (params.get("type") ?? "").slice(0, MAX_ITEM_TYPE),
    name: cleanName(params.get("q") ?? ""),
    removed: params.get("removed") === "1",
    sort: sorted,
    order: order.success ? order.data : naturalOrder(sorted),
    stale: STALE_WINDOWS.find((days) => days === stale) ?? 90,
  };
}

// Defaults stay out of the address, so a plain library link is a short one.
export function libraryViewParams(view: LibraryView): Record<string, string> {
  return {
    ...(view.type === "" ? {} : { type: view.type }),
    ...(view.name === "" ? {} : { q: view.name }),
    ...(view.removed ? { removed: "1" } : {}),
    ...(view.sort === "name" ? {} : { sort: view.sort }),
    ...(view.order === naturalOrder(view.sort) ? {} : { order: view.order }),
    ...(view.stale === 90 ? {} : { stale: String(view.stale) }),
  };
}

export function catalogItemsParams(view: LibraryView): CatalogItemsParams {
  return {
    sort: view.sort,
    order: view.order,
    archived: view.removed,
    name: view.name,
    titlesOnly: view.type === "",
    itemType: view.type === ALL_ITEMS ? "" : view.type,
  };
}

// Control characters are refused by the server, and a cut must not leave half
// of a surrogate pair.
export function cleanName(raw: string): string {
  return raw
    .replace(/\p{Cc}/gu, " ")
    .slice(0, MAX_NAME_SEARCH)
    .replace(/[\uD800-\uDBFF]$/, "")
    .trim();
}
