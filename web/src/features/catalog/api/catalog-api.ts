import type { ApiClient } from "../../../lib/api/http-client.js";
import { setWindow } from "../../playback/api/playback-api.js";
import {
  statsZoneSchema,
  type StatsParams,
} from "../../playback/api/stats-schemas.js";
import {
  CATALOG_PAGE,
  catalogCursorSchema,
  catalogDaysSchema,
  catalogGenresResponseSchema,
  catalogGrowthSchema,
  catalogHistoryResponseSchema,
  catalogItemDetailSchema,
  catalogItemsResponseSchema,
  catalogLibrariesResponseSchema,
  catalogOrderSchema,
  catalogSortSchema,
  catalogSyncResponseSchema,
  itemIdSchema,
  librariesResponseSchema,
  libraryIdSchema,
  mediaServerIdSchema,
  recentlyAddedResponseSchema,
  type CatalogGenreSummary,
  type CatalogGrowth,
  type CatalogHistoryPage,
  type CatalogItem,
  type CatalogItemDetail,
  type CatalogItemsPage,
  type CatalogItemsParams,
  type CatalogLibrarySummary,
  type Library,
  type RecentlyAddedTitle,
} from "./catalog-schemas.js";

const SERVERS_PATH = "api/v1/media-servers";
const RECENTLY_ADDED_PATH = "api/v1/library/recently-added";

export class CatalogApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  // The server's libraries by name; the catalog summaries key by id only.
  libraries(
    serverId: string,
    signal: AbortSignal,
  ): Promise<readonly Library[]> {
    return this.#client
      .requestJson(
        `${serverPath(serverId)}/libraries`,
        librariesResponseSchema,
        {
          signal,
        },
      )
      .then((response) => response.items);
  }

  summary(
    serverId: string,
    days: number | undefined,
    signal: AbortSignal,
  ): Promise<readonly CatalogLibrarySummary[]> {
    return this.#client
      .requestJson(
        `${serverPath(serverId)}/libraries/catalog${daysQuery(days)}`,
        catalogLibrariesResponseSchema,
        { signal },
      )
      .then((response) => response.items);
  }

  items(
    serverId: string,
    libraryId: string,
    params: CatalogItemsParams,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<CatalogItemsPage> {
    const query = new URLSearchParams({
      limit: String(CATALOG_PAGE),
      sort: catalogSortSchema.parse(params.sort),
      order: catalogOrderSchema.parse(params.order),
    });
    if (cursor !== undefined) {
      query.set("cursor", catalogCursorSchema.parse(cursor));
    }
    if (params.days !== undefined) {
      query.set("days", String(catalogDaysSchema.parse(params.days)));
    }
    if (params.itemType !== undefined && params.itemType !== "") {
      query.set("item_type", params.itemType);
    }
    if (params.titlesOnly === true) {
      query.set("scope", "titles");
    }
    if (params.name !== undefined && params.name !== "") {
      query.set("q", params.name);
    }
    if (params.archived === true) {
      query.set("archived", "true");
    }
    return this.#client.requestJson(
      `${libraryPath(serverId, libraryId)}/items?${query.toString()}`,
      catalogItemsResponseSchema,
      { signal },
    );
  }

  item(
    serverId: string,
    itemId: string,
    signal: AbortSignal,
  ): Promise<CatalogItemDetail> {
    return this.#client.requestJson(
      itemPath(serverId, itemId),
      catalogItemDetailSchema,
      { signal },
    );
  }

  // A series' seasons or a season's episodes, in order.
  children(
    serverId: string,
    itemId: string,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<CatalogItemsPage> {
    const query = new URLSearchParams({ limit: String(CATALOG_PAGE) });
    if (cursor !== undefined) {
      query.set("cursor", catalogCursorSchema.parse(cursor));
    }
    return this.#client.requestJson(
      `${itemPath(serverId, itemId)}/children?${query.toString()}`,
      catalogItemsResponseSchema,
      { signal },
    );
  }

  history(
    serverId: string,
    itemId: string,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<CatalogHistoryPage> {
    const query = new URLSearchParams({ limit: String(CATALOG_PAGE) });
    if (cursor !== undefined) {
      query.set("cursor", catalogCursorSchema.parse(cursor));
    }
    return this.#client.requestJson(
      `${itemPath(serverId, itemId)}/history?${query.toString()}`,
      catalogHistoryResponseSchema,
      { signal },
    );
  }

  recent(
    serverId: string,
    libraryId: string,
    signal: AbortSignal,
  ): Promise<readonly CatalogItem[]> {
    return this.#client
      .requestJson(
        `${libraryPath(serverId, libraryId)}/recent?limit=20`,
        catalogItemsResponseSchema,
        { signal },
      )
      .then((response) => response.items);
  }

  genres(
    serverId: string,
    libraryId: string,
    days: number | undefined,
    signal: AbortSignal,
  ): Promise<readonly CatalogGenreSummary[]> {
    return this.#client
      .requestJson(
        `${libraryPath(serverId, libraryId)}/genres${daysQuery(days)}`,
        catalogGenresResponseSchema,
        { signal },
      )
      .then((response) => response.items);
  }

  // How many movies and series the library had at the end of each day.
  growth(
    serverId: string,
    libraryId: string,
    params: StatsParams,
    signal: AbortSignal,
  ): Promise<CatalogGrowth> {
    const query = new URLSearchParams();
    setWindow(query, params);
    query.set("tz", statsZoneSchema.parse(params.timeZone));
    return this.#client.requestJson(
      `${libraryPath(serverId, libraryId)}/growth?${query.toString()}`,
      catalogGrowthSchema,
      { signal },
    );
  }

  // Titles nobody played in the window; a series counts as played when any
  // of its episodes was.
  stale(
    serverId: string,
    libraryId: string,
    days: number,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<CatalogItemsPage> {
    const query = new URLSearchParams({
      days: String(catalogDaysSchema.parse(days)),
      scope: "titles",
      limit: String(CATALOG_PAGE),
    });
    if (cursor !== undefined) {
      query.set("cursor", catalogCursorSchema.parse(cursor));
    }
    return this.#client.requestJson(
      `${libraryPath(serverId, libraryId)}/stale?${query.toString()}`,
      catalogItemsResponseSchema,
      { signal },
    );
  }

  // Asks for a full walk now; 409 means one is already running.
  // The newest movies and series across every media server, for the home
  // page; the server's default count fills one row.
  recentlyAdded(signal: AbortSignal): Promise<readonly RecentlyAddedTitle[]> {
    return this.#client
      .requestJson(RECENTLY_ADDED_PATH, recentlyAddedResponseSchema, {
        signal,
      })
      .then((response) => response.items);
  }

  sync(serverId: string): Promise<void> {
    return this.#client
      .requestJson(
        `${serverPath(serverId)}/catalog/sync`,
        catalogSyncResponseSchema,
        {
          method: "POST",
        },
      )
      .then(() => undefined);
  }
}

function daysQuery(days: number | undefined): string {
  return days === undefined
    ? ""
    : `?days=${String(catalogDaysSchema.parse(days))}`;
}

function serverPath(serverId: string): string {
  return `${SERVERS_PATH}/${encodeURIComponent(mediaServerIdSchema.parse(serverId))}`;
}

function libraryPath(serverId: string, libraryId: string): string {
  return `${serverPath(serverId)}/libraries/${encodeURIComponent(libraryIdSchema.parse(libraryId))}`;
}

function itemPath(serverId: string, itemId: string): string {
  return `${serverPath(serverId)}/items/${encodeURIComponent(itemIdSchema.parse(itemId))}`;
}
