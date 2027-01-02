import {
  PROBE_TIMEOUT_MS,
  type ApiClient,
} from "../../../lib/api/http-client.js";
import {
  definitionStateSchema,
  indexerSiteSchema,
  indexerSitesPageSchema,
  type DefinitionSourceInput,
  type DefinitionState,
  type IndexerSite,
  type IndexerSiteInput,
  type IndexerSitesPage,
} from "./indexer-schemas.js";

const PATH = "api/v1/indexers/sites";
const DEFINITIONS_PATH = "api/v1/indexers/definitions";

// As long as the server waits for a file by default, and then reads it.
const UPLOAD_TIMEOUT_MS = 11 * 60_000;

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
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  update(
    { id, revision }: Pick<IndexerSite, "id" | "revision">,
    input: IndexerSiteInput,
  ): Promise<IndexerSite> {
    return this.#client.requestJson(`${PATH}/${id}`, indexerSiteSchema, {
      method: "PUT",
      body: { ...input, revision },
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  test(id: string): Promise<IndexerSite> {
    return this.#client.requestJson(`${PATH}/${id}/test`, indexerSiteSchema, {
      method: "POST",
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  switch(id: string, enabled: boolean): Promise<IndexerSite> {
    return this.#client.requestJson(
      `${PATH}/${id}/enabled`,
      indexerSiteSchema,
      { method: "PUT", body: { enabled } },
    );
  }

  remove(id: string): Promise<void> {
    return this.#client.requestEmpty(`${PATH}/${id}`, { method: "DELETE" });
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
}
