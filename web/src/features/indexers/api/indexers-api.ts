import {
  type ApiClient,
  type DownloadedFile,
} from "../../../lib/api/http-client.js";
import {
  availableSitesSchema,
  definitionStateSchema,
  helperStateSchema,
  indexerSiteSchema,
  indexerSitesPageSchema,
  siteFormSchema,
  type AvailableSite,
  type DefinitionSourceInput,
  type DefinitionState,
  type HelperState,
  type IndexerSite,
  type IndexerSiteInput,
  type IndexerSitesPage,
  type PictureAnswer,
  type SiteFormFields,
} from "./indexer-schemas.js";

import {
  releaseMagnetSchema,
  releaseSearchSchema,
  releasesPageSchema,
  type ReleaseQuery,
  type ReleaseSearch,
  type ReleasesPage,
} from "./release-schemas.js";

const PATH = "api/v1/indexers/sites";
const HELPER_PATH = "api/v1/indexers/helper";
const DEFINITIONS_PATH = "api/v1/indexers/definitions";

// A check can have to sign in first, and the server gives it two minutes.
const CHECK_TIMEOUT_MS = 150_000;
// The server asks the helper for its version first, and gives it ten seconds.
const HELPER_TIMEOUT_MS = 30_000;
// As long as the server waits for a file by default, and then reads it.
const UPLOAD_TIMEOUT_MS = 11 * 60_000;
const SEARCHES_PATH = "api/v1/indexers/searches";
// A file can be large, and the site can be slow.
const FILE_TIMEOUT_MS = 300_000;

// A site of the list, or a stored one with its copy or with the newer definition.
export type SiteFormOf = Readonly<
  { definitionId: string } | { siteId: string; newer: boolean }
>;

