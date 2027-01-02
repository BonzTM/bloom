import {
  PROBE_TIMEOUT_MS,
  type ApiClient,
} from "../../../lib/api/http-client.js";
import {
  downloadManagerOptionsSchema,
  downloadManagersCursorSchema,
  downloadManagersPageSchema,
  registerDownloadManagerRequestSchema,
  registeredDownloadManagerSchema,
  requestProgressSchema,
  type DownloadManagerOptions,
  type DownloadManagersPage,
  type RegisterDownloadManagerRequest,
  type RegisteredDownloadManager,
  type RequestProgress,
} from "./download-manager-schemas.js";
import {
  browseParams,
  filterNameKindSchema,
  metadataNamedSchema,
  regionSchema,
  watchProvidersSchema,
  watchRegionsSchema,
  type BrowseFilter,
  type FilterNameKind,
  type MetadataNamed,
  type WatchProvidersList,
  type WatchRegions,
} from "./browse-schemas.js";
import { calendarSchema, type Calendar } from "./calendar-schemas.js";
import { titleTrailSchema, type TitleTrail } from "./trail-schemas.js";
import {
  metadataCollectionSchema,
  type MetadataCollection,
} from "./collection-schemas.js";
import {
  createMediaRequestSchema,
  discoverCursorSchema,
  discoverFilterIdSchema,
  discoverSourcePath,
  metadataDiscoverResponseSchema,
  metadataGenresResponseSchema,
  metadataSeriesSchema,
  metadataTitleDetailSchema,
  providerIdSchema,
  searchQuerySchema,
  titleRatingsSchema,
  type CreateMediaRequest,
  type MetadataSeries,
  type MetadataTitleDetail,
  type DiscoverSource,
  type MetadataDiscoverResponse,
  type MetadataGenre,
  type TitleRatings,
} from "./metadata-schemas.js";
import {
  metadataSearchResponseSchema,
  searchKindSchema,
  type MetadataSearchResponse,
  type SearchKind,
} from "./search-schemas.js";
import { metadataPersonSchema, type MetadataPerson } from "./person-schemas.js";
import {
  mediaKindSchema,
  mediaRequestSchema,
  mediaRequestsPageSchema,
  requestAllowanceSchema,
  requestersResponseSchema,
  requestSortSchema,
  metadataKeyPresenceSchema,
  metadataKeyRequestSchema,
  profilesCursorSchema,
  requestDecisionSchema,
  requestIdSchema,
  requestProfileInputSchema,
  requestProfileSchema,
  requestProfilesPageSchema,
  requestsCursorSchema,
  requestStatusSchema,
  type MediaKind,
  type MediaRequest,
  type MediaRequestsPage,
  type MetadataKeyPresence,
  type MetadataKeyRequest,
  type RequestAllowance,
  type RequestDecision,
  type Requester,
  type RequestSort,
  type RequestProfile,
  type RequestProfileInput,
  type RequestProfilesPage,
  type RequestStatus,
} from "./requests-schemas.js";

const METADATA_PATH = "api/v1/metadata";
const MANAGERS_PATH = "api/v1/download-managers";
const PROFILES_PATH = "api/v1/request-profiles";
const REQUESTS_PATH = "api/v1/requests";

// The providers whose key an administrator stores: TMDB for titles, OMDb
// for outside ratings.
export type MetadataKeyProvider = "tmdb" | "omdb";

function keyPath(provider: MetadataKeyProvider): string {
  return `${METADATA_PATH}/providers/${provider}/key`;
}

export type RequestsFilter = Readonly<{
  status?: RequestStatus;
  requesterId?: string;
  kind?: MediaKind;
  // Newest first when absent.
  sort?: RequestSort;
}>;