export class IndexersApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  list(
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<IndexerSitesPage> {
    const query =
      cursor === undefined
        ? ""
        : `?${new URLSearchParams({ cursor }).toString()}`;
    return this.#client.requestJson(`${PATH}${query}`, indexerSitesPageSchema, {
      signal,
    });
  }

  // Bloom calls the site before it answers, so this can take up to 30 seconds.
  create(input: IndexerSiteInput): Promise<IndexerSite> {
    return this.#client.requestJson(PATH, indexerSiteSchema, {
      method: "POST",
      body: input,
      timeoutMs: CHECK_TIMEOUT_MS,
    });
  }

  update(
    { id, revision }: Pick<IndexerSite, "id" | "revision">,
    input: IndexerSiteInput,
  ): Promise<IndexerSite> {
    return this.#client.requestJson(`${PATH}/${id}`, indexerSiteSchema, {
      method: "PUT",
      body: { ...input, revision },
      timeoutMs: CHECK_TIMEOUT_MS,
    });
  }

  // confirmed sends a login once more that the site has refused.
  test(
    id: string,
    confirmed: boolean,
    picture: PictureAnswer | undefined,
  ): Promise<IndexerSite> {
    return this.#client.requestJson(
      `${PATH}/${id}/test${confirmed ? "?confirm_login=true" : ""}`,
      indexerSiteSchema,
      {
        method: "POST",
        timeoutMs: CHECK_TIMEOUT_MS,
        ...(picture === undefined ? {} : { body: { picture } }),
      },
    );
  }

  switch(id: string, enabled: boolean): Promise<IndexerSite> {
    return this.#client.requestJson(
      `${PATH}/${id}/enabled`,
      indexerSiteSchema,
      { method: "PUT", body: { enabled } },
    );
  }

  // Bloom tries the newer definition of the site again, within a minute.
  retryUpdate(id: string): Promise<IndexerSite> {
    return this.#client.requestJson(
      `${PATH}/${id}/definition/retry`,
      indexerSiteSchema,
      { method: "POST" },
    );
  }

  remove(id: string): Promise<void> {
    return this.#client.requestEmpty(`${PATH}/${id}`, { method: "DELETE" });
  }

  // About 650 sites in one answer.
  async availableSites(signal: AbortSignal): Promise<readonly AvailableSite[]> {
    const { items } = await this.#client.requestJson(
      `${DEFINITIONS_PATH}/sites`,
      availableSitesSchema,
      { signal, maxResponseBytes: 5_000_000, timeoutMs: 30_000 },
    );
    return items;
  }

  // The fields of a site of the list, or of one that is stored, which keeps its own.
  siteForm(of: SiteFormOf, signal: AbortSignal): Promise<SiteFormFields> {
    const path =
      "siteId" in of
        ? `${PATH}/${of.siteId}/form${of.newer ? "?version=newer" : ""}`
        : `${DEFINITIONS_PATH}/sites/${encodeURIComponent(of.definitionId)}`;
    return this.#client.requestJson(path, siteFormSchema, { signal });
  }

  definitions(signal: AbortSignal): Promise<DefinitionState> {
    return this.#client.requestJson(DEFINITIONS_PATH, definitionStateSchema, {
      signal,
    });
  }

  setDefinitionSource(input: DefinitionSourceInput): Promise<DefinitionState> {
    return this.#client.requestJson(
      `${DEFINITIONS_PATH}/source`,
      definitionStateSchema,
      { method: "PUT", body: input },
    );
  }

  // It names no source, so a page with an older one cannot bring it back.
  useDefinitionsBefore(id: string): Promise<DefinitionState> {
    return this.#client.requestJson(
      `${DEFINITIONS_PATH}/before`,
      definitionStateSchema,
      { method: "POST", body: { id } },
    );
  }

  retryDefinitions(): Promise<DefinitionState> {
    return this.#client.requestJson(
      `${DEFINITIONS_PATH}/retry`,
      definitionStateSchema,
      { method: "POST" },
    );
  }

  // Some systems give a zip file another type, and the server takes only this one.
  uploadDefinitions(file: File): Promise<DefinitionState> {
    return this.#client.requestJson(
      `${DEFINITIONS_PATH}/set`,
      definitionStateSchema,
      {
        method: "PUT",
        body: new Blob([file], { type: "application/zip" }),
        timeoutMs: UPLOAD_TIMEOUT_MS,
      },
    );
  }

  helper(signal: AbortSignal): Promise<HelperState> {
    return this.#client.requestJson(HELPER_PATH, helperStateSchema, { signal });
  }

  // The server asks the helper before it saves the address.
  saveHelper(address: string): Promise<HelperState> {
    return this.#client.requestJson(HELPER_PATH, helperStateSchema, {
      method: "PUT",
      body: { address },
      timeoutMs: HELPER_TIMEOUT_MS,
    });
  }

  removeHelper(): Promise<void> {
    return this.#client.requestEmpty(HELPER_PATH, { method: "DELETE" });
  }

  // The answer comes at once, and the search goes on at the server.
  startSearch(query: ReleaseQuery): Promise<ReleaseSearch> {
    return this.#client.requestJson(SEARCHES_PATH, releaseSearchSchema, {
      method: "POST",
      body: query,
    });
  }

  search(id: string, signal: AbortSignal): Promise<ReleaseSearch> {
    return this.#client.requestJson(
      `${SEARCHES_PATH}/${encodeURIComponent(id)}`,
      releaseSearchSchema,
      { signal },
    );
  }

  releases(
    id: string,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<ReleasesPage> {
    const query = new URLSearchParams({ page_size: "50" });
    if (cursor !== undefined) {
      query.set("cursor", cursor);
    }
    return this.#client.requestJson(
      `${SEARCHES_PATH}/${encodeURIComponent(id)}/results?${query.toString()}`,
      releasesPageSchema,
      { signal },
    );
  }

  // The site gets a call for it, which counts for its daily limit.
  saveFile(id: string): Promise<DownloadedFile | { magnet: string }> {
    return this.#client.requestFile(
      `api/v1/indexers/releases/${encodeURIComponent(id)}/file`,
      releaseMagnetSchema,
      { method: "POST", timeoutMs: FILE_TIMEOUT_MS },
    );
  }
}