export class RequestsApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  // ---- request profiles (admin.settings)

  listProfiles(
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<RequestProfilesPage> {
    return this.#client.requestJson(
      pagedPath(PROFILES_PATH, {}, cursor, profilesCursorSchema),
      requestProfilesPageSchema,
      { signal },
    );
  }

  createProfile(input: RequestProfileInput): Promise<RequestProfile> {
    return this.#client.requestJson(PROFILES_PATH, requestProfileSchema, {
      method: "POST",
      body: requestProfileInputSchema.parse(input),
    });
  }

  updateProfile(
    id: string,
    input: RequestProfileInput,
  ): Promise<RequestProfile> {
    return this.#client.requestJson(
      `${PROFILES_PATH}/${uuidSegment(id)}`,
      requestProfileSchema,
      { method: "PUT", body: requestProfileInputSchema.parse(input) },
    );
  }

  removeProfile(id: string): Promise<void> {
    return this.#client.requestEmpty(`${PROFILES_PATH}/${uuidSegment(id)}`, {
      method: "DELETE",
    });
  }

  // ---- download managers (admin.settings)

  listManagers(
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<DownloadManagersPage> {
    return this.#client.requestJson(
      pagedPath(MANAGERS_PATH, {}, cursor, downloadManagersCursorSchema),
      downloadManagersPageSchema,
      { signal },
    );
  }

  // Registers an instance after the server has probed it; the key travels
  // once in this body and is never returned.
  registerManager(
    input: RegisterDownloadManagerRequest,
  ): Promise<RegisteredDownloadManager> {
    return this.#client.requestJson(
      MANAGERS_PATH,
      registeredDownloadManagerSchema,
      {
        method: "POST",
        body: registerDownloadManagerRequestSchema.parse(input),
        timeoutMs: PROBE_TIMEOUT_MS,
      },
    );
  }

  removeManager(id: string): Promise<void> {
    return this.#client.requestEmpty(`${MANAGERS_PATH}/${uuidSegment(id)}`, {
      method: "DELETE",
    });
  }

  managerOptions(
    id: string,
    signal: AbortSignal,
  ): Promise<DownloadManagerOptions> {
    return this.#client.requestJson(
      `${MANAGERS_PATH}/${uuidSegment(id)}/options`,
      downloadManagerOptionsSchema,
      { signal },
    );
  }

  progress(requestId: string, signal: AbortSignal): Promise<RequestProgress> {
    return this.#client.requestJson(
      `${REQUESTS_PATH}/${uuidSegment(requestId)}/progress`,
      requestProgressSchema,
      { signal },
    );
  }

  // ---- metadata (requests.create)

  // One page of matches; without a kind it finds movies, series, and people.
  search(
    query: string,
    kind: SearchKind | undefined,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<MetadataSearchResponse> {
    const params: Record<string, string> = {
      q: searchQuerySchema.parse(query),
    };
    if (kind !== undefined) {
      params.kind = searchKindSchema.parse(kind);
    }
    return this.#client.requestJson(
      pagedPath(
        `${METADATA_PATH}/search`,
        params,
        cursor,
        discoverCursorSchema,
      ),
      metadataSearchResponseSchema,
      { signal },
    );
  }

  // One page of a discover row; `cursor` is the previous page's
  // `next_cursor`, omitted for the first page.
  discover(
    source: DiscoverSource,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<MetadataDiscoverResponse> {
    const params = new URLSearchParams();
    if (cursor !== undefined) {
      params.set("cursor", discoverCursorSchema.parse(cursor));
    }
    const query = params.size === 0 ? "" : `?${params.toString()}`;
    return this.#client.requestJson(
      `${METADATA_PATH}/discover/${discoverSourcePath(source)}${query}`,
      metadataDiscoverResponseSchema,
      { signal },
    );
  }

  // One page of movies or series narrowed by the browse page's filters.
  browse(
    kind: MediaKind,
    filter: BrowseFilter,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<MetadataDiscoverResponse> {
    const collection = kind === "movie" ? "movies" : "series";
    return this.#client.requestJson(
      pagedPath(
        `${METADATA_PATH}/discover/${collection}`,
        Object.fromEntries(browseParams(filter)),
        cursor,
        discoverCursorSchema,
      ),
      metadataDiscoverResponseSchema,
      { signal },
    );
  }

  watchRegions(signal: AbortSignal): Promise<WatchRegions> {
    return this.#client.requestJson(
      `${METADATA_PATH}/watch-regions`,
      watchRegionsSchema,
      { signal },
    );
  }

  watchProviders(
    kind: MediaKind,
    region: string | undefined,
    signal: AbortSignal,
  ): Promise<WatchProvidersList> {
    const params = new URLSearchParams({ kind: mediaKindSchema.parse(kind) });
    if (region !== undefined) {
      params.set("region", regionSchema.parse(region));
    }
    return this.#client.requestJson(
      `${METADATA_PATH}/watch-providers?${params.toString()}`,
      watchProvidersSchema,
      { signal },
    );
  }

  filterName(
    kind: FilterNameKind,
    id: number,
    signal: AbortSignal,
  ): Promise<MetadataNamed> {
    const collection = filterNameKindSchema.parse(kind);
    return this.#client.requestJson(
      `${METADATA_PATH}/${collection}/${String(discoverFilterIdSchema.parse(id))}`,
      metadataNamedSchema,
      { signal },
    );
  }

  person(id: number, signal: AbortSignal): Promise<MetadataPerson> {
    return this.#client.requestJson(
      `${METADATA_PATH}/people/${String(discoverFilterIdSchema.parse(id))}`,
      metadataPersonSchema,
      { signal },
    );
  }

  // The steps of each request for a title that the caller may see.
  titleTrail(
    kind: MediaKind,
    providerId: string,
    signal: AbortSignal,
  ): Promise<TitleTrail> {
    return this.#client.requestJson(
      `api/v1/titles/${kind}/tmdb/${providerIdSchema.parse(providerId)}/trail`,
      titleTrailSchema,
      { signal },
    );
  }

  // The release dates from one day to another, both included.
  calendar(from: string, to: string, signal: AbortSignal): Promise<Calendar> {
    const query = new URLSearchParams({ from, to });
    return this.#client.requestJson(
      `api/v1/calendar?${query.toString()}`,
      calendarSchema,
      { signal },
    );
  }

  collection(id: number, signal: AbortSignal): Promise<MetadataCollection> {
    return this.#client.requestJson(
      `${METADATA_PATH}/collections/${String(discoverFilterIdSchema.parse(id))}`,
      metadataCollectionSchema,
      { signal },
    );
  }

  // TMDB's genres for one kind, for the home page's genre tiles.
  genres(kind: MediaKind, signal: AbortSignal): Promise<MetadataGenre[]> {
    const params = new URLSearchParams({ kind: mediaKindSchema.parse(kind) });
    return this.#client
      .requestJson(
        `${METADATA_PATH}/genres?${params.toString()}`,
        metadataGenresResponseSchema,
        { signal },
      )
      .then((response) => response.items);
  }

  movie(providerId: string, signal: AbortSignal): Promise<MetadataTitleDetail> {
    return this.#client.requestJson(
      `${METADATA_PATH}/movies/${providerIdSchema.parse(providerId)}`,
      metadataTitleDetailSchema,
      { signal },
    );
  }

  series(
    providerId: string,
    signal: AbortSignal,
    specials = false,
  ): Promise<MetadataSeries> {
    return this.#client.requestJson(
      `${METADATA_PATH}/series/${providerIdSchema.parse(providerId)}${specials ? "?include_specials=true" : ""}`,
      metadataSeriesSchema,
      { signal },
    );
  }

  ratings(
    kind: MediaKind,
    providerId: string,
    signal: AbortSignal,
  ): Promise<TitleRatings> {
    const collection = kind === "movie" ? "movies" : "series";
    return this.#client.requestJson(
      `${METADATA_PATH}/${collection}/${providerIdSchema.parse(providerId)}/ratings`,
      titleRatingsSchema,
      { signal },
    );
  }

  // ---- requests

  create(input: CreateMediaRequest): Promise<MediaRequest> {
    return this.#client.requestJson(REQUESTS_PATH, mediaRequestSchema, {
      method: "POST",
      body: createMediaRequestSchema.parse(input),
    });
  }

  listRequests(
    filter: RequestsFilter,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<MediaRequestsPage> {
    const query: Record<string, string> = {};
    if (filter.status !== undefined) {
      query.status = requestStatusSchema.parse(filter.status);
    }
    if (filter.requesterId !== undefined) {
      query.requester_id = requestIdSchema.parse(filter.requesterId);
    }
    if (filter.kind !== undefined) {
      query.kind = mediaKindSchema.parse(filter.kind);
    }
    if (filter.sort !== undefined) {
      query.sort = requestSortSchema.parse(filter.sort);
    }
    return this.#client.requestJson(
      pagedPath(REQUESTS_PATH, query, cursor, requestsCursorSchema),
      mediaRequestsPageSchema,
      { signal },
    );
  }

  // Takes back a pending request; the requester's own, or any for an approver.
  cancel(id: string): Promise<MediaRequest> {
    return this.#client.requestJson(
      `${REQUESTS_PATH}/${uuidSegment(id)}/cancel`,
      mediaRequestSchema,
      { method: "POST" },
    );
  }

  // Removes the record of a finished request (requests.approve).
  removeRequest(id: string): Promise<void> {
    return this.#client.requestEmpty(`${REQUESTS_PATH}/${uuidSegment(id)}`, {
      method: "DELETE",
    });
  }

  requesters(signal: AbortSignal): Promise<readonly Requester[]> {
    return this.#client
      .requestJson(`${REQUESTS_PATH}/requesters`, requestersResponseSchema, {
        signal,
      })
      .then((response) => response.items);
  }

  allowance(signal: AbortSignal): Promise<RequestAllowance> {
    return this.#client.requestJson(
      `${REQUESTS_PATH}/quota`,
      requestAllowanceSchema,
      { signal },
    );
  }

  approve(id: string, decision: RequestDecision): Promise<MediaRequest> {
    return this.#decide(id, "approve", decision);
  }

  decline(id: string, decision: RequestDecision): Promise<MediaRequest> {
    return this.#decide(id, "decline", decision);
  }

  // Gives up on an approved request that will not arrive (requests.approve).
  close(id: string, decision: RequestDecision): Promise<MediaRequest> {
    return this.#decide(id, "close", decision);
  }

  #decide(
    id: string,
    verb: "approve" | "decline" | "close",
    decision: RequestDecision,
  ): Promise<MediaRequest> {
    return this.#client.requestJson(
      `${REQUESTS_PATH}/${uuidSegment(id)}/${verb}`,
      mediaRequestSchema,
      { method: "POST", body: requestDecisionSchema.parse(decision) },
    );
  }

  // ---- provider keys (admin.settings); a key travels once and never returns

  keyPresence(
    provider: MetadataKeyProvider,
    signal: AbortSignal,
  ): Promise<MetadataKeyPresence> {
    return this.#client.requestJson(
      keyPath(provider),
      metadataKeyPresenceSchema,
      { signal },
    );
  }

  setKey(
    provider: MetadataKeyProvider,
    input: MetadataKeyRequest,
  ): Promise<MetadataKeyPresence> {
    return this.#client.requestJson(
      keyPath(provider),
      metadataKeyPresenceSchema,
      {
        method: "PUT",
        timeoutMs: PROBE_TIMEOUT_MS,
        body: metadataKeyRequestSchema.parse(input),
      },
    );
  }

  removeKey(provider: MetadataKeyProvider): Promise<void> {
    return this.#client.requestEmpty(keyPath(provider), { method: "DELETE" });
  }
}

function pagedPath(
  base: string,
  query: Readonly<Record<string, string>>,
  cursor: string | undefined,
  cursorSchema: { parse: (value: string) => string },
): string {
  const params = new URLSearchParams(query);
  if (cursor !== undefined) {
    params.set("cursor", cursorSchema.parse(cursor));
  }
  const encoded = params.toString();
  return encoded === "" ? base : `${base}?${encoded}`;
}

function uuidSegment(id: string): string {
  return encodeURIComponent(requestIdSchema.parse(id));
}
